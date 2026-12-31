package earthfile2llb

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"al.essio.dev/pkg/shellescape"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/llbutil/pllb"
	"github.com/moby/buildkit/client/llb"
)

const maxInlineHeredocBytes = 32 * 1024

// fitsInlineHeredoc checks the shell-escaped argv length and rejects NUL bytes:
// escapeShellSingleQuotes expands each "'" to "'\"'\"'" (+4 bytes) and execve rejects NULs or oversized argv.
func fitsInlineHeredoc(script string) bool {
	return len(script) <= maxInlineHeredocBytes &&
		strings.IndexByte(script, 0) < 0 &&
		len(script)+4*strings.Count(script, "'") <= maxInlineHeredocBytes
}

// defaultCopyTs matches util/llbutil's deterministic COPY timestamp.
var defaultCopyTs = time.Date(2020, 4, 16, 12, 0, 0, 0, time.UTC)

// HeredocFile represents an inline heredoc file to be copied.
type HeredocFile struct {
	Name    string
	Content string
}

// CopyHeredocOpts holds options for Converter.CopyHeredoc.
type CopyHeredocOpts struct {
	Chmod       *fs.FileMode
	Dest        string
	Chown       string
	Files       []HeredocFile
	LocalSrcs   []string
	DisplaySrcs []string
	IsDir       bool
	KeepTs      bool
	KeepOwn     bool
	IfExists    bool
}

// RunHeredoc represents a heredoc document attached to a RUN command.
type RunHeredoc struct {
	Name    string
	Content string
	Chomp   bool
}

// normalizeHeredocFilePath validates and normalizes a COPY heredoc delimiter name
// into a clean, rooted Scratch path (e.g. "app.conf" -> "/app.conf", "sub/a" -> "/sub/a").
func normalizeHeredocFilePath(name string) (string, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return "", fmt.Errorf("invalid heredoc file name %q", name)
	}

	trimmed := strings.TrimPrefix(name, "/")

	for seg := range strings.SplitSeq(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid heredoc file name %q", name)
		}
	}

	return "/" + trimmed, nil
}

func buildHeredocSourceState(files []HeredocFile) (pllb.State, []string, error) {
	seenFiles := make(map[string]struct{}, len(files))
	seenDirs := make(map[string]struct{})
	cleanPaths := make([]string, len(files))

	var heredocFA *pllb.FileAction

	for idx, f := range files {
		cleanPath, err := normalizeHeredocFilePath(f.Name)
		if err != nil {
			return pllb.State{}, nil, err
		}

		if _, dup := seenFiles[cleanPath]; dup {
			return pllb.State{}, nil, fmt.Errorf("duplicate heredoc file path %q", cleanPath)
		}

		if _, isDir := seenDirs[cleanPath]; isDir {
			return pllb.State{}, nil, fmt.Errorf("conflicting heredoc file and directory path %q", cleanPath)
		}

		parentDir := path.Dir(cleanPath)
		_, parentAlreadyCreated := seenDirs[parentDir]

		for dir := parentDir; dir != "/"; dir = path.Dir(dir) {
			if _, seen := seenDirs[dir]; seen {
				break
			}

			if _, isFile := seenFiles[dir]; isFile {
				return pllb.State{}, nil, fmt.Errorf("conflicting heredoc file and directory path %q", dir)
			}

			seenDirs[dir] = struct{}{}
		}

		seenFiles[cleanPath] = struct{}{}
		cleanPaths[idx] = cleanPath

		if parentDir != "/" && !parentAlreadyCreated {
			if heredocFA == nil {
				heredocFA = pllb.Mkdir(parentDir, 0o755, llb.WithParents(true))
			} else {
				heredocFA = heredocFA.Mkdir(parentDir, 0o755, llb.WithParents(true))
			}
		}

		if heredocFA == nil {
			heredocFA = pllb.Mkfile(cleanPath, 0o644, []byte(f.Content))
		} else {
			heredocFA = heredocFA.Mkfile(cleanPath, 0o644, []byte(f.Content))
		}
	}

	return pllb.Scratch().File(heredocFA), cleanPaths, nil
}

