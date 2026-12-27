package earthfile2llb

import (
	"context"
	"encoding/json/v2"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"al.essio.dev/pkg/shellescape"
	"github.com/EarthBuild/earthbuild/cleanup"
	"github.com/EarthBuild/earthbuild/conslogging"
	"github.com/EarthBuild/earthbuild/domain"
	"github.com/EarthBuild/earthbuild/features"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/logbus"
	"github.com/EarthBuild/earthbuild/states"
	"github.com/EarthBuild/earthbuild/states/image"
	"github.com/EarthBuild/earthbuild/util/gatewaycrafter"
	"github.com/EarthBuild/earthbuild/util/llbutil/llbfactory"
	"github.com/EarthBuild/earthbuild/util/llbutil/pllb"
	"github.com/EarthBuild/earthbuild/util/llbutil/secretprovider"
	"github.com/EarthBuild/earthbuild/util/platutil"
	"github.com/EarthBuild/earthbuild/util/syncutil/semutil"
	"github.com/EarthBuild/earthbuild/util/syncutil/serrgroup"
	"github.com/EarthBuild/earthbuild/variables"
	"github.com/containerd/platforms"
	"github.com/moby/buildkit/client/llb"
	gwclient "github.com/moby/buildkit/frontend/gateway/client"
	"github.com/moby/buildkit/session/localhost"
	solverpb "github.com/moby/buildkit/solver/pb"
	"github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type noopGwClient struct {
	gwclient.Client
}

func (noopGwClient) Solve(_ context.Context, _ gwclient.SolveRequest) (*gwclient.Result, error) {
	return gwclient.NewResult(), nil
}

type noopMultiImageSolver struct{}

func (noopMultiImageSolver) SolveImages(
	_ context.Context, _ []*states.ImageDef,
) (*states.ImageSolverResults, error) {
	resCh := make(chan *states.ImageResult)
	close(resCh)

	errCh := make(chan error)
	close(errCh)

	return &states.ImageSolverResults{
		ResultChan:  resCh,
		ErrChan:     errCh,
		ReleaseFunc: func() {},
	}, nil
}

func newTestConverter(t *testing.T) *Converter {
	t.Helper()

	platr := platutil.NewResolver(platforms.DefaultSpec())
	ftrs := &features.Features{
		NewPlatform: true,
		UseChmod:    true,
		UseCopyLink: true,
	}
	target := domain.Target{
		LocalPath: ".",
		Target:    "test",
	}
	bus := logbus.New()
	sts := &states.SingleTarget{
		ID:          "test-target-id",
		Target:      target,
		MainState:   pllb.Scratch(),
		MainImage:   image.NewImage(),
		RanFromLike: true,
	}
	logbusTarget, err := bus.Run().NewTarget(sts.ID, target, nil, platr.Current().String(), "local")
	require.NoError(t, err)

	varColl := variables.NewCollection(variables.NewCollectionOpt{
		PlatformResolver: platr,
		OverridingVars:   variables.NewScope(),
		Features:         ftrs,
		Target:           target,
	})

	capSet := solverpb.Caps.CapSet(solverpb.Caps.All())
	logger := conslogging.New(io.Discard, nil, 0, conslogging.Silent, false)

	return &Converter{
		target:          target,
		platr:           platr,
		ftrs:            ftrs,
		logbusTarget:    logbusTarget,
		localWorkingDir: ".",
		opt: ConvertOpt{
			Logbus:                 bus,
			Log:                    logger,
			LLBCaps:                &capSet,
			Features:               ftrs,
			GwClient:               noopGwClient{},
			MultiImageSolver:       noopMultiImageSolver{},
			CacheImports:           states.NewCacheImports(nil),
			Parallelism:            semutil.NewWeighted(1),
			CleanCollection:        cleanup.NewCollection(),
			InternalSecretStore:    secretprovider.NewMutableMapStore(nil),
			LocalStateCache:        NewSharedLocalStateCache(),
			LocalArtifactWhiteList: gatewaycrafter.NewLocalArtifactWhiteList(),
		},
		mts:                 &states.MultiTarget{Final: sts},
		varCollection:       varColl,
		persistentCacheDirs: make(map[string]states.CacheMount),
	}
}

type marshaledLLB struct {
	mkdirs           []*solverpb.FileActionMkDir
	mkfiles          []*solverpb.FileActionMkFile
	copies           []*solverpb.FileActionCopy
	execs            []*solverpb.ExecOp
	localIncludes    [][]string
	customNames      []string
	mergeCustomNames []string
	fileCustomNames  []string
	fileOpVertices   int
}

func marshalStateOps(t *testing.T, st pllb.State) marshaledLLB {
	t.Helper()

	def, err := st.Marshal(t.Context())
	require.NoError(t, err)

	var res marshaledLLB

	for _, dt := range def.Def {
		var op solverpb.Op
		require.NoError(t, op.Unmarshal(dt))

		var customName string
		if meta, ok := def.Metadata[digest.FromBytes(dt)]; ok {
			customName = meta.Description["llb.customname"]
		}

		if execOp := op.GetExec(); execOp != nil {
			res.execs = append(res.execs, execOp)
		}

		if op.GetMerge() != nil && customName != "" {
			res.mergeCustomNames = append(res.mergeCustomNames, customName)
		}

		if srcOp := op.GetSource(); srcOp != nil {
			if patterns := srcOp.GetAttrs()[solverpb.AttrIncludePatterns]; patterns != "" {
				var inc []string
				require.NoError(t, json.Unmarshal([]byte(patterns), &inc))
				res.localIncludes = append(res.localIncludes, inc)
			}
		}

		fileOp := op.GetFile()
		if fileOp == nil {
			continue
		}

		if customName != "" {
			res.fileCustomNames = append(res.fileCustomNames, customName)
		}

		res.fileOpVertices++

		for _, act := range fileOp.GetActions() {
			if mkdir := act.GetMkdir(); mkdir != nil {
				res.mkdirs = append(res.mkdirs, mkdir)
			}

			if mkfile := act.GetMkfile(); mkfile != nil {
				res.mkfiles = append(res.mkfiles, mkfile)
			}

			if cp := act.GetCopy(); cp != nil {
				res.copies = append(res.copies, cp)
			}
		}
	}

	for _, meta := range def.Metadata {
		if name, ok := meta.Description["llb.customname"]; ok {
			res.customNames = append(res.customNames, name)
		}
	}

	return res
}

func assertCopyOwner(t *testing.T, owner *solverpb.ChownOpt, wantUser, wantGroup string) {
	t.Helper()

	require.NotNil(t, owner)

	if wantUser != "" {
		assert.Equal(t, wantUser, owner.GetUser().GetByName().GetName())
		assert.Equal(t, wantGroup, owner.GetGroup().GetByName().GetName())

		return
	}

	assert.Equal(t, &solverpb.UserOpt_ByID{ByID: 0}, owner.GetUser().GetUser())
	assert.Equal(t, &solverpb.UserOpt_ByID{ByID: 0}, owner.GetGroup().GetUser())
}

