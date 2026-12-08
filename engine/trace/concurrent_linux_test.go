package trace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Forty processes trapping at once are each seen, and the step finishes.
//
// A parallel compile is this shape: its traps arrive together and queue for
// the notification loop. Whatever answers them, and however many of them it
// answers at a time, none may be lost and none left stopped in the kernel.
func TestProcessesTrappingAtOnceAreAllSeen(t *testing.T) {
	SkipIfAlreadyFiltered(t)

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skipf("no `sh`: %v", err)
	}

	dir := t.TempDir()

	want := make([]string, 0, 40)

	for i := range 40 {
		p := filepath.Join(dir, fmt.Sprintf("f%02d", i))

		err := os.WriteFile(p, []byte("x"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		want = append(want, p)
	}

	script := "for f in " + strings.Join(want, " ") + "; do cat $f >/dev/null & done; wait"

	ready := make(chan *Tracer, 1)
	failed := make(chan error, 1)
	done := make(chan error, 1)

	park := parking(t)

	go func() {
		runtime.LockOSThread()

		tr, err := StartOnSelf()
		if err != nil {
			failed <- err

			return
		}

		ready <- tr

		done <- exec.CommandContext(t.Context(), sh, "-c", script).Run()

		park()
	}()

	var tr *Tracer

	select {
	case err := <-failed:
		t.Skipf("no seccomp user notification here: %v", err)
	case tr = <-ready:
	}

	go tr.Run()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("running the step: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the step never finished: a trap was left unanswered")
	}

	got := tr.Sightings()

	if got.Incomplete {
		t.Errorf("declared incomplete: %v", got.Why)
	}

	for _, p := range want {
		if !slices.Contains(got.Paths, p) {
			t.Errorf("%s was read by one of forty concurrent processes and not seen", p)
		}
	}
}