// CopyHeredoc applies an inline (or mixed local + inline) heredoc COPY command.
func (c *Converter) CopyHeredoc(ctx context.Context, opts CopyHeredocOpts) error {
	err := c.checkAllowed(copyCmd)
	if err != nil {
		return err
	}

	if len(opts.Files) == 0 {
		return errors.New("CopyHeredoc requires at least one file")
	}

	if opts.Chmod != nil {
		if !c.ftrs.UseChmod {
			return errors.New("COPY --chmod is not supported in this version")
		}

		if *opts.Chmod > 0o7777 {
			return fmt.Errorf("invalid COPY chmod %#o: mode must be between 0 and 07777", *opts.Chmod)
		}
	}

	heredocState, cleanPaths, err := buildHeredocSourceState(opts.Files)
	if err != nil {
		return err
	}

	totalSrcs := len(opts.LocalSrcs) + len(opts.Files)
	destIsDir := opts.Dest == "" ||
		opts.Dest == "." ||
		opts.Dest == ".." ||
		strings.HasSuffix(opts.Dest, "/") ||
		strings.HasSuffix(opts.Dest, "/.") ||
		strings.HasSuffix(opts.Dest, "/..") ||
		totalSrcs > 1

	destAdjusted := opts.Dest
	if destAdjusted == "" {
		destAdjusted = "./"
	} else if destIsDir && !strings.HasSuffix(destAdjusted, "/") {
		destAdjusted += "/"
	}

	var baseCopyOpts []llb.CopyOption
	if !opts.KeepTs {
		baseCopyOpts = append(baseCopyOpts, llb.WithCreatedTime(defaultCopyTs))
	}

	if opts.Chmod != nil {
		baseCopyOpts = append(baseCopyOpts, llb.ChmodOpt{Mode: *opts.Chmod})
	}

	var fa *pllb.FileAction

	if len(opts.LocalSrcs) > 0 {
		fa, err = c.buildLocalCopyActions(opts, destAdjusted, baseCopyOpts)
		if err != nil {
			return err
		}
	}

	heredocOwner := c.copyOwner(false, opts.Chown)
	heredocCopyOpts := make([]llb.CopyOption, 0, 2+len(baseCopyOpts))
	heredocCopyOpts = append(heredocCopyOpts, &llb.CopyInfo{
		FollowSymlinks:      true,
		CopyDirContentsOnly: true,
		AttemptUnpack:       false,
		CreateDestPath:      true,
		// Heredoc delimiters are literal inline filenames that always exist in heredocState.
		AllowWildcard:      false,
		AllowEmptyWildcard: false,
	})

	if heredocOwner != "" {
		heredocCopyOpts = append(heredocCopyOpts, llb.WithUser(heredocOwner))
	}

	heredocCopyOpts = append(heredocCopyOpts, baseCopyOpts...)

	for _, cleanPath := range cleanPaths {
		targetDest := destAdjusted
		if destIsDir && path.Dir(cleanPath) != "/" {
			// Preserve sub/app.conf hierarchy while letting CreateDestPath create missing parent dirs.
			targetDest = path.Join(destAdjusted, strings.TrimPrefix(cleanPath, "/"))
		}

		if fa == nil {
			fa = pllb.Copy(heredocState, cleanPath, targetDest, heredocCopyOpts...)
		} else {
			fa = fa.Copy(heredocState, cleanPath, targetDest, heredocCopyOpts...)
		}
	}

	c.nonSaveCommand()

	prefix, _, err := c.newVertexMeta(ctx, false, false, false, nil)
	if err != nil {
		return err
	}

	displaySrcs := opts.DisplaySrcs
	if len(displaySrcs) == 0 {
		displaySrcs = make([]string, 0, len(opts.LocalSrcs)+len(opts.Files))
		displaySrcs = append(displaySrcs, opts.LocalSrcs...)

		for _, f := range opts.Files {
			displaySrcs = append(displaySrcs, "<<"+f.Name)
		}
	}

	constraintOpt := llb.WithCustomNamef(
		"%sCOPY %s%s%s %s",
		prefix,
		strIf(opts.IsDir && len(opts.LocalSrcs) > 0, "--dir "),
		strIf(opts.IfExists, "--if-exists "),
		strings.Join(displaySrcs, " "),
		opts.Dest,
	)

	// Named USER ownership needs MainState's /etc/passwd; Merge on Scratch() only handles unset USER (0:0).
	// Skip Merge when --chmod is set because copying onto Scratch() applies *opts.Chmod to newly created
	// destination directories in Scratch(), overwriting existing directory modes in MainState on merge
	// (matching upstream moby/buildkit).
	// Skip Merge when MainState is itself Scratch() (Output() == nil), because llb.Merge elides Scratch()
	// and would discard constraintOpt on the returned FileOp.
	if !c.ftrs.UseCopyLink || opts.Chown != "" || opts.Chmod != nil ||
		c.mts.Final.MainImage.Config.User != "" || c.mts.Final.MainState.Output() == nil {
		c.mts.Final.MainState = c.mts.Final.MainState.File(fa, constraintOpt)

		return nil
	}

	cwd, err := c.mts.Final.MainState.GetDir(ctx)
	if err != nil {
		return fmt.Errorf("copyOp CopyHeredoc: %w", err)
	}

	c.mts.Final.MainState = pllb.Merge(
		[]pllb.State{c.mts.Final.MainState, pllb.Scratch().Dir(cwd).File(fa)},
		constraintOpt,
	).Dir(cwd)

	return nil
}

