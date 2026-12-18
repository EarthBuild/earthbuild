package cliutil

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sync"
	"testing"

	"github.com/EarthBuild/earthbuild/util/fileutil"
	"github.com/stretchr/testify/require"
)

const (
	defaultEarthDirName = ".earth"
	legacyEarthDirName  = ".earthly"
)

func TestLegacyEarthDirWarning(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		installName string
		wantDir     string
		wantErr     error
		dirs        []string
		wantWarning bool
	}{
		{name: "neither exists", installName: DefaultInstallationName, wantDir: defaultEarthDirName},
		{
			name: "only new exists", installName: DefaultInstallationName,
			dirs: []string{defaultEarthDirName}, wantDir: defaultEarthDirName,
		},
		{
			name: "only legacy exists", installName: DefaultInstallationName,
			dirs: []string{legacyEarthDirName}, wantDir: legacyEarthDirName, wantWarning: true,
		},
		// ~/.earth wins and ~/.earthly is left alone: a machine that ran an old
		// build and a new one has both, and refusing every command over a
		// directory nothing reads stopped the first build after upgrading.
		{
			name: "both exist", installName: "",
			dirs:    []string{defaultEarthDirName, legacyEarthDirName},
			wantDir: defaultEarthDirName,
		},
		{
			name: "custom name ignores legacy", installName: "earth-dev",
			dirs: []string{legacyEarthDirName}, wantDir: ".earth-dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			for _, dir := range tt.dirs {
				require.NoError(t, os.MkdirAll(filepath.Join(home, dir), 0o750))
			}

			dir, legacyDir, _ := earthDirsAt(home, tt.installName, nil)
			warning, err := legacyEarthDirWarning(dir, legacyDir)
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.wantWarning, warning != "")
			require.Equal(t, filepath.Join(home, tt.wantDir), selectEarthDir(dir, legacyDir))
		})
	}
}

func TestGetEarthDir(t *testing.T) {
	t.Parallel()

	home, _ := fileutil.HomeDir()
	dir, legacyDir, _ := earthDirsAt(home, "", nil)
	defaultDir := filepath.Base(selectEarthDir(dir, legacyDir))
	require.Equal(t, defaultDir, filepath.Base(GetEarthDir("")))

	tests := []struct {
		name        string
		installName string
		wantBase    string
	}{
		{
			name:        "empty install name falls back to default",
			installName: "",
			wantBase:    defaultDir,
		},
		{
			name:        "custom install name after empty call",
			installName: "custom",
			wantBase:    ".custom",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tt.wantBase, filepath.Base(GetEarthDir(tt.installName)))

			dir, _ := getEarthDirAndUser(tt.installName)
			require.Equal(t, tt.wantBase, filepath.Base(dir))
		})
	}
}

//nolint:paralleltest,tparallel // Subtests run sequentially to verify sequential installation name transitions.
func TestGetOrCreateEarthDir_MultiInstallSequencing(t *testing.T) {
	t.Parallel()

	defaultDir := filepath.Base(GetEarthDir(""))
	tests := []struct {
		name        string
		installName string
		wantBase    string
	}{
		{
			name:        "fallback default installation",
			installName: "",
			wantBase:    defaultDir,
		},
		{
			name:        "first custom installation",
			installName: "earth-test-seq-1",
			wantBase:    ".earth-test-seq-1",
		},
		{
			name:        "second custom installation",
			installName: "earth-test-seq-2",
			wantBase:    ".earth-test-seq-2",
		},
		{
			name:        "repeated first custom installation",
			installName: "earth-test-seq-1",
			wantBase:    ".earth-test-seq-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := GetOrCreateEarthDir(tt.installName)
			require.NoError(t, err)
			require.Equal(t, tt.wantBase, filepath.Base(dir))

			if tt.installName != "" {
				t.Cleanup(func() { _ = os.RemoveAll(dir) })
			}

			fi, err := os.Stat(dir)
			require.NoError(t, err)
			require.True(t, fi.IsDir())
		})
	}
}

func TestGetOrCreateEarthDir_TransientFailureDoesNotLatch(t *testing.T) {
	t.Parallel()

	home, _ := getEarthDirAndUser("probe")
	baseHome := filepath.Dir(home)

	collisionName := "earth-test-transient-unlatch"
	collidingPath := filepath.Join(baseHome, "."+collisionName)

	// Create a regular file blocking directory creation
	f, err := os.Create(collidingPath) // #nosec G304
	require.NoError(t, err)
	require.NoError(t, f.Close())

	// Call fails due to file collision
	_, err = GetOrCreateEarthDir(collisionName)
	require.Error(t, err)
	require.Contains(t, err.Error(), "create earth dir")

	// Remove blocking file
	require.NoError(t, os.Remove(collidingPath))
	t.Cleanup(func() { _ = os.RemoveAll(collidingPath) })

	// Subsequent call must succeed and not be permanently latched
	dir, err := GetOrCreateEarthDir(collisionName)
	require.NoError(t, err)
	require.Equal(t, collidingPath, dir)

	fi, err := os.Stat(dir)
	require.NoError(t, err)
	require.True(t, fi.IsDir())
}

func TestGetOrCreateEarthDir_ConcurrentSafe(t *testing.T) {
	t.Parallel()

	installName := "earth-test-concurrent-init"

	var (
		wg      sync.WaitGroup
		errs    = make([]error, 16)
		dirs    = make([]string, 16)
		workers = 16
	)

	home, _ := getEarthDirAndUser(installName)

	t.Cleanup(func() { _ = os.RemoveAll(home) })

	for i := range workers {
		wg.Add(1)

		go func(idx int) {
			defer wg.Done()

			dirs[idx], errs[idx] = GetOrCreateEarthDir(installName)
		}(i)
	}

	wg.Wait()

	for i := range workers {
		require.NoError(t, errs[i], "worker %d failed", i)
		require.Equal(t, home, dirs[i])
	}
}

func TestUserNameFormatting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		user *user.User
		want string
	}{
		{
			name: "nil user",
			user: nil,
			want: "<nil>",
		},
		{
			name: "user with username",
			user: &user.User{Username: "gopher", Uid: "1000"},
			want: "gopher",
		},
		{
			name: "user with empty username falls back to uid",
			user: &user.User{Username: "", Uid: "1001"},
			want: "1001",
		},
		{
			name: "user with empty username and uid",
			user: &user.User{Username: "", Uid: ""},
			want: "<unknown>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := userName(tt.user)
			require.Equal(t, tt.want, got)

			msg := fmt.Sprintf("failed to ensure /dir is owned by %s: err", userName(tt.user))
			require.NotContains(t, msg, "&{")
		})
	}
}
