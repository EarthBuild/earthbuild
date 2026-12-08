package guest

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/layer"
)

// Digested in parallel, answered in the order asked.
//
// A `go build` edit names 5362 paths and digesting them one after another was
// 0.29s of a 0.66s step - lstat, open, read, xattrs and close each, so the cost
// is calls, not bytes, and calls overlap. The order is what keeps an
// observation deterministic, so it is what this checks: each answer beside its
// own path, an absence kept as an absence.
func TestSightingsAreReadInTheOrderAsked(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	paths := make([]sighted, 0, 200)

	for i := range 200 {
		p := filepath.Join(dir, strconv.Itoa(i))
		if i%7 != 0 { // every seventh is absent
			err := os.WriteFile(p, []byte(strconv.Itoa(i)), 0o600)
			if err != nil {
				t.Fatal(err)
			}
		}

		paths = append(paths, sighted{p: p, abs: p, list: i%5 == 0})
	}

	sub := filepath.Join(dir, "sub")

	err := os.Mkdir(sub, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	listing, err := layer.ListingDigestAt(sub)
	if err != nil {
		t.Fatal(err)
	}

	got := sightAll(append(paths, sighted{p: sub, abs: sub, list: true}), layer.IDMap{}, layer.IDMap{})
	if last := got[len(got)-1]; !last.listed || last.listing != listing {
		t.Errorf("an opened directory was not given its listing: %+v", last)
	}

	got = sightAll(paths, layer.IDMap{}, layer.IDMap{})

	if len(got) != len(paths) {
		t.Fatalf("%d answers for %d paths", len(got), len(paths))
	}

	for i, sight := range paths {
		p := sight.abs
		want, wantErr := layer.PathDigestIn(p, layer.IDMap{}, layer.IDMap{})

		if errors.Is(wantErr, fs.ErrNotExist) != errors.Is(got[i].err, fs.ErrNotExist) {
			t.Fatalf("%s: absent=%v, want absent=%v", p,
				errors.Is(got[i].err, fs.ErrNotExist), errors.Is(wantErr, fs.ErrNotExist))
		}

		if got[i].id != want {
			t.Fatalf("%s was answered with another path's digest", p)
		}

		if got[i].listed {
			t.Fatalf("%s is a file and was given a listing", p)
		}
	}
}