func containsWildcards(name string) bool {
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '\\':
			i++
		case '*', '?', '[':
			return true
		}
	}

	return false
}

func writeEscapedMatchLiteral(sb *strings.Builder, s string) {
	for i := range len(s) {
		b := s[i]
		if b == '\\' || b == '*' || b == '?' || b == '[' {
			sb.WriteByte('\\')
		}

		sb.WriteByte(b)
	}
}

// escapeIfExistsLocalSrc moves leading literal (non-wildcard) segments before
// BuildKit's splitWildcards boundary into filepath.Match by bracket-wrapping
// the first rune of the first segment and escaping literal `\`, `*`, `?`, `[`
// in every promoted literal segment. This ensures BuildKit honors
// AllowEmptyWildcard without changing which files match.
func escapeIfExistsLocalSrc(src string) string {
	src = strings.TrimPrefix(path.Join("/", src), "/")
	if src == "" {
		return ""
	}

	firstSeg, rest, hasMore := strings.Cut(src, "/")
	if containsWildcards(firstSeg) {
		return src
	}

	var sb strings.Builder
	sb.Grow(len(src) + 4)

	r, size := utf8.DecodeRuneInString(firstSeg)

	sb.WriteByte('[')

	if r == '\\' || r == ']' || r == '^' || r == '-' {
		sb.WriteByte('\\')
	}

	sb.WriteString(firstSeg[:size])
	sb.WriteByte(']')
	writeEscapedMatchLiteral(&sb, firstSeg[size:])

	for hasMore {
		seg, next, more := strings.Cut(rest, "/")

		sb.WriteByte('/')

		if containsWildcards(seg) {
			sb.WriteString(rest)

			break
		}

		writeEscapedMatchLiteral(&sb, seg)

		rest, hasMore = next, more
	}

	return sb.String()
}

