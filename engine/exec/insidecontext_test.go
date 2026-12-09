package exec

import (
	"os"
	"path/filepath"
	"testing"
)

// **A context named `.` holds what is in it.** Run from the Earthfile's own
// directory the context is `.`, so a LOCALLY `SAVE ARTIFACT out` is checked as
// `out` against the prefix `./` - which no cleaned path carries - and refused
// as leaving the context through a symlink, though there was no symlink
// (upload-sarif-github-action `+user-source`). Run from the parent, the same
// build passed.
func TestAContextNamedDotHoldsWhatIsInIt(t *testing.T) {
	t.Chdir(t.TempDir())

	err := os.Mkdir("out", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = insideContext(".", filepath.Join(".", "/out"))
	if err != nil {
		t.Errorf("a directory in a context named . was refused: %v", err)
	}
}

// What leaves it still does, written relatively.
func TestARelativeLinkOutOfTheContextIsStillRefused(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, dir := range []string{"ctx", "elsewhere"} {
		err := os.Mkdir(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	err := os.Symlink("../elsewhere", filepath.Join("ctx", "away"))
	if err != nil {
		t.Fatal(err)
	}

	err = insideContext("ctx", filepath.Join("ctx", "away"))
	if err == nil {
		t.Error("a link out of a relatively named context was followed")
	}
}
