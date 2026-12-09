package layer

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/EarthBuild/earthbuild/engine/ir"
)

// A file is the same digest however it is read: past the read buffer, at it,
// and empty. The buffer size is a speed choice and must never be a key.
func TestAFilesDigestDoesNotDependOnHowItIsRead(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, size := range []int{0, 1, contentBuffer - 1, contentBuffer, 3*contentBuffer + 17} {
		b := bytes.Repeat([]byte("earthbuild"), size/10+1)[:size]
		p := filepath.Join(dir, "f")

		err := os.WriteFile(p, b, 0o600)
		if err != nil {
			t.Fatal(err)
		}

		h := ir.NewStreamHasher()
		_, _ = h.Write(b)

		got, err := contentDigest(p)
		if err != nil {
			t.Fatal(err)
		}

		if got != h.Sum() {
			t.Errorf("a %d-byte file digests differently read in pieces than whole", size)
		}
	}
}