func (c *Converter) buildLocalCopyActions(
	opts CopyHeredocOpts, destAdjusted string, baseCopyOpts []llb.CopyOption,
) (*pllb.FileAction, error) {
	if c.buildContextFactory == nil {
		return nil, errors.New("CopyHeredoc: build context factory is nil")
	}

	localState := c.resolveLocalCopyState(opts.LocalSrcs)
	localOwner := c.copyOwner(opts.KeepOwn, opts.Chown)
	localCopyOpts := make([]llb.CopyOption, 0, 2+len(baseCopyOpts))
	localCopyOpts = append(localCopyOpts, &llb.CopyInfo{
		FollowSymlinks:      true,
		CopyDirContentsOnly: !opts.IsDir,
		AttemptUnpack:       false,
		CreateDestPath:      true,
		AllowWildcard:       true,
		AllowEmptyWildcard:  opts.IfExists,
	})

	if localOwner != "" {
		localCopyOpts = append(localCopyOpts, llb.WithUser(localOwner))
	}

	localCopyOpts = append(localCopyOpts, baseCopyOpts...)

	var fa *pllb.FileAction

	for _, src := range opts.LocalSrcs {
		if opts.IfExists {
			src = escapeIfExistsLocalSrc(src)
		}

		if fa == nil {
			fa = pllb.Copy(localState, src, destAdjusted, localCopyOpts...)
		} else {
			fa = fa.Copy(localState, src, destAdjusted, localCopyOpts...)
		}
	}

	return fa, nil
}

func isBareRunHeredocArg(args []string, h RunHeredoc) bool {
	decl, ok := parseBareRunHeredocDecl(args)
	return ok && decl.Name == h.Name && decl.Chomp == h.Chomp
}

// setupHeredocRun lowers RUN heredoc commands through three paths:
//  1. Bare RUN <<EOF without a shebang or --entrypoint (and <= 32 KiB post-escape,
//     with no NUL bytes) runs inline via /bin/sh -c, ignoring delimiter quoting.
//  2. Bare RUN <<EOF with a shebang (#!) or --entrypoint, or any script exceeding
//     32 KiB post-escape or containing NUL bytes, mounts an executable script
//     (/dev/pipes/earth-heredoc-script in containers, or a temp file in LOCALLY targets).
//  3. Complex RUN commands (custom interpreter, multiple heredocs, or redirections)
//     are reconstituted verbatim with terminators for /bin/sh -c so POSIX shell rules
//     handle <<- and delimiter quoting.
func (c *Converter) setupHeredocRun(opts *ConvertRunOpts, entrypoint []string) ([]string, string, error) {
	if len(opts.Args) == 0 {
		return nil, "", errors.New("RUN heredoc requires command arguments")
	}

	for _, h := range opts.Heredocs {
		if h.Name == "" || strings.ContainsAny(h.Name, "\n\r\x00") {
			return nil, "", fmt.Errorf("invalid RUN heredoc delimiter %q", h.Name)
		}
	}

	opts.WithShell = true

	var quotedEntrypoint []string
	if opts.WithEntrypoint && len(entrypoint) > 0 {
		quotedEntrypoint = make([]string, len(entrypoint))
		for i, arg := range entrypoint {
			quotedEntrypoint[i] = shellescape.Quote(arg)
		}
	}

	if len(opts.Heredocs) == 1 && isBareRunHeredocArg(opts.Args, opts.Heredocs[0]) {
		finalArgs, err := c.setupBareHeredocRun(opts, quotedEntrypoint)
		if err != nil {
			return nil, "", err
		}

		return finalArgs, summarizeHeredoc(opts.Heredocs[0].Content), nil
	}

	var sb strings.Builder
	if len(quotedEntrypoint) > 0 {
		sb.WriteString(strings.Join(quotedEntrypoint, " "))
		sb.WriteByte(' ')
	}

	sb.WriteString(strings.Join(opts.Args, " "))
	sb.WriteByte('\n')

	for _, h := range opts.Heredocs {
		body := strings.ReplaceAll(h.Content, "\r\n", "\n")

		sb.WriteString(body)

		if body != "" && !strings.HasSuffix(body, "\n") {
			sb.WriteByte('\n')
		}

		sb.WriteString(h.Name)
		sb.WriteByte('\n')
	}

	finalArgs, err := c.runShellHeredoc(opts, sb.String())
	if err != nil {
		return nil, "", err
	}

	return finalArgs, "", nil
}

