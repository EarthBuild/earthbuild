package overlay

import (
	"fmt"
	"os"
	"strings"
)

// maxMountOptions is what mount(2) will read.
//
// The kernel copies a mount's option string into a single page and stops there
// - `copy_mount_options`, PAGE_SIZE-1 usable - so overlayfs never sees a longer
// one. The failure is not a complaint about length: the string is *truncated*,
// which usually cuts a path in half, and the kernel reports the resulting
// nonexistent directory as ENOENT. A stack whose paths are long enough
// therefore fails with "no such file or directory" naming nothing, at a layer
// count that has nothing to do with overlayfs's own 500-layer wall (MaxStackDepth).
const maxMountOptions = 4095

// lowerHint explains a mount that failed with ENOENT, which the kernel reports
// without saying which path it could not find.
//
// Two causes, and they are told apart by measuring rather than guessed at: a
// lowerdir that genuinely is not there, and an option string too long to arrive
// whole. Returns the empty string when neither applies, so a caller can append
// it unconditionally.
//
// `exists` is a parameter so this can be tested off Linux, where the mount it
// diagnoses cannot run at all. The logic is arithmetic and string handling; the
// only thing platform-specific about it is the failure it explains.
func lowerHint(opts string, lower []string, exists func(string) bool) string {
	if len(opts) > maxMountOptions {
		return fmt.Sprintf(
			"\n  the mount options are %d bytes and the kernel reads at most %d, so the last"+
				"\n  directory in the list arrived cut in half and could not be found"+
				"\n  %d layers at roughly %d bytes each; the limit here is the length of the"+
				"\n  paths, not overlayfs's own limit on how many layers it will stack",
			len(opts), maxMountOptions, len(lower), averageLen(lower))
	}

	for i, dir := range lower {
		if !exists(dir) {
			return fmt.Sprintf(
				"\n  lower layer %d of %d is not there: %s"+
					"\n  a layer named in a stack but absent from the store is a build referring to"+
					"\n  a step whose result was never written - a step that was refused, or one"+
					"\n  whose output nothing captured",
				i+1, len(lower), dir)
		}
	}

	return ""
}

// averageLen is the mean length of the paths, for a message that says where the
// budget went.
func averageLen(paths []string) int {
	if len(paths) == 0 {
		return 0
	}

	total := 0
	for _, p := range paths {
		total += len(p) + 1 // the separator each one carries
	}

	return total / len(paths)
}

// dirExists is the production `exists`.
func dirExists(p string) bool {
	fi, err := os.Stat(p)

	return err == nil && fi.IsDir()
}

// mountOptions is the option string overlayfs is given.
//
// One place, because the length of it is now load-bearing: a diagnostic that
// measured a string the mount did not use would be a confident lie.
//
// `userxattr` moves overlayfs's own metadata from `trusted.overlay.*`, which
// needs CAP_SYS_ADMIN in the *initial* namespace and so is unwritable to a
// rootless build, into `user.overlay.*`, which is not. Without it an
// unprivileged overlay cannot rename a directory out of a lower layer: it tries
// to record a redirect it may not write and returns EIO, which `dpkg` reports as
// `Invalid cross-device link` for any package owning a directory.
func mountOptions(lower []string, upper, work string, userxattr bool) string {
	// volatile first: every mount wants it, and the fallback strips it by name.
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s,%s",
		strings.Join(lower, ":"), upper, work, volatile)

	if userxattr {
		opts += ",userxattr"

		return opts
	}

	// **And ask to redirect directories, where the metadata can be written.**
	// A directory that exists only in a lower layer cannot be renamed unless
	// overlayfs may leave behind an attribute saying where it went. The feature
	// is off by default - `redirect_dir` reads `N` on every machine this has
	// been measured on - and a mount that has not asked for it fails the rename
	// with EIO.
	//
	// What that costs is a build that works and never caches. `cargo install
	// --root $CARGO_HOME` renames directories under its root, and the step is
	// reported as `a path argument that could not be read: input/output error`
	// - so the observed-input tier can never hit for it. `dpkg` does the same
	// and calls it `Invalid cross-device link` for any package owning a
	// directory.
	//
	// Only in this branch, and that is the whole of the condition. The
	// attribute lives in `trusted.overlay.*`, which is what `userxattr` being
	// false means this process can write; the kernel refuses `redirect_dir=on`
	// to a mounter that cannot, so asking there would turn a mount that works
	// imperfectly into no mount at all.
	//
	// **And metacopy off, which redirecting turns on.** metacopy needs
	// redirect_dir, so asking for this let a kernel built with metacopy on by
	// default use it: a copy-up that changes only metadata - a chown, a mode, a
	// hard link - writes the metadata to the upper directory and leaves the data
	// in the lower layer. A capture stores the upper directory as the step's
	// whole delta, so the file arrived as zeros of the right size. cargo
	// hard-links its git databases into its checkouts, and the midnight-node warm
	// build found parity-db's pack index all zeros.
	return opts + "," + redirectDir + "," + noMetacopy
}

// volatile skips every sync of the upper directory, the unmount's included.
//
// **An upper is captured and thrown away, so syncing it buys nothing** - and the
// unmount's syncfs was 0.4s of the OpenTelemetry catalog build on bare metal,
// flushing the Go build cache a compile wrote, on the critical path. The plan
// measured 3% inside a VM ("Measured and not taken") and left it off for
// durability: the same syncfs was what made a freshly placed layer durable,
// since the upper shares the store's filesystem and the store fsyncs nothing.
// That guarantee now lives in the store's unsynced marker, which drops what a
// crash may have torn.
//
// Linux 5.10 and later; an older kernel refuses the word and is asked again
// without it.
const volatile = "volatile"

// redirectDir is the option that lets a directory be renamed out of a lower
// layer, named once because the mount asks for it and the fallback removes it,
// and a mount that retried with a different spelling would retry for ever.
const redirectDir = "redirect_dir=on"

// noMetacopy keeps a copy-up's data in the upper directory. See mountOptions.
const noMetacopy = "metacopy=off"

// opaqueXattr is the attribute the mount above will read as "this directory
// replaces the one below".
//
// The other half of the same decision, and it must be taken with it: a marker
// in the namespace the mount is not reading is an attribute the kernel ignores,
// so the directory merges instead of replacing and deleted files reappear -
// with no error anywhere. Paired by `TestTheOpaqueMarkerMatchesTheMount`.
func opaqueXattr(userxattr bool) string {
	if userxattr {
		return "user.overlay.opaque"
	}

	return "trusted.overlay.opaque"
}