func TestNormalizeHeredocFilePath(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple delimiter", input: "EOF", want: "/EOF"},
		{name: "filename with extension", input: "app.conf", want: "/app.conf"},
		{name: "glob and utf8 filename", input: "[init]-файл.conf", want: "/[init]-файл.conf"},
		{name: "nested relative path", input: "sub/dir/app.conf", want: "/sub/dir/app.conf"},
		{name: "leading slash normalized", input: "/app.conf", want: "/app.conf"},
		{name: "filename with space", input: "my file", want: "/my file"},
		{name: "empty", input: "", wantErr: true},
		{name: "root slash", input: "/", wantErr: true},
		{name: "double leading slash", input: "//app.conf", wantErr: true},
		{name: "trailing slash", input: "dir/", wantErr: true},
		{name: "dot", input: ".", wantErr: true},
		{name: "dotdot", input: "..", wantErr: true},
		{name: "leading dot segment", input: "./a", wantErr: true},
		{name: "middle dot segment", input: "a/./b", wantErr: true},
		{name: "middle dotdot segment", input: "a/../b", wantErr: true},
		{name: "parent traversal", input: "../etc/passwd", wantErr: true},
		{name: "empty middle segment", input: "a//b", wantErr: true},
		{name: "embedded NUL byte", input: "a\x00b", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := normalizeHeredocFilePath(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "invalid heredoc file name")

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// splitWildcardsForTest mirrors github.com/tonistiigi/fsutil/copy.ResolveWildcards
// because importing fsutil/copy directly would add transitive dependency
// github.com/tonistiigi/dchapes-mode to go.mod.
func splitWildcardsForTest(src string) (d1, d2 string) {
	parts := strings.Split(path.Join("/", src), "/")

	var (
		p1, p2 []string
		found  bool
	)

	for _, part := range parts[1:] {
		if part == "" {
			continue
		}

		if !found && containsWildcards(part) {
			found = true
		}

		if !found {
			p1 = append(p1, part)
		} else {
			p2 = append(p2, part)
		}
	}

	return path.Join(p1...), path.Join(p2...)
}

func resolveWildcardsForTest(root, src string) ([]string, error) {
	d1, d2 := splitWildcardsForTest(src)
	basePath := filepath.Join(root, filepath.FromSlash(d1))

	if d2 == "" {
		_, err := os.Lstat(basePath)
		if err != nil {
			return nil, err
		}

		return []string{d1}, nil
	}

	var matches []string

	err := filepath.Walk(basePath, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		rel, relErr := filepath.Rel(basePath, p)
		if relErr != nil {
			return relErr
		}

		if rel == "." {
			return nil
		}

		match, matchErr := path.Match(d2, filepath.ToSlash(rel))
		if matchErr != nil {
			return matchErr
		}

		if !match {
			return nil
		}

		matches = append(matches, path.Join(d1, filepath.ToSlash(rel)))

		if info.IsDir() {
			return filepath.SkipDir
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return matches, nil
}

func writeTestFixtureFiles(t *testing.T, root string, relPaths []string) {
	t.Helper()

	for _, rel := range relPaths {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte("x"), 0o600))
	}
}

func TestEscapeIfExistsLocalSrc(t *testing.T) {
	t.Parallel()

	emptyRoot := t.TempDir()

	tests := []struct {
		name        string
		src         string
		want        string
		createFiles []string
		distractors []string
		skipFS      bool
	}{
		{name: "empty", src: "", want: "", skipFS: true},
		{name: "dot", src: ".", want: "", skipFS: true},
		{name: "dotdot", src: "..", want: "", skipFS: true},
		{name: "dot slash dot", src: "./.", want: "", skipFS: true},
		{name: "slash dot", src: "/.", want: "", skipFS: true},
		{
			name:        "directory with trailing slash",
			src:         "dir/",
			want:        "[d]ir",
			createFiles: []string{path.Join("dir", "inside.txt")},
			distractors: []string{path.Join("xir", "inside.txt")},
		},
		{
			name:        "cleaned interior dotdot",
			src:         "a/b/../c",
			want:        "[a]/c",
			createFiles: []string{path.Join("a", "c")},
			distractors: []string{path.Join("x", "c")},
		},
		{
			name:        "cleaned wildcard before dotdot",
			src:         "a/*/../missing.txt",
			want:        "[a]/missing.txt",
			createFiles: []string{path.Join("a", "missing.txt")},
			distractors: []string{path.Join("b", "missing.txt")},
		},
		{
			name:        "literal file",
			src:         "foo.txt",
			want:        "[f]oo.txt",
			createFiles: []string{"foo.txt"},
			distractors: []string{"xoo.txt"},
		},
		{
			name:        "nested literal file",
			src:         "a/b.txt",
			want:        "[a]/b.txt",
			createFiles: []string{path.Join("a", "b.txt")},
			distractors: []string{path.Join("x", "b.txt")},
		},
		{
			name:        "top-level star wildcard",
			src:         "*.txt",
			want:        "*.txt",
			createFiles: []string{"one.txt", "two.txt"},
			distractors: []string{"one.md"},
		},
		{
			name:        "subdir wildcard",
			src:         "a/*.txt",
			want:        "[a]/*.txt",
			createFiles: []string{path.Join("a", "one.txt")},
			distractors: []string{path.Join("b", "one.txt"), path.Join("a", "one.md")},
		},
		{
			name:        "subdir missing wildcard",
			src:         "missingdir/*.txt",
			want:        "[m]issingdir/*.txt",
			createFiles: []string{path.Join("missingdir", "a.txt")},
			distractors: []string{path.Join("xissingdir", "a.txt"), path.Join("missingdir", "a.md")},
		},
		{
			name:        "backslash dir before wildcard",
			src:         `a/b\c/*.txt`,
			want:        `[a]/b\\c/*.txt`,
			createFiles: []string{path.Join("a", `b\c`, "one.txt")},
			distractors: []string{path.Join("a", "bc", "one.txt"), path.Join("a", `b\c`, "one.md")},
		},
		{
			name:        "nested backslash directory literal",
			src:         `dir/a\b/x.txt`,
			want:        `[d]ir/a\\b/x.txt`,
			createFiles: []string{path.Join("dir", `a\b`, "x.txt")},
			distractors: []string{path.Join("dir", "ab", "x.txt")},
		},
		{
			name:        "literal containing backslash",
			src:         `foo\bar`,
			want:        `[f]oo\\bar`,
			createFiles: []string{`foo\bar`},
			distractors: []string{"foobar", `foo\`},
		},
		{
			name:        "literal with trailing single backslash",
			src:         `foo\`,
			want:        `[f]oo\\`,
			createFiles: []string{`foo\`},
			distractors: []string{"foo", `foo\\`},
		},
		{
			name:        "literal with trailing double backslash",
			src:         `foo\\`,
			want:        `[f]oo\\\\`,
			createFiles: []string{`foo\\`},
			distractors: []string{`foo\`, "foo"},
		},
		{
			name:        "lone backslash",
			src:         `\`,
			want:        `[\\]`,
			createFiles: []string{`\`},
			distractors: []string{"a", `\\`},
		},
		{
			name:        "double backslash",
			src:         `\\`,
			want:        `[\\]\\`,
			createFiles: []string{`\\`},
			distractors: []string{`\`, "a"},
		},
		{
			name:        "backslash dir containing foo",
			src:         `\/foo`,
			want:        `[\\]/foo`,
			createFiles: []string{path.Join(`\`, "foo")},
			distractors: []string{"foo", path.Join("x", "foo")},
		},
		{
			name:        "backslash dot literal",
			src:         `\.`,
			want:        `[\\].`,
			createFiles: []string{`\.`},
			distractors: []string{"x", `\.foo`},
		},
		{
			name:        "backslash dotdot literal",
			src:         `\..`,
			want:        `[\\]..`,
			createFiles: []string{`\..`},
			distractors: []string{"x", `\.`},
		},
		{
			name:        "backslash dot prefix literal",
			src:         `\.foo`,
			want:        `[\\].foo`,
			createFiles: []string{`\.foo`},
			distractors: []string{".foo", "xfoo"},
		},
		{
			name:        "backslash star prefix literal",
			src:         `\*foo`,
			want:        `[\\]\*foo`,
			createFiles: []string{`\*foo`},
			distractors: []string{"*foo", "xfoo"},
		},
		{
			name:        "backslash bracket prefix literal",
			src:         `\[foo`,
			want:        `[\\]\[foo`,
			createFiles: []string{`\[foo`},
			distractors: []string{"[foo", "afoo"},
		},
		{
			name:        "backslash question prefix literal",
			src:         `\?foo`,
			want:        `[\\]\?foo`,
			createFiles: []string{`\?foo`},
			distractors: []string{"?foo", `\xfoo`},
		},
		{
			name:        "nested backslash question literal",
			src:         `dir/a\?b`,
			want:        `[d]ir/a\\\?b`,
			createFiles: []string{path.Join("dir", `a\?b`)},
			distractors: []string{path.Join("dir", "a?b"), path.Join("dir", `a\xb`)},
		},
		{
			name:        "even backslash before live wildcard",
			src:         `a\\*`,
			want:        `a\\*`,
			createFiles: []string{`a\x`},
			distractors: []string{"ax", "bx"},
		},
		{
			name:        "nested even backslash before live wildcard",
			src:         `dir/a\\*`,
			want:        `[d]ir/a\\*`,
			createFiles: []string{path.Join("dir", `a\x`)},
			distractors: []string{path.Join("dir", "ax")},
		},
		{
			name:        "nested trailing backslash dir entry",
			src:         `a/\/`,
			want:        `[a]/\\`,
			createFiles: []string{path.Join("a", `\`)},
			distractors: []string{path.Join("a", "b")},
		},
		{
			name:        "nested escaped wildcard before live wildcard",
			src:         `dir/a\*b/*.txt`,
			want:        `[d]ir/a\\\*b/*.txt`,
			createFiles: []string{path.Join("dir", `a\*b`, "x.txt")},
			distractors: []string{path.Join("dir", "axb", "x.txt"), path.Join("dir", "a*b", "x.txt")},
		},
		{
			name:        "nested non-leading close bracket literal",
			src:         "dir/a]b",
			want:        "[d]ir/a]b",
			createFiles: []string{path.Join("dir", "a]b")},
			distractors: []string{path.Join("dir", "ab")},
		},
		{
			name:        "leading caret literal",
			src:         "^file",
			want:        `[\^]file`,
			createFiles: []string{"^file"},
			distractors: []string{"afile"},
		},
		{
			name:        "leading close bracket literal",
			src:         "]file",
			want:        `[\]]file`,
			createFiles: []string{"]file"},
			distractors: []string{"afile"},
		},
		{
			name:        "leading hyphen literal",
			src:         "-file",
			want:        `[\-]file`,
			createFiles: []string{"-file"},
			distractors: []string{"afile"},
		},
		{
			name:        "leading bang literal",
			src:         "!file",
			want:        "[!]file",
			createFiles: []string{"!file"},
			distractors: []string{"afile"},
		},
		{
			name:        "utf8 literal",
			src:         "файл.txt",
			want:        "[ф]айл.txt",
			createFiles: []string{"файл.txt"},
			distractors: []string{"xайл.txt"},
		},
		{
			name:   "invalid leading utf8",
			src:    "\xfffoo",
			want:   "[\xff]foo",
			skipFS: true,
		},
	}

	hasWindowsIllegalFilenameChar := func(paths []string) bool {
		return slices.ContainsFunc(paths, func(p string) bool {
			return strings.ContainsAny(p, `\*?<>|:"`)
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := escapeIfExistsLocalSrc(tt.src)
			assert.Equal(t, tt.want, got)

			if tt.skipFS || (runtime.GOOS == "windows" &&
				(hasWindowsIllegalFilenameChar(tt.createFiles) || hasWindowsIllegalFilenameChar(tt.distractors))) {
				return
			}

			presentRoot := t.TempDir()
			writeTestFixtureFiles(t, presentRoot, tt.createFiles)
			writeTestFixtureFiles(t, presentRoot, tt.distractors)

			wantMatches, wantErr := resolveWildcardsForTest(presentRoot, tt.src)
			require.NoError(t, wantErr)

			gotPresentMatches, gotPresentErr := resolveWildcardsForTest(presentRoot, got)
			require.NoError(t, gotPresentErr)
			assert.Equal(t, wantMatches, gotPresentMatches)

			gotMissingMatches, gotMissingErr := resolveWildcardsForTest(emptyRoot, got)
			require.NoError(t, gotMissingErr)
			assert.Empty(t, gotMissingMatches)
		})
	}
}

func TestCopyHeredoc_LLBOps(t *testing.T) {
	t.Parallel()

	chmod600 := fs.FileMode(0o600)
	chmodTooLarge := fs.FileMode(0o10000)
	chmodModeDir := fs.ModeDir | 0o755

	tests := []struct {
		chmod            *fs.FileMode
		name             string
		workdir          string
		dest             string
		imageUser        string
		chown            string
		wantUser         string
		wantGroup        string
		wantCustomName   string
		wantErr          string
		files            []HeredocFile
		localSrcs        []string
		displaySrcs      []string
		wantMkdirs       []string
		wantMkfiles      []string
		wantCopySrcs     []string
		wantCopyDests    []string
		wantLocalInclude []string
		wantFileOpCount  int
		isDir            bool
		ifExists         bool
		keepTs           bool
		keepOwn          bool
		useInclude       bool
		disableChmod     bool
		nonScratchBase   bool
		wantMergeOp      bool
	}{
		{
			name:    "rejects empty files slice",
			files:   nil,
			dest:    "/etc/",
			wantErr: "CopyHeredoc requires at least one file",
		},
		{
			name:    "rejects invalid heredoc file name",
			files:   []HeredocFile{{Name: "../etc/passwd", Content: "bad"}},
			dest:    "/etc/",
			wantErr: "invalid heredoc file name",
		},
		{
			name: "rejects duplicate heredoc file path",
			files: []HeredocFile{
				{Name: "EOF", Content: "a\n"},
				{Name: "EOF", Content: "b\n"},
			},
			dest:    "/etc/",
			wantErr: `duplicate heredoc file path "/EOF"`,
		},
		{
			name: "rejects normalized duplicate heredoc file path",
			files: []HeredocFile{
				{Name: "a", Content: "1\n"},
				{Name: "/a", Content: "2\n"},
			},
			dest:    "/etc/",
			wantErr: `duplicate heredoc file path "/a"`,
		},
		{
			name: "rejects file before directory prefix conflict",
			files: []HeredocFile{
				{Name: "sub", Content: "1\n"},
				{Name: "sub/a", Content: "2\n"},
			},
			dest:    "/etc/",
			wantErr: `conflicting heredoc file and directory path "/sub"`,
		},
		{
			name: "rejects directory prefix before file conflict",
			files: []HeredocFile{
				{Name: "sub/a", Content: "1\n"},
				{Name: "sub", Content: "2\n"},
			},
			dest:    "/etc/",
			wantErr: `conflicting heredoc file and directory path "/sub"`,
		},
		{
			name:         "rejects chmod when UseChmod feature is disabled",
			files:        []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:         "/etc/",
			chmod:        &chmod600,
			disableChmod: true,
			wantErr:      "COPY --chmod is not supported in this version",
		},
		{
			name:    "rejects chmod exceeding 07777",
			files:   []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:    "/etc/",
			chmod:   &chmodTooLarge,
			wantErr: "invalid COPY chmod 010000: mode must be between 0 and 07777",
		},
		{
			name:    "rejects chmod with non-permission mode bits",
			files:   []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:    "/etc/",
			chmod:   &chmodModeDir,
			wantErr: "mode must be between 0 and 07777",
		},
		{
			name:            "copy heredoc into dot directory preserves delimiter filename",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            ".",
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/"},
			wantCustomName:  "COPY <<EOF .",
			wantFileOpCount: 2,
		},
		{
			name:            "copy heredoc to explicit destination file path",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            "/etc/app.conf",
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/etc/app.conf"},
			wantCustomName:  "COPY <<EOF /etc/app.conf",
			wantFileOpCount: 2,
		},
		{
			name: "multiple heredoc files share one heredoc FileOp vertex",
			files: []HeredocFile{
				{Name: "a.conf", Content: "a=1\n"},
				{Name: "b.conf", Content: "b=2\n"},
			},
			dest:            "/etc/conf.d",
			wantMkfiles:     []string{"/a.conf", "/b.conf"},
			wantCopySrcs:    []string{"/a.conf", "/b.conf"},
			wantCopyDests:   []string{"/etc/conf.d/", "/etc/conf.d/"},
			wantCustomName:  "COPY <<a.conf <<b.conf /etc/conf.d",
			wantFileOpCount: 2,
		},
		{
			name:            "inherits active USER ownership when chown is unset",
			files:           []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:            "/etc/",
			imageUser:       "appuser:appgroup",
			wantMkfiles:     []string{"/app.conf"},
			wantCopySrcs:    []string{"/app.conf"},
			wantCopyDests:   []string{"/etc/"},
			wantUser:        "appuser",
			wantGroup:       "appgroup",
			wantCustomName:  "COPY <<app.conf /etc/",
			wantFileOpCount: 2,
		},
		{
			name:            "explicit chown overrides active USER ownership",
			files:           []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:            "/etc/",
			imageUser:       "appuser:appgroup",
			chown:           "customuser:customgroup",
			wantMkfiles:     []string{"/app.conf"},
			wantCopySrcs:    []string{"/app.conf"},
			wantCopyDests:   []string{"/etc/"},
			wantUser:        "customuser",
			wantGroup:       "customgroup",
			wantCustomName:  "COPY <<app.conf /etc/",
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists with bracket and utf8 name disables wildcard globbing",
			files:           []HeredocFile{{Name: "[init]-файл.conf", Content: "data\n"}},
			dest:            "/etc/",
			ifExists:        true,
			wantMkfiles:     []string{"/[init]-файл.conf"},
			wantCopySrcs:    []string{"/[init]-файл.conf"},
			wantCopyDests:   []string{"/etc/"},
			wantCustomName:  "COPY --if-exists <<[init]-файл.conf /etc/",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path preserves hierarchy with chmod 600",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "nested\n"}},
			dest:            "/etc/",
			chmod:           &chmod600,
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/etc/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf /etc/",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path into dot directory preserves relative hierarchy under WORKDIR",
			workdir:         "/app",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "nested\n"}},
			dest:            ".",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/app/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf .",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path into slash-dot directory preserves hierarchy",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "nested\n"}},
			dest:            "/etc/.",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/etc/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf /etc/.",
			wantFileOpCount: 2,
		},
		{
			name:            "dotdot destination under WORKDIR preserves trailing directory slash",
			workdir:         "/app/sub",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            "..",
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/app/"},
			wantCustomName:  "COPY <<EOF ..",
			wantFileOpCount: 2,
		},
		{
			name:            "slash-dotdot destination preserves trailing directory slash",
			workdir:         "/app/sub",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            "/a/b/..",
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/a/"},
			wantCustomName:  "COPY <<EOF /a/b/..",
			wantFileOpCount: 2,
		},
		{
			name:             "mixed local file and heredoc with UseCopyIncludePatterns",
			localSrcs:        []string{"local.txt"},
			files:            []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:      []string{"local.txt", "<<EOF"},
			dest:             "/dest/",
			useInclude:       true,
			wantMkfiles:      []string{"/EOF"},
			wantCopySrcs:     []string{"/local.txt", "/EOF"},
			wantCopyDests:    []string{"/dest/", "/dest/"},
			wantLocalInclude: []string{"local.txt"},
			wantCustomName:   "COPY local.txt <<EOF /dest/",
			wantFileOpCount:  2,
		},
		{
			name:             "mixed local file and heredoc with UseCopyIncludePatterns and if-exists",
			localSrcs:        []string{"local.txt", "missingdir/*.txt"},
			files:            []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:      []string{"local.txt", "missingdir/*.txt", "<<EOF"},
			dest:             "/dest/",
			useInclude:       true,
			ifExists:         true,
			wantMkfiles:      []string{"/EOF"},
			wantCopySrcs:     []string{"/[l]ocal.txt", "/[m]issingdir/*.txt", "/EOF"},
			wantCopyDests:    []string{"/dest/", "/dest/", "/dest/"},
			wantLocalInclude: []string{"local.txt", "missingdir/*.txt"},
			wantCustomName:   "COPY --if-exists local.txt missingdir/*.txt <<EOF /dest/",
			wantFileOpCount:  2,
		},
		{
			name:            "copy heredoc preserves raw CRLF bytes",
			files:           []HeredocFile{{Name: "app.conf", Content: "line1\r\nline2\r\n"}},
			dest:            "/etc/app.conf",
			wantMkfiles:     []string{"/app.conf"},
			wantCopySrcs:    []string{"/app.conf"},
			wantCopyDests:   []string{"/etc/app.conf"},
			wantCustomName:  "COPY <<app.conf /etc/app.conf",
			wantFileOpCount: 2,
		},
		{
			name:            "non-scratch UseCopyLink attaches custom name only to MergeOp",
			nonScratchBase:  true,
			wantMergeOp:     true,
			files:           []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:            "/etc/app.conf",
			wantMkdirs:      []string{"/base"},
			wantMkfiles:     []string{"/app.conf"},
			wantCopySrcs:    []string{"/app.conf"},
			wantCopyDests:   []string{"/etc/app.conf"},
			wantCustomName:  "COPY <<app.conf /etc/app.conf",
			wantFileOpCount: 3,
		},
		{
			name:            "non-scratch UseCopyLink with chmod bypasses MergeOp to preserve parent dir modes",
			nonScratchBase:  true,
			files:           []HeredocFile{{Name: "app.conf", Content: "k=v\n"}},
			dest:            "/etc/app.conf",
			chmod:           &chmod600,
			wantMkdirs:      []string{"/base"},
			wantMkfiles:     []string{"/app.conf"},
			wantCopySrcs:    []string{"/app.conf"},
			wantCopyDests:   []string{"/etc/app.conf"},
			wantCustomName:  "COPY <<app.conf /etc/app.conf",
			wantFileOpCount: 3,
		},
		{
			name:            "empty destination resolves flat heredoc relative to WORKDIR",
			workdir:         "/app",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            "",
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/app/"},
			wantCustomName:  "COPY <<EOF ",
			wantFileOpCount: 2,
		},
		{
			name:            "empty destination resolves nested heredoc relative to WORKDIR",
			workdir:         "/app",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "nested\n"}},
			dest:            "",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/app/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf ",
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists wraps literal file in mixed local and heredoc copy",
			localSrcs:       []string{"local.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{"local.txt", "<<EOF"},
			dest:            "/dest/",
			ifExists:        true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/[l]ocal.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/"},
			wantCustomName:  "COPY --if-exists local.txt <<EOF /dest/",
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists preserves star wildcard in mixed local and heredoc copy",
			localSrcs:       []string{"*.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{"*.txt", "<<EOF"},
			dest:            "/dest/",
			ifExists:        true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/*.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/"},
			wantCustomName:  "COPY --if-exists *.txt <<EOF /dest/",
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists wraps first segment when subdirectory has wildcard",
			localSrcs:       []string{"missingdir/*.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{"missingdir/*.txt", "<<EOF"},
			dest:            "/dest/",
			ifExists:        true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/[m]issingdir/*.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/"},
			wantCustomName:  "COPY --if-exists missingdir/*.txt <<EOF /dest/",
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists escapes backslash and preserves utf8 in mixed local and heredoc copy",
			localSrcs:       []string{`foo\bar`, "файл.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{`foo\bar`, "файл.txt", "<<EOF"},
			dest:            "/dest/",
			ifExists:        true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{`/[f]oo\\bar`, "/[ф]айл.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/", "/dest/"},
			wantCustomName:  `COPY --if-exists foo\bar файл.txt <<EOF /dest/`,
			wantFileOpCount: 2,
		},
		{
			name:            "if-exists preserves root context dot sources in mixed local and heredoc copy",
			localSrcs:       []string{".", "./.", "/."},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{".", "./.", "/.", "<<EOF"},
			dest:            "/dest/",
			ifExists:        true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/", "/", "/", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/", "/dest/", "/dest/"},
			wantCustomName:  "COPY --if-exists . ./. /. <<EOF /dest/",
			wantFileOpCount: 2,
		},
		{
			name:            "keep-ts leaves timestamp unset on both local and heredoc copy actions",
			localSrcs:       []string{"local.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "inline\n"}},
			displaySrcs:     []string{"local.txt", "<<EOF"},
			dest:            "/dest/",
			keepTs:          true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/local.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/"},
			wantCustomName:  "COPY local.txt <<EOF /dest/",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path into relative directory preserves relative hierarchy under WORKDIR",
			workdir:         "/app",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "nested\n"}},
			dest:            "sub2/",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/app/sub2/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf sub2/",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path into dotdot under WORKDIR preserves relative hierarchy",
			workdir:         "/work/child",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "x\n"}},
			dest:            "..",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/work/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf ..",
			wantFileOpCount: 2,
		},
		{
			name:            "nested delimiter path into slash-dotdot preserves relative hierarchy",
			workdir:         "/work/child",
			files:           []HeredocFile{{Name: "sub/app.conf", Content: "x\n"}},
			dest:            "/a/b/..",
			wantMkdirs:      []string{"/sub"},
			wantMkfiles:     []string{"/sub/app.conf"},
			wantCopySrcs:    []string{"/sub/app.conf"},
			wantCopyDests:   []string{"/a/sub/app.conf"},
			wantCustomName:  "COPY <<sub/app.conf /a/b/..",
			wantFileOpCount: 2,
		},
		{
			name:            "isDir without local sources omits --dir from vertex custom name",
			files:           []HeredocFile{{Name: "EOF", Content: "hello\n"}},
			dest:            "/etc/",
			isDir:           true,
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/EOF"},
			wantCopyDests:   []string{"/etc/"},
			wantCustomName:  "COPY <<EOF /etc/",
			wantFileOpCount: 2,
		},
		{
			name:            "mixed keep-own on non-scratch UseCopyLink uses MergeOp and keeps local owner unset",
			nonScratchBase:  true,
			wantMergeOp:     true,
			localSrcs:       []string{"local.txt"},
			files:           []HeredocFile{{Name: "EOF", Content: "hi\n"}},
			displaySrcs:     []string{"local.txt", "<<EOF"},
			dest:            "/dest/",
			keepOwn:         true,
			wantMkdirs:      []string{"/base"},
			wantMkfiles:     []string{"/EOF"},
			wantCopySrcs:    []string{"/local.txt", "/EOF"},
			wantCopyDests:   []string{"/dest/", "/dest/"},
			wantCustomName:  "COPY local.txt <<EOF /dest/",
			wantFileOpCount: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newTestConverter(t)
			c.mts.Final.MainImage.Config.User = tt.imageUser
			c.ftrs.UseCopyIncludePatterns = tt.useInclude

			if tt.disableChmod {
				c.ftrs.UseChmod = false
			}

			if tt.nonScratchBase {
				c.mts.Final.MainState = pllb.Scratch().File(pllb.Mkdir("/base", 0o755, llb.WithParents(true)))
			}

			if tt.workdir != "" {
				c.mts.Final.MainState = c.mts.Final.MainState.Dir(tt.workdir)
			}

			if len(tt.localSrcs) > 0 {
				c.buildContextFactory = llbfactory.Local("context")
			}

			err := c.CopyHeredoc(t.Context(), CopyHeredocOpts{
				Files:       tt.files,
				LocalSrcs:   tt.localSrcs,
				DisplaySrcs: tt.displaySrcs,
				Dest:        tt.dest,
				Chown:       tt.chown,
				Chmod:       tt.chmod,
				IsDir:       tt.isDir,
				IfExists:    tt.ifExists,
				KeepTs:      tt.keepTs,
				KeepOwn:     tt.keepOwn,
			})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			ops := marshalStateOps(t, c.mts.Final.MainState)

			var gotMkdirs, gotMkfiles, gotCopySrcs, gotCopyDests []string

			for _, mkdir := range ops.mkdirs {
				gotMkdirs = append(gotMkdirs, mkdir.GetPath())
				assert.True(t, mkdir.GetMakeParents())
			}

			for idx, mkfile := range ops.mkfiles {
				gotMkfiles = append(gotMkfiles, mkfile.GetPath())

				require.Less(t, idx, len(tt.files))
				assert.Equal(t, []byte(tt.files[idx].Content), mkfile.GetData())
				assert.Equal(t, int32(0o644), mkfile.GetMode())
			}

			for idx, cp := range ops.copies {
				gotCopySrcs = append(gotCopySrcs, cp.GetSrc())
				gotCopyDests = append(gotCopyDests, cp.GetDest())
				isLocalCopy := idx < len(tt.localSrcs)
				assert.Equal(t, isLocalCopy, cp.GetAllowWildcard())
				assert.Equal(t, isLocalCopy && tt.ifExists, cp.GetAllowEmptyWildcard())
				assert.True(t, cp.GetCreateDestPath())

				if tt.chmod != nil {
					assert.Equal(t, int64(*tt.chmod), int64(cp.GetMode()))
				}

				if tt.keepTs {
					assert.Equal(t, int64(-1), cp.GetTimestamp())
				} else {
					assert.Equal(t, defaultCopyTs.UnixNano(), cp.GetTimestamp())
				}

				if isLocalCopy && tt.keepOwn && tt.chown == "" {
					assert.Nil(t, cp.GetOwner())
				} else {
					assertCopyOwner(t, cp.GetOwner(), tt.wantUser, tt.wantGroup)
				}
			}

			assert.Equal(t, tt.wantMkdirs, gotMkdirs)
			assert.Equal(t, tt.wantMkfiles, gotMkfiles)
			assert.Equal(t, tt.wantCopySrcs, gotCopySrcs)
			assert.Equal(t, tt.wantCopyDests, gotCopyDests)

			if tt.wantFileOpCount > 0 {
				assert.Equal(t, tt.wantFileOpCount, ops.fileOpVertices)
			}

			if len(tt.wantLocalInclude) > 0 {
				require.Len(t, ops.localIncludes, 1)
				assert.Equal(t, tt.wantLocalInclude, ops.localIncludes[0])
			}

			matchingCustomNames := 0

			for _, cn := range ops.customNames {
				if strings.HasSuffix(cn, tt.wantCustomName) {
					matchingCustomNames++
				}
			}

			assert.Equal(
				t,
				1,
				matchingCustomNames,
				"custom names %v should contain %q exactly once",
				ops.customNames,
				tt.wantCustomName,
			)

			if tt.wantMergeOp {
				assert.True(
					t,
					slices.ContainsFunc(ops.mergeCustomNames, func(cn string) bool {
						return strings.HasSuffix(cn, tt.wantCustomName)
					}),
					"merge custom names %v did not contain %q",
					ops.mergeCustomNames,
					tt.wantCustomName,
				)
				assert.Empty(t, ops.fileCustomNames)
			} else {
				assert.True(
					t,
					slices.ContainsFunc(ops.fileCustomNames, func(cn string) bool {
						return strings.HasSuffix(cn, tt.wantCustomName)
					}),
					"file custom names %v did not contain %q",
					ops.fileCustomNames,
					tt.wantCustomName,
				)
				assert.Empty(t, ops.mergeCustomNames)
			}
		})
	}
}

func extractMountedScriptData(t *testing.T, runOpts []llb.RunOption) string {
	t.Helper()

	allOpts := append([]llb.RunOption{llb.Args([]string{"true"})}, runOpts...)
	st := pllb.Scratch().Run(allOpts...).Root()
	ops := marshalStateOps(t, st)
	require.Len(t, ops.mkfiles, 1)

	return string(ops.mkfiles[0].GetData())
}

func TestSetupHeredocRun(t *testing.T) {
	t.Parallel()

	bigBody := strings.Repeat("echo line\n", 3500)
	quoteDenseOverCap := strings.Repeat("'", 7000)
	quoteDenseUnderCap := strings.Repeat("'", 6000)
	exactBoundaryInline := strings.Repeat("'", 6553) + "abc"
	exactBoundaryMounted := strings.Repeat("'", 6553) + "abcd"

	tests := []struct {
		name            string
		wantScriptMount string
		wantSummary     string
		args            []string
		entrypoint      []string
		heredocs        []RunHeredoc
		wantFinalArgs   []string
		withEntrypoint  bool
	}{
		{
			name:          "bare shell heredoc runs inline without auto set -e",
			args:          []string{"<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "echo hello\n"}},
			wantFinalArgs: []string{"echo hello\n"},
			wantSummary:   "echo hello",
		},
		{
			name:          "bare FD 0 heredoc runs inline shell",
			args:          []string{"0<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "echo fd0\n"}},
			wantFinalArgs: []string{"echo fd0\n"},
			wantSummary:   "echo fd0",
		},
		{
			name:            "bare shebang heredoc mounts script and keeps WithShell true",
			args:            []string{"<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: "#!/usr/bin/env python3\nprint('ok')\n"}},
			wantFinalArgs:   []string{"/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "#!/usr/bin/env python3\nprint('ok')\n",
			wantSummary:     "#!/usr/bin/env python3...",
		},
		{
			name: "bare tab-chomped shebang heredoc chomps before shebang detection",
			args: []string{"<<-EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "\t#!/bin/sh\n\techo chomped\n",
				Chomp:   true,
			}},
			wantFinalArgs:   []string{"/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "#!/bin/sh\necho chomped\n",
			wantSummary:     "#!/bin/sh...",
		},
		{
			name:            "bare WithEntrypoint mounts raw script without injecting sh shebang or set -e",
			args:            []string{"<<EOF"},
			entrypoint:      []string{"python3", "-u"},
			withEntrypoint:  true,
			heredocs:        []RunHeredoc{{Name: "EOF", Content: "print('entrypoint')\n"}},
			wantFinalArgs:   []string{"python3", "-u", "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "print('entrypoint')\n",
			wantSummary:     "print('entrypoint')",
		},
		{
			name:           "bare WithEntrypoint with empty entrypoint and no shebang falls back to inline shell",
			args:           []string{"<<EOF"},
			withEntrypoint: true,
			heredocs:       []RunHeredoc{{Name: "EOF", Content: "echo fallback\n"}},
			wantFinalArgs:  []string{"echo fallback\n"},
			wantSummary:    "echo fallback",
		},
		{
			name:          "bare CRLF heredoc normalizes line endings without injecting set -e",
			args:          []string{"<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "true\r\n"}},
			wantFinalArgs: []string{"true\n"},
			wantSummary:   "true",
		},
		{
			name:            "bare shell heredoc exceeding 32 KiB falls back to mounted script",
			args:            []string{"<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: bigBody}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: bigBody,
			wantSummary:     "echo line...",
		},
		{
			name: "complex interpreter command reconstitutes POSIX heredoc inline",
			args: []string{"python3", "-u", "<<EOF", "arg1", "\"two words\""},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "import sys\nprint(sys.argv)\n",
			}},
			wantFinalArgs: []string{
				"python3 -u <<EOF arg1 \"two words\"\nimport sys\nprint(sys.argv)\nEOF\n",
			},
		},
		{
			name:           "complex WithEntrypoint below 32 KiB prepends quoted entrypoint inline",
			args:           []string{"-u", "<<EOF"},
			entrypoint:     []string{"my tool", "--flag"},
			withEntrypoint: true,
			heredocs:       []RunHeredoc{{Name: "EOF", Content: "print('hi')\n"}},
			wantFinalArgs:  []string{"'my tool' --flag -u <<EOF\nprint('hi')\nEOF\n"},
		},
		{
			name:            "complex WithEntrypoint exceeding 32 KiB mounts quoted entrypoint script for /bin/sh",
			args:            []string{"-u", "<<EOF"},
			entrypoint:      []string{"my tool", "--flag"},
			withEntrypoint:  true,
			heredocs:        []RunHeredoc{{Name: "EOF", Content: bigBody}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "'my tool' --flag -u <<EOF\n" + bigBody + "EOF\n",
		},
		{
			name: "complex multi-heredoc and FD-prefix command reconstitutes with CRLF normalized",
			args: []string{"<<EOF", "3<<IN1", "awk", "-f", "-"},
			heredocs: []RunHeredoc{
				{Name: "EOF", Content: "BEGIN { print }\r\n"},
				{Name: "IN1", Content: "row1\r\n"},
			},
			wantFinalArgs: []string{
				"<<EOF 3<<IN1 awk -f -\nBEGIN { print }\nEOF\nrow1\nIN1\n",
			},
		},
		{
			name:          "FD-prefixed single heredoc reconstitutes via complex branch",
			args:          []string{"3<<IN1"},
			heredocs:      []RunHeredoc{{Name: "IN1", Content: "data\n"}},
			wantFinalArgs: []string{"3<<IN1\ndata\nIN1\n"},
		},
		{
			name:            "complex heredoc exceeding 32 KiB falls back to mounted script",
			args:            []string{"cat", "<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: bigBody}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "cat <<EOF\n" + bigBody + "EOF\n",
		},
		{
			name:            "bare quote-dense heredoc exceeding 32 KiB after shell escaping falls back to mounted script",
			args:            []string{"<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: quoteDenseOverCap}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: quoteDenseOverCap,
			wantSummary:     strings.Repeat("'", maxHeredocSummaryRunes) + "...",
		},
		{
			name:            "complex quote-dense heredoc exceeding 32 KiB after shell escaping falls back to mounted script",
			args:            []string{"cat", "<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: quoteDenseOverCap}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "cat <<EOF\n" + quoteDenseOverCap + "\nEOF\n",
		},
		{
			name:          "bare quote-dense heredoc within 32 KiB after shell escaping stays inline",
			args:          []string{"<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: quoteDenseUnderCap}},
			wantFinalArgs: []string{quoteDenseUnderCap},
			wantSummary:   strings.Repeat("'", maxHeredocSummaryRunes) + "...",
		},
		{
			name:          "complex quote-dense heredoc within 32 KiB after shell escaping stays inline",
			args:          []string{"cat", "<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: quoteDenseUnderCap}},
			wantFinalArgs: []string{"cat <<EOF\n" + quoteDenseUnderCap + "\nEOF\n"},
		},
		{
			name:          "bare heredoc at exact 32 KiB post-escape boundary stays inline",
			args:          []string{"<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: exactBoundaryInline}},
			wantFinalArgs: []string{exactBoundaryInline},
			wantSummary:   strings.Repeat("'", maxHeredocSummaryRunes) + "...",
		},
		{
			name:            "bare heredoc 1 byte over 32 KiB post-escape boundary mounts script",
			args:            []string{"<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: exactBoundaryMounted}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: exactBoundaryMounted,
			wantSummary:     strings.Repeat("'", maxHeredocSummaryRunes) + "...",
		},
		{
			name:            "bare heredoc containing embedded NUL byte mounts script",
			args:            []string{"<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: "echo a\x00b\n"}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "echo a\x00b\n",
			wantSummary:     "echo ab",
		},
		{
			name:            "complex heredoc containing embedded NUL byte mounts script",
			args:            []string{"cat", "<<EOF"},
			heredocs:        []RunHeredoc{{Name: "EOF", Content: "a\x00b\n"}},
			wantFinalArgs:   []string{shellPath, "/dev/pipes/earth-heredoc-script"},
			wantScriptMount: "cat <<EOF\na\x00b\nEOF\n",
		},
		{
			name:          "piped quoted heredoc preserves complex POSIX lowering and body verbatim",
			args:          []string{"<<'EOF'", "|", "python"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "print(\"hi\")\n"}},
			wantFinalArgs: []string{"<<'EOF' | python\nprint(\"hi\")\nEOF\n"},
		},
		{
			name:          "empty complex heredoc preserves newline before closing delimiter",
			args:          []string{"cat", "<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: ""}},
			wantFinalArgs: []string{"cat <<EOF\nEOF\n"},
		},
		{
			name: "multi-heredoc with empty first body omits extra blank line before first delimiter",
			args: []string{"cat", "<<EOF1", ";", "cat", "<<EOF2"},
			heredocs: []RunHeredoc{
				{Name: "EOF1", Content: ""},
				{Name: "EOF2", Content: "hi\n"},
			},
			wantFinalArgs: []string{"cat <<EOF1 ; cat <<EOF2\nEOF1\nhi\nEOF2\n"},
		},
		{
			name:          "complex chomped heredoc preserves raw leading tabs for shell chomp",
			args:          []string{"cat", "<<-EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "\thello\n", Chomp: true}},
			wantFinalArgs: []string{"cat <<-EOF\n\thello\nEOF\n"},
		},
		{
			name:          "mismatched chomp <<-EOF with Chomp false reconstitutes via complex branch",
			args:          []string{"<<-EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "\techo hi\n", Chomp: false}},
			wantFinalArgs: []string{"<<-EOF\n\techo hi\nEOF\n"},
		},
		{
			name:          "mismatched chomp <<EOF with Chomp true reconstitutes via complex branch",
			args:          []string{"<<EOF"},
			heredocs:      []RunHeredoc{{Name: "EOF", Content: "\techo hi\n", Chomp: true}},
			wantFinalArgs: []string{"<<EOF\n\techo hi\nEOF\n"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &Converter{}
			opts := ConvertRunOpts{
				Args:           tt.args,
				Heredocs:       tt.heredocs,
				WithEntrypoint: tt.withEntrypoint,
			}

			finalArgs, summary, err := c.setupHeredocRun(&opts, tt.entrypoint)
			require.NoError(t, err)
			assert.True(t, opts.WithShell)
			assert.Equal(t, tt.wantFinalArgs, finalArgs)
			assert.Equal(t, tt.wantSummary, summary)

			if tt.wantScriptMount == "" {
				assert.Empty(t, opts.extraRunOpts)
				return
			}

			require.Len(t, opts.extraRunOpts, 1)
			assert.Equal(t, tt.wantScriptMount, extractMountedScriptData(t, opts.extraRunOpts))
		})
	}
}

func TestSetupHeredocRun_InvalidOpts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		args     []string
		heredocs []RunHeredoc
	}{
		{
			name:     "empty args with non-empty heredocs",
			args:     nil,
			heredocs: []RunHeredoc{{Name: "EOF", Content: "echo hi\n"}},
		},
		{
			name:     "empty heredoc delimiter name",
			args:     []string{"cat", "<<EOF"},
			heredocs: []RunHeredoc{{Name: "", Content: "hi\n"}},
		},
		{
			name:     "heredoc delimiter name containing LF",
			args:     []string{"cat", "<<EOF"},
			heredocs: []RunHeredoc{{Name: "EOF\n", Content: "hi\n"}},
		},
		{
			name:     "heredoc delimiter name containing CR",
			args:     []string{"cat", "<<EOF"},
			heredocs: []RunHeredoc{{Name: "EOF\r", Content: "hi\n"}},
		},
		{
			name:     "heredoc delimiter name containing NUL",
			args:     []string{"cat", "<<EOF"},
			heredocs: []RunHeredoc{{Name: "EOF\x00", Content: "hi\n"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &Converter{}
			opts := ConvertRunOpts{
				Args:     tt.args,
				Heredocs: tt.heredocs,
			}

			finalArgs, summary, err := c.setupHeredocRun(&opts, nil)
			require.Error(t, err)
			assert.Nil(t, finalArgs)
			assert.Empty(t, summary)
			assert.False(t, opts.WithShell)
		})
	}
}

func TestSetupHeredocRun_Locally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and 0o700 mode assumptions")
	}

	bigBody := strings.Repeat("echo local\n", 3500)

	tests := []struct {
		name               string
		tmpSubdir          string
		wantFileContent    string
		wantSummary        string
		args               []string
		entrypoint         []string
		heredocs           []RunHeredoc
		wantLeadingArgs    []string
		withEntrypoint     bool
		useCleanCollection bool
		wantQuotedDiffers  bool
	}{
		{
			name:               "nil CleanCollection quotes TMPDIR spaces for bare WithEntrypoint script",
			tmpSubdir:          "dir with spaces",
			args:               []string{"<<EOF"},
			entrypoint:         []string{"python3"},
			withEntrypoint:     true,
			heredocs:           []RunHeredoc{{Name: "EOF", Content: "print('local')\n"}},
			useCleanCollection: false,
			wantLeadingArgs:    []string{"python3"},
			wantFileContent:    "print('local')\n",
			wantSummary:        "print('local')",
			wantQuotedDiffers:  true,
		},
		{
			name:               "non-nil CleanCollection removes temp script on Close",
			tmpSubdir:          "dir with spaces",
			args:               []string{"<<EOF"},
			entrypoint:         []string{"python3"},
			withEntrypoint:     true,
			heredocs:           []RunHeredoc{{Name: "EOF", Content: "echo cleaned\n"}},
			useCleanCollection: true,
			wantLeadingArgs:    []string{"python3"},
			wantFileContent:    "echo cleaned\n",
			wantSummary:        "echo cleaned",
			wantQuotedDiffers:  true,
		},
		{
			name:               "large bare shell heredoc writes script and runs via /bin/sh",
			tmpSubdir:          "plain-tmp",
			args:               []string{"<<EOF"},
			useCleanCollection: true,
			heredocs:           []RunHeredoc{{Name: "EOF", Content: bigBody}},
			wantLeadingArgs:    []string{shellPath},
			wantFileContent:    bigBody,
			wantSummary:        "echo local...",
			wantQuotedDiffers:  false,
		},
		{
			name:               "CRLF tab-chomped shebang heredoc writes LF-normalized chomped script",
			tmpSubdir:          "crlf-tmp",
			args:               []string{"<<-EOF"},
			useCleanCollection: true,
			heredocs:           []RunHeredoc{{Name: "EOF", Content: "\t#!/bin/sh\r\n\ttrue\r\n", Chomp: true}},
			wantFileContent:    "#!/bin/sh\ntrue\n",
			wantSummary:        "#!/bin/sh...",
			wantQuotedDiffers:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := filepath.Join(t.TempDir(), tt.tmpSubdir)
			require.NoError(t, os.MkdirAll(tmpDir, 0o750))
			t.Setenv("TMPDIR", tmpDir)

			var cleanColl *cleanup.Collection
			if tt.useCleanCollection {
				cleanColl = cleanup.NewCollection()
			}

			c := &Converter{
				opt: ConvertOpt{CleanCollection: cleanColl},
			}
			opts := ConvertRunOpts{
				Args:           tt.args,
				Heredocs:       tt.heredocs,
				Locally:        true,
				WithEntrypoint: tt.withEntrypoint,
			}

			finalArgs, summary, err := c.setupHeredocRun(&opts, tt.entrypoint)
			require.NoError(t, err)
			assert.True(t, opts.WithShell)
			assert.Equal(t, tt.wantSummary, summary)

			matches, err := filepath.Glob(filepath.Join(tmpDir, "earth-heredoc-script-*"))
			require.NoError(t, err)
			require.Len(t, matches, 1)

			tmpPath := matches[0]

			t.Cleanup(func() { _ = os.Remove(tmpPath) })

			quotedPath := shellescape.Quote(tmpPath)
			if tt.wantQuotedDiffers {
				assert.NotEqual(t, tmpPath, quotedPath)
			}

			assert.Equal(t, slices.Concat(tt.wantLeadingArgs, []string{quotedPath}), finalArgs)

			info, err := os.Stat(tmpPath)
			require.NoError(t, err)
			assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())

			data, err := fs.ReadFile(os.DirFS(tmpDir), filepath.Base(tmpPath))
			require.NoError(t, err)
			assert.Equal(t, tt.wantFileContent, string(data))

			if cleanColl != nil {
				assert.Empty(t, cleanColl.Close())

				_, statErr := os.Stat(tmpPath)
				assert.ErrorIs(t, statErr, os.ErrNotExist)
			}
		})
	}

	t.Run("relative TMPDIR canonicalizes temp script path to absolute", func(t *testing.T) {
		baseDir := t.TempDir()
		otherDir := t.TempDir()
		t.Chdir(baseDir)

		wd, err := os.Getwd()
		require.NoError(t, err)

		require.NoError(t, os.MkdirAll("rel-tmp", 0o750))
		t.Setenv("TMPDIR", "./rel-tmp")

		cleanColl := cleanup.NewCollection()
		c := &Converter{
			opt: ConvertOpt{CleanCollection: cleanColl},
		}
		opts := ConvertRunOpts{
			Args:     []string{"<<EOF"},
			Heredocs: []RunHeredoc{{Name: "EOF", Content: "#!/bin/sh\necho rel\n"}},
			Locally:  true,
		}

		finalArgs, summary, err := c.setupHeredocRun(&opts, nil)
		require.NoError(t, err)
		assert.True(t, opts.WithShell)
		assert.Equal(t, "#!/bin/sh...", summary)

		wantTmpDir := filepath.Join(wd, "rel-tmp")
		matches, err := filepath.Glob(filepath.Join(wantTmpDir, "earth-heredoc-script-*"))
		require.NoError(t, err)
		require.Len(t, matches, 1)

		tmpPath := matches[0]

		t.Cleanup(func() { _ = os.Remove(tmpPath) })

		assert.True(t, filepath.IsAbs(tmpPath))
		assert.Equal(t, []string{shellescape.Quote(tmpPath)}, finalArgs)

		t.Chdir(otherDir)
		assert.Empty(t, cleanColl.Close())

		_, statErr := os.Stat(tmpPath)
		assert.ErrorIs(t, statErr, os.ErrNotExist)
	})
}

func TestInternalRun_Heredoc(t *testing.T) {
	t.Parallel()

	bigBody := strings.Repeat("echo line\n", 3500)

	tests := []struct {
		name               string
		buildArgKey        string
		buildArgVal        string
		wantCmdContains    string
		wantCmdNotContains string
		wantExportContains string
		wantScriptMount    string
		entrypoint         []string
		args               []string
		heredocs           []RunHeredoc
		withEntrypoint     bool
		noCache            bool
		wantNoScriptMount  bool
	}{
		{
			name:           "entrypoint slice backing array is not mutated and raw script runs under entrypoint",
			entrypoint:     []string{"python3", "-u"},
			withEntrypoint: true,
			args:           []string{"<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "print(1)\n",
			}},
			wantCmdContains: "python3 -u /dev/pipes/earth-heredoc-script",
		},
		{
			name:           "shell entrypoint quotes multi-word -c argument for heredoc run",
			entrypoint:     []string{"/bin/sh", "-c", "exit 7"},
			withEntrypoint: true,
			args:           []string{"<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "echo ignored\n",
			}},
			wantCmdContains: shellescape.Quote("/bin/sh -c 'exit 7' /dev/pipes/earth-heredoc-script"),
		},
		{
			name:           "python entrypoint quotes script with spaces and semicolons for heredoc run",
			entrypoint:     []string{"python3", "-c", "import sys; exec(open(sys.argv[1]).read())"},
			withEntrypoint: true,
			args:           []string{"<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "print(1)\n",
			}},
			wantCmdContains: shellescape.Quote(
				"python3 -c 'import sys; exec(open(sys.argv[1]).read())' /dev/pipes/earth-heredoc-script",
			),
		},
		{
			name:           "bare WithEntrypoint with empty entrypoint takes normal inline shell path",
			withEntrypoint: true,
			args:           []string{"<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "echo inline\n",
			}},
			wantCmdContains:   "'echo inline\n'",
			wantNoScriptMount: true,
		},
		{
			name:           "complex WithEntrypoint below 32 KiB prepends quoted entrypoint inline",
			entrypoint:     []string{"python3", "-c", "import sys; exec(sys.stdin.read())"},
			withEntrypoint: true,
			args:           []string{"arg1", "<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "print(1)\n",
			}},
			wantCmdContains: shellescape.Quote(
				"python3 -c 'import sys; exec(sys.stdin.read())' arg1 <<EOF\nprint(1)\nEOF\n",
			),
			wantNoScriptMount: true,
		},
		{
			name:           "complex WithEntrypoint over 32 KiB mounts script and runs /bin/sh directly",
			entrypoint:     []string{"my tool", "--flag"},
			withEntrypoint: true,
			args:           []string{"arg1", "<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: bigBody,
			}},
			wantCmdContains:    shellPath + " /dev/pipes/earth-heredoc-script",
			wantCmdNotContains: "'my tool' --flag " + shellPath,
			wantScriptMount:    "'my tool' --flag arg1 <<EOF\n" + bigBody + "EOF\n",
		},
		{
			name:        "complex script-mode heredoc with no-cache exports build arg and passes UUID as shell $0",
			buildArgKey: "MY_VAR",
			buildArgVal: "hello world",
			args:        []string{"python3", "<<EOF", "arg1"},
			noCache:     true,
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "import os\n",
			}},
			wantExportContains: "MY_VAR='hello world'",
			wantCmdContains:    "python3 <<EOF arg1\nimport os\nEOF\n",
		},
		{
			name:        "shebang heredoc exports active build arg via shell wrapper",
			buildArgKey: "APP_ENV",
			buildArgVal: "prod",
			args:        []string{"<<EOF"},
			heredocs: []RunHeredoc{{
				Name:    "EOF",
				Content: "#!/usr/bin/env python3\nprint(1)\n",
			}},
			wantExportContains: "APP_ENV=prod",
			wantCmdContains:    "/dev/pipes/earth-heredoc-script",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := newTestConverter(t)

			var backing []string
			if len(tt.entrypoint) > 0 {
				backing = make([]string, 0, len(tt.entrypoint)+2)
				backing = append(backing, tt.entrypoint...)
				backing = append(backing, "sentinel-0", "sentinel-1")
				c.mts.Final.MainImage.Config.Entrypoint = backing[:len(tt.entrypoint)]
			}

			if tt.buildArgKey != "" {
				_, _, err := c.varCollection.DeclareVar(
					tt.buildArgKey,
					variables.AsArg(),
					variables.WithValue(tt.buildArgVal),
				)
				require.NoError(t, err)
			}

			st, err := c.internalRun(t.Context(), ConvertRunOpts{
				CommandName:    "RUN",
				Args:           tt.args,
				Heredocs:       tt.heredocs,
				WithEntrypoint: tt.withEntrypoint,
				NoCache:        tt.noCache,
			})
			require.NoError(t, err)

			if len(tt.entrypoint) > 0 {
				assert.Equal(t, tt.entrypoint, c.mts.Final.MainImage.Config.Entrypoint)
				assert.Equal(t, []string{"sentinel-0", "sentinel-1"}, backing[len(tt.entrypoint):])
			}

			ops := marshalStateOps(t, st)
			require.Len(t, ops.execs, 1)

			execArgs := ops.execs[0].GetMeta().GetArgs()
			require.GreaterOrEqual(t, len(execArgs), 3)
			assert.Equal(t, shellPath, execArgs[0])
			assert.Equal(t, "-c", execArgs[1])
			assert.Contains(t, execArgs[2], tt.wantCmdContains)

			if tt.wantCmdNotContains != "" {
				assert.NotContains(t, execArgs[2], tt.wantCmdNotContains)
			}

			if tt.wantExportContains != "" {
				assert.Contains(t, execArgs[2], tt.wantExportContains)
			}

			if tt.wantNoScriptMount {
				assert.Empty(t, ops.mkfiles)
			}

			if tt.wantScriptMount != "" {
				require.Len(t, ops.mkfiles, 1)
				assert.Equal(t, tt.wantScriptMount, string(ops.mkfiles[0].GetData()))
			}

			if tt.noCache {
				require.Len(t, execArgs, 4)
				assert.True(t, strings.HasPrefix(execArgs[3], "#"))
				assert.NotContains(t, execArgs[2], execArgs[3])
			} else {
				assert.Len(t, execArgs, 3)
			}
		})
	}
}

func TestEndToEndHeredoc_CRLF(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		earthfile        string
		wantMkfileData   string
		wantCustomName   string
		wantExecContains []string
	}{
		{
			name:             "quoted bare RUN heredoc normalizes CRLF to LF",
			earthfile:        "VERSION 0.8\r\nFROM scratch\r\nRUN <<'EOF'\r\ntrue\r\nEOF\r\n",
			wantCustomName:   "RUN <<'EOF' (true)",
			wantExecContains: []string{"'true\n'"},
		},
		{
			name:             "unquoted bare RUN heredoc exports ARG to shell and normalizes CRLF to LF",
			earthfile:        "VERSION 0.8\r\nFROM scratch\r\nARG MSG=hello\r\nRUN <<EOF\r\necho $MSG\r\nEOF\r\n",
			wantCustomName:   "RUN <<EOF (echo $MSG)",
			wantExecContains: []string{"MSG=hello", "'echo $MSG\n'"},
		},
		{
			name:             "complex RUN heredoc omits summary from custom name",
			earthfile:        "VERSION 0.8\r\nFROM scratch\r\nRUN sh <<EOF\r\necho hi\r\nEOF\r\n",
			wantCustomName:   "RUN sh <<EOF",
			wantExecContains: []string{"'sh <<EOF\necho hi\nEOF\n'"},
		},
		{
			name:           "quoted COPY heredoc preserves raw CRLF bytes",
			earthfile:      "VERSION 0.8\r\nFROM scratch\r\nCOPY <<'EOF' /etc/app.conf\r\nk=val\r\nEOF\r\n",
			wantMkfileData: "k=val\r\n",
		},
		{
			name: "unquoted tab-chomped COPY heredoc expands vars and preserves CRLF bytes",
			earthfile: "VERSION 0.8\r\nFROM scratch\r\nARG MSG=val\r\n" +
				"COPY <<-EOF /etc/app.conf\r\n\tk=$MSG\r\nEOF\r\n",
			wantMkfileData: "k=val\r\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ef, err := earthfile.Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)

			c := newTestConverter(t)
			interp := newInterpreter(
				c,
				domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
				true,
				false,
				c.opt.Log,
				nil,
			)
			require.NoError(t, interp.Run(t.Context(), ef))

			ops := marshalStateOps(t, c.mts.Final.MainState)

			if tt.wantCustomName != "" {
				assert.True(
					t,
					slices.ContainsFunc(ops.customNames, func(cn string) bool {
						return strings.HasSuffix(cn, tt.wantCustomName)
					}),
					"custom names %v did not contain %q",
					ops.customNames,
					tt.wantCustomName,
				)
			}

			if len(tt.wantExecContains) > 0 {
				require.Len(t, ops.execs, 1)

				execArgs := ops.execs[0].GetMeta().GetArgs()
				require.Len(t, execArgs, 3)
				assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])

				for _, substr := range tt.wantExecContains {
					assert.Contains(t, execArgs[2], substr)
				}

				assert.NotContains(t, execArgs[2], "\r")

				return
			}

			require.Len(t, ops.mkfiles, 1)
			assert.Equal(t, []byte(tt.wantMkfileData), ops.mkfiles[0].GetData())
		})
	}
}

func TestWithDockerRun_Heredoc(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		earthfile       string
		wantScriptMount string
		wantUserCmd     string
		wantCustomName  string
		useRegistry     bool
	}{
		{
			name: "tar runner POSIX sh -s heredoc reconstitutes command and normalizes CRLF",
			earthfile: "VERSION 0.8\r\nFROM scratch\r\nWITH DOCKER\r\n" +
				"    RUN sh -s arg1 \"two words\" <<'EOF'\r\necho \"$1|$2\"\r\nEOF\r\nEND\r\n",
			useRegistry:    false,
			wantUserCmd:    "'sh -s arg1 \"two words\" <<'\"'\"'EOF'\"'\"'\necho \"$1|$2\"\nEOF\n'",
			wantCustomName: "WITH DOCKER RUN  --privileged sh -s arg1 \"two words\" <<'EOF'",
		},
		{
			name: "tar runner bare CRLF heredoc uses inline fast path",
			earthfile: "VERSION 0.8\r\nFROM scratch\r\nWITH DOCKER\r\n" +
				"    RUN <<'EOF'\r\ntrue\r\nEOF\r\nEND\r\n",
			useRegistry:    false,
			wantUserCmd:    "'true\n'",
			wantCustomName: "WITH DOCKER RUN  --privileged <<'EOF' (true)",
		},
		{
			name: "tar runner bare shebang heredoc mounts script and normalizes CRLF",
			earthfile: "VERSION 0.8\r\nFROM scratch\r\nWITH DOCKER\r\n" +
				"    RUN <<'EOF'\r\n#!/bin/sh\r\necho ok\r\nEOF\r\nEND\r\n",
			useRegistry:     false,
			wantScriptMount: "#!/bin/sh\necho ok\n",
			wantUserCmd:     "'/dev/pipes/earth-heredoc-script'",
			wantCustomName:  "WITH DOCKER RUN  --privileged <<'EOF' (#!/bin/sh...)",
		},
		{
			name: "registry runner POSIX sh -s heredoc reconstitutes command and normalizes CRLF",
			earthfile: "VERSION 0.8\r\nFROM scratch\r\nWITH DOCKER\r\n" +
				"    RUN sh -s arg1 \"two words\" <<'EOF'\r\necho \"$1|$2\"\r\nEOF\r\nEND\r\n",
			useRegistry:    true,
			wantUserCmd:    "'sh -s arg1 \"two words\" <<'\"'\"'EOF'\"'\"'\necho \"$1|$2\"\nEOF\n'",
			wantCustomName: "WITH DOCKER RUN  --privileged sh -s arg1 \"two words\" <<'EOF'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ef, err := earthfile.Parse("Earthfile", tt.earthfile)
			require.NoError(t, err)

			c := newTestConverter(t)
			c.ftrs.UseRegistryForWithDocker = tt.useRegistry

			eg, ctx := serrgroup.WithContext(t.Context())
			c.opt.ErrorGroup = eg

			interp := newInterpreter(
				c,
				domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
				true,
				false,
				c.opt.Log,
				nil,
			)
			require.NoError(t, interp.Run(ctx, ef))
			require.NoError(t, eg.Wait())

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.execs, 2)

			execArgs := ops.execs[1].GetMeta().GetArgs()
			require.Len(t, execArgs, 3)
			assert.Equal(t, []string{shellPath, "-c"}, execArgs[:2])

			flags, userCmd, found := strings.Cut(execArgs[2], " -- ")
			require.True(t, found)
			assert.Contains(t, flags, dockerdWrapperPath+" execute")
			assert.Contains(t, userCmd, tt.wantUserCmd)
			assert.NotContains(t, userCmd, "\r")

			if tt.wantScriptMount == "" {
				assert.Empty(t, ops.mkfiles)
			} else {
				require.Len(t, ops.mkfiles, 1)
				assert.Equal(t, []byte(tt.wantScriptMount), ops.mkfiles[0].GetData())
			}

			assert.True(
				t,
				slices.ContainsFunc(ops.customNames, func(cn string) bool {
					return strings.HasSuffix(cn, tt.wantCustomName)
				}),
				"custom names %v did not contain %q",
				ops.customNames,
				tt.wantCustomName,
			)
			assert.Empty(t, c.opt.CleanCollection.Close())
		})
	}
}

func TestWithDockerRun_HeredocLocally(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell and 0o700 mode assumptions")
	}

	tests := []struct {
		name             string
		tmpSubdir        string
		useRegistry      bool
		useLocalRegistry bool
	}{
		{
			name:             "local tar runner writes LF shebang script and cleans up",
			tmpSubdir:        "dir with spaces",
			useRegistry:      false,
			useLocalRegistry: false,
		},
		{
			name:             "local registry runner writes LF shebang script and cleans up",
			tmpSubdir:        "local-reg-tmp",
			useRegistry:      true,
			useLocalRegistry: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := filepath.Join(t.TempDir(), tt.tmpSubdir)
			require.NoError(t, os.MkdirAll(tmpDir, 0o750))
			t.Setenv("TMPDIR", tmpDir)

			ef, err := earthfile.Parse(
				"Earthfile",
				"VERSION 0.8\r\nLOCALLY\r\nWITH DOCKER\r\n"+
					"    RUN <<-EOF\r\n\t#!/bin/sh\r\n\techo ok\r\nEOF\r\nEND\r\n",
			)
			require.NoError(t, err)

			c := newTestConverter(t)
			c.platr.AllowNativeAndUser = true
			c.ftrs.UseRegistryForWithDocker = tt.useRegistry
			c.opt.UseLocalRegistry = tt.useLocalRegistry
			c.opt.AllowLocally = true

			eg, ctx := serrgroup.WithContext(t.Context())
			c.opt.ErrorGroup = eg

			interp := newInterpreter(
				c,
				domain.Target{LocalPath: ".", Target: earthfile.TargetBase},
				true,
				false,
				c.opt.Log,
				nil,
			)
			require.NoError(t, interp.Run(ctx, ef))
			require.NoError(t, eg.Wait())

			matches, err := filepath.Glob(filepath.Join(tmpDir, "earth-heredoc-script-*"))
			require.NoError(t, err)
			require.Len(t, matches, 1)

			tmpPath := matches[0]

			t.Cleanup(func() { _ = os.Remove(tmpPath) })

			info, err := os.Stat(tmpPath)
			require.NoError(t, err)
			assert.Equal(t, fs.FileMode(0o700), info.Mode().Perm())

			data, err := fs.ReadFile(os.DirFS(tmpDir), filepath.Base(tmpPath))
			require.NoError(t, err)
			assert.Equal(t, "#!/bin/sh\necho ok\n", string(data))

			ops := marshalStateOps(t, c.mts.Final.MainState)
			require.Len(t, ops.execs, 1)

			execArgs := ops.execs[0].GetMeta().GetArgs()
			require.Len(t, execArgs, 4)
			assert.Equal(t, []string{localhost.RunOnLocalHostMagicStr, shellPath, "-c"}, execArgs[:3])

			quotedPath := shellescape.Quote(tmpPath)
			wantLocalCmd := "'" + escapeShellSingleQuotes(quotedPath) + "'"
			assert.Contains(t, execArgs[3], wantLocalCmd)
			assert.NotContains(t, execArgs[3], "\r")

			assert.True(
				t,
				slices.ContainsFunc(ops.customNames, func(cn string) bool {
					return strings.HasSuffix(cn, "WITH DOCKER RUN  <<-EOF (#!/bin/sh...)")
				}),
				"custom names %v did not contain %q",
				ops.customNames,
				"WITH DOCKER RUN  <<-EOF (#!/bin/sh...)",
			)

			assert.Empty(t, c.opt.CleanCollection.Close())

			_, statErr := os.Stat(tmpPath)
			assert.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}

func TestSummarizeHeredoc(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "single line",
			doc:  "echo hello",
			want: "echo hello",
		},
		{
			name: "multi-line LF",
			doc:  "#!/bin/sh\necho ok\n",
			want: "#!/bin/sh...",
		},
		{
			name: "multi-line CRLF",
			doc:  "#!/bin/sh\r\necho ok\r\n",
			want: "#!/bin/sh...",
		},
		{
			name: "tab-chomped leading tabs",
			doc:  "\t\t#!/bin/sh\n\techo ok\n",
			want: "#!/bin/sh...",
		},
		{
			name: "empty body",
			doc:  "",
			want: "",
		},
		{
			name: "whitespace-only body",
			doc:  " \t\r\n\t ",
			want: "",
		},
		{
			name: "control bytes NUL, ANSI ESC, and mid-line CR sanitized",
			doc:  "a\x00b\x1b[31mred\rc\t\x7fd",
			want: "ab[31mred c d",
		},
		{
			name: "C1 control runes sanitized",
			doc:  "\u0080\u009b31mred\u009d0;title\x07ok",
			want: "31mred0;titleok",
		},
		{
			name: "control-only body",
			doc:  "\x00\x01\x1b\x7f",
			want: "",
		},
		{
			name: "exact 80-rune boundary",
			doc:  strings.Repeat("a", 80),
			want: strings.Repeat("a", 80),
		},
		{
			name: "over 80 ASCII runes truncated",
			doc:  strings.Repeat("a", 81),
			want: strings.Repeat("a", 80) + "...",
		},
		{
			name: "over 80 multi-byte UTF-8 runes truncated cleanly",
			doc:  strings.Repeat("é", 81),
			want: strings.Repeat("é", 80) + "...",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := summarizeHeredoc(tt.doc)
			assert.Equal(t, tt.want, got)
			assert.True(t, utf8.ValidString(got))
		})
	}
}

func TestSetupLocalHeredocScript_CleanupIgnoresAlreadyRemoved(t *testing.T) {
	t.Parallel()

	c := newTestConverter(t)
	tmpPath, err := c.setupLocalHeredocScript("#!/bin/sh\necho ok\n")
	require.NoError(t, err)

	t.Cleanup(func() { _ = os.Remove(tmpPath) })

	require.NoError(t, os.Remove(tmpPath))
	assert.Empty(t, c.opt.CleanCollection.Close())
}