func (c *Converter) setupBareHeredocRun(opts *ConvertRunOpts, quotedEntrypoint []string) ([]string, error) {
	h := opts.Heredocs[0]

	content := strings.ReplaceAll(h.Content, "\r\n", "\n")
	if h.Chomp {
		content = earthfile.ChompHeredocContent(content)
	}

	if strings.HasPrefix(content, "#!") || len(quotedEntrypoint) > 0 {
		scriptPath, err := c.mountHeredocScript(opts, content)
		if err != nil {
			return nil, err
		}

		return append(quotedEntrypoint, shellescape.Quote(scriptPath)), nil
	}

	return c.runShellHeredoc(opts, content)
}

func (c *Converter) runShellHeredoc(opts *ConvertRunOpts, script string) ([]string, error) {
	if fitsInlineHeredoc(script) {
		return []string{script}, nil
	}

	scriptPath, err := c.mountHeredocScript(opts, script)
	if err != nil {
		return nil, err
	}

	return []string{shellPath, shellescape.Quote(scriptPath)}, nil
}

func (c *Converter) mountHeredocScript(opts *ConvertRunOpts, content string) (string, error) {
	if opts.Locally {
		return c.setupLocalHeredocScript(content)
	}

	return setupContainerHeredocScript(opts, content), nil
}

func (c *Converter) setupLocalHeredocScript(content string) (string, error) {
	tmpDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", fmt.Errorf("resolve temp heredoc script dir: %w", err)
	}

	tmpFile, err := os.CreateTemp(tmpDir, "earth-heredoc-script-*")
	if err != nil {
		return "", fmt.Errorf("create temp heredoc script: %w", err)
	}

	tmpPath := tmpFile.Name()

	ok := false

	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()

	_, err = tmpFile.WriteString(content)
	if err != nil {
		_ = tmpFile.Close()

		return "", fmt.Errorf("write temp heredoc script: %w", err)
	}

	err = tmpFile.Chmod(0o700)
	if err != nil {
		_ = tmpFile.Close()

		return "", fmt.Errorf("chmod temp heredoc script: %w", err)
	}

	err = tmpFile.Close()
	if err != nil {
		return "", fmt.Errorf("close temp heredoc script: %w", err)
	}

	ok = true

	// Callers passing a nil CleanCollection own deleting the returned temp script path.
	if c.opt.CleanCollection != nil {
		c.opt.CleanCollection.Add(func() error {
			err := os.Remove(tmpPath)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}

			return nil
		})
	}

	return tmpPath, nil
}

func setupContainerHeredocScript(opts *ConvertRunOpts, content string) string {
	scriptName := "earth-heredoc-script"
	mountState := pllb.Scratch().File(
		pllb.Mkfile(scriptName, 0o755, []byte(content)),
	)
	scriptPath := "/dev/pipes/" + scriptName
	mount := pllb.AddMount("/dev/pipes", mountState, llb.Readonly)
	opts.extraRunOpts = append(slices.Clip(opts.extraRunOpts), mount)

	return scriptPath
}

const maxHeredocSummaryRunes = 80

func summarizeHeredoc(doc string) string {
	trimmed := strings.TrimSpace(doc)
	if trimmed == "" {
		return ""
	}

	firstLine, _, multiline := strings.Cut(trimmed, "\n")
	firstLine = strings.TrimSpace(firstLine)

	var (
		sb        strings.Builder
		runes     int
		truncated bool
	)

	for _, r := range firstLine {
		switch {
		case r == '\t' || r == '\r':
			r = ' '
		case unicode.IsControl(r):
			continue
		}

		if runes >= maxHeredocSummaryRunes {
			truncated = true
			break
		}

		sb.WriteRune(r)

		runes++
	}

	summary := strings.TrimSpace(sb.String())
	if summary == "" {
		return ""
	}

	if multiline || truncated {
		return summary + "..."
	}

	return summary
}
