package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The unsynced marker says since when this store has written layers nothing has
// synced, and under which kernel.
//
// **Because step uppers are mounted `volatile`.** The overlay unmount's syncfs
// was 0.4s of the OpenTelemetry catalog build on bare metal - the whole Go
// build cache a compile wrote, flushed on the critical path - and it was also,
// by accident, the only thing that made a freshly placed layer durable: the
// upper and the store share a filesystem, and nothing in the store fsyncs.
// Without it a power cut can leave a layer the store has recorded with short
// or empty files, which is a wrong build rather than a slow one (I5).
//
// So the guarantee moves to recovery. A machine that crashed boots another
// kernel; a process that merely died leaves the page cache, and everything it
// wrote, intact. On a different boot, every layer changed since the marker is
// dropped - a lookup naming one is then a miss (core.Held), and the step runs
// again.
const unsyncedName = "unsynced"

// sinceMargin backdates the marker. A filesystem stamps ctime from a clock that
// may trail this process's by a tick, and a layer whose ctime reads just before
// the marker would be kept unsynced. Erring early drops a layer that was safe,
// which costs a rebuild.
const sinceMargin = 50 * time.Millisecond

type unsyncedMark struct {
	Boot  string `json:"boot"`
	Since int64  `json:"since"` // unix nanoseconds
}

// RecoverUnsynced drops what a crash may have torn, then marks the store as
// unsynced from now. Call it once, before the store serves anything.
func RecoverUnsynced(root string) (int, error) {
	return recoverUnsynced(root, bootID(), time.Now())
}

// SyncedSince records that everything written before began is on disk: a
// syncfs that started then has finished.
func SyncedSince(root string, began time.Time) error {
	return syncedAt(root, bootID(), began)
}

// ClearUnsynced removes the marker, for a store that has been synced and will
// write nothing more - a VM about to unmount it. The next boot, which for a VM
// is always another kernel, then has nothing to drop.
func ClearUnsynced(root string) error {
	err := os.Remove(filepath.Join(root, unsyncedName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("clear the unsynced marker: %w", err)
	}

	return syncDir(root)
}

func recoverUnsynced(root, boot string, now time.Time) (int, error) {
	mark, found, err := readUnsynced(root)
	if err != nil {
		return 0, err
	}

	// The same kernel: whatever was written is in its page cache, and the
	// marker stays as it is - its time is the older, and so the safer.
	if found && boot != "" && mark.Boot == boot {
		return 0, nil
	}

	// What an earlier recovery could only move aside. Best effort: it is out
	// of the store either way, and only costs its disk.
	_ = os.RemoveAll(filepath.Join(root, tornName))

	dropped := 0

	if found {
		dropped, err = dropChangedSince(root, time.Unix(0, mark.Since))
		if err != nil {
			return dropped, err
		}
	}

	return dropped, writeUnsynced(root, unsyncedMark{Boot: boot, Since: now.Add(-sinceMargin).UnixNano()})
}

func syncedAt(root, boot string, began time.Time) error {
	mark, found, err := readUnsynced(root)
	if err != nil || !found || mark.Boot != boot {
		return err
	}

	since := began.Add(-sinceMargin).UnixNano()
	if since <= mark.Since {
		return nil
	}

	return writeUnsynced(root, unsyncedMark{Boot: boot, Since: since})
}

// tornName is where a layer that could not be removed is moved, out of
// `layers/`, so it is never served. The next recovery removes it.
const tornName = "torn"

// dropChangedSince removes every layer whose directory changed at or after t.
//
// **Every one, past any that resists.** Stopping at the first failure left the
// rest unchecked - each possibly torn and each still served. A layer that
// cannot be removed is moved aside instead, which needs only its name; only a
// layer that can be neither is an error, and the errors are reported together.
func dropChangedSince(root string, t time.Time) (int, error) {
	dir := filepath.Join(root, "layers")

	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("list the layers a crash may have torn: %w", err)
	}

	dropped := 0

	var errs []error

	for _, e := range entries {
		p := filepath.Join(dir, e.Name())

		var st unix.Stat_t

		// Unreadable is suspect too: dropping it costs a rebuild.
		if unix.Lstat(p, &st) == nil && time.Unix(st.Ctim.Unix()).Before(t) {
			continue
		}

		if err := dropLayer(root, p); err != nil {
			errs = append(errs, err)

			continue
		}

		dropped++
	}

	return dropped, errors.Join(errs...)
}

// removeAll is a seam for the test of a layer that resists removal.
var removeAll = os.RemoveAll

// dropLayer removes one layer, or failing that moves it under tornName.
func dropLayer(root, p string) error {
	removeErr := removeAll(p)
	if removeErr == nil {
		return nil
	}

	aside := filepath.Join(root, tornName)

	err := os.MkdirAll(aside, 0o750)
	if err == nil {
		err = os.Rename(p, filepath.Join(aside, filepath.Base(p)))
	}

	if err != nil {
		return fmt.Errorf("drop %s, written since the last sync before a crash: %w"+
			"\n  and it could not be moved aside either (%v), so it may be served torn"+
			"\n  remove it by hand", p, removeErr, err)
	}

	return nil
}

func readUnsynced(root string) (unsyncedMark, bool, error) {
	var m unsyncedMark

	b, err := os.ReadFile(filepath.Join(root, unsyncedName)) //nolint:gosec // the store's own marker
	if errors.Is(err, os.ErrNotExist) {
		return m, false, nil
	}

	if err != nil {
		return m, false, fmt.Errorf("read the unsynced marker: %w", err)
	}

	// A torn marker is itself a crash's work, and says nothing about since
	// when: since the beginning, then.
	if json.Unmarshal(b, &m) != nil {
		return unsyncedMark{}, true, nil //nolint:nilerr // torn is an answer, not a failure
	}

	return m, true, nil
}

// writeUnsynced replaces the marker durably: the marker is the one file that
// has to survive the crash it describes.
func writeUnsynced(root string, m unsyncedMark) error {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode the unsynced marker: %w", err)
	}

	err = os.MkdirAll(root, 0o750)
	if err != nil {
		return fmt.Errorf("prepare the store: %w", err)
	}

	tmp, err := os.CreateTemp(root, unsyncedName+".*")
	if err != nil {
		return fmt.Errorf("write the unsynced marker: %w", err)
	}

	defer func() { _ = os.Remove(tmp.Name()) }()

	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}

	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}

	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(root, unsyncedName))
	}

	if err != nil {
		return fmt.Errorf("write the unsynced marker: %w", err)
	}

	return syncDir(root)
}

// syncDir makes a rename or removal in dir durable.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // the store's own root
	if err != nil {
		return fmt.Errorf("open %s to sync it: %w", dir, err)
	}

	defer func() { _ = d.Close() }()

	err = d.Sync()
	if err != nil {
		return fmt.Errorf("sync %s: %w", dir, err)
	}

	return nil
}

// bootID names the running kernel, empty where it cannot be read - which
// never counts as the same boot.
func bootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(b))
}
