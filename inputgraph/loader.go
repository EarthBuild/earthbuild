package inputgraph

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/EarthBuild/earthbuild/buildcontext"
	"github.com/EarthBuild/earthbuild/conslogging"
	"github.com/EarthBuild/earthbuild/domain"
	"github.com/EarthBuild/earthbuild/earthfile2llb/cmdopts"
	"github.com/EarthBuild/earthbuild/features"
	"github.com/EarthBuild/earthbuild/internal/earthfile"
	"github.com/EarthBuild/earthbuild/util/buildkitskipper/hasher"
	"github.com/EarthBuild/earthbuild/util/flagutil"
	"github.com/EarthBuild/earthbuild/variables"
)

var (
	errCannotLoadRemoteTarget = errors.New("cannot load remote target")
	errInvalidRemoteTarget    = errors.New(
		"only remote targets referenced by a complete Git SHA or an explicit tag referenced as 'tags/...' are supported",
	)
	errComplexCondition = errors.New("condition cannot be evaluated")
)

// Stats contains some statistics about the hashing process.
type Stats struct {
	StartTime       time.Time
	TargetsHashed   int
	TargetCacheHits int
	TargetsVisited  int
	Duration        time.Duration
}

type loader struct {
	varCollection  *variables.Collection
	features       *features.Features
	hashCache      map[string][]byte
	resolver       *buildcontext.Resolver
	stats          *Stats
	globalImports  map[string]domain.ImportTrackerVal
	hasher         *hasher.Hasher
	log            *conslogging.ConsoleLogger
	visited        map[string]struct{}
	overridingVars *variables.Scope
	target         domain.Target
	builtinArgs    variables.DefaultArgs
	baseProcessed  bool
	primaryTarget  bool
}

func newLoader(opt HashOpt) *loader {
	h := hasher.New()
	h.HashJSONMarshalled(opt.BuiltinArgs)
	// Other important values are set by load().
	return &loader{
		log:            opt.Log,
		target:         opt.Target,
		visited:        map[string]struct{}{},
		hasher:         h,
		builtinArgs:    opt.BuiltinArgs,
		overridingVars: opt.OverridingVars,
		globalImports:  map[string]domain.ImportTrackerVal{},
		hashCache:      map[string][]byte{},
		// One resolver shared across the whole recursive walk so its
		// gitMetaCache dedups git metadata per local path. Creating it per
		// target re-shells to git (~195ms/target, linear in graph size);
		// shared, it's ~one git invocation per distinct local path.
		resolver:      buildcontext.NewResolver(nil, nil, opt.Log, "", "", "", 0, ""),
		stats:         &Stats{StartTime: time.Now()},
		primaryTarget: true,
	}
}

func (l *loader) handleFrom(ctx context.Context, cmd earthfile.Command) error {
	var opts cmdopts.From

	args, err := flagutil.ParseArgsCleaned(string(earthfile.CmdFrom), &opts, flagutil.GetArgsCopy(cmd))
	if err != nil {
		return err
	}

	fromTarget := args[0]
	if !strings.Contains(fromTarget, "+") {
		return nil
	}

	return l.loadTargetFromString(ctx, fromTarget, args[1:], false, cmd.SourceLocation)
}

func (l *loader) handleBuild(ctx context.Context, cmd earthfile.Command) error {
	var opts cmdopts.Build

	args, err := flagutil.ParseArgsCleaned(string(earthfile.CmdBuild), &opts, flagutil.GetArgsCopy(cmd))
	if err != nil {
		return err
	}

	if len(args) < 1 {
		return newError(cmd.SourceLocation, "missing BUILD arg")
	}

	targetName := args[0]

	argCombos, err := flagutil.BuildArgMatrix(args)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to compute arg matrix")
	}

	for _, args := range argCombos {
		err := l.loadTargetFromString(ctx, targetName, args[1:], opts.PassArgs, cmd.SourceLocation)
		if err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) derefedTarget(targetName string) (domain.Target, error) {
	target, err := domain.ParseTarget(targetName)
	if err != nil {
		return domain.Target{}, fmt.Errorf("failed to parse target %s: %w", targetName, err)
	}

	derefed, _, _, err := l.varCollection.Imports().Deref(target)
	if err != nil {
		return domain.Target{}, fmt.Errorf("failed to deref target %s: %w", target, err)
	}

	targetRef, err := domain.JoinReferences(l.varCollection.AbsRef(), derefed)
	if err != nil {
		return domain.Target{}, fmt.Errorf("failed to join %s and %s: %w", l.target, target, err)
	}

	target, ok := targetRef.(domain.Target)
	if !ok {
		return domain.Target{}, fmt.Errorf("want domain.Target, got %T", targetRef)
	}

	return target, nil
}

func (l *loader) handleCopy(ctx context.Context, cmd earthfile.Command) error {
	var opts cmdopts.Copy

	args, err := flagutil.ParseArgsCleaned(string(earthfile.CmdCopy), &opts, flagutil.GetArgsCopy(cmd))
	if err != nil {
		return err
	}

	if opts.From != "" {
		return newError(cmd.SourceLocation, "COPY --from is not supported")
	}

	if len(args) < 2 {
		return newError(cmd.SourceLocation, "COPY must include a source and destination")
	}

	srcs := args[:len(args)-1]
	mustExist := !opts.IfExists

	if len(cmd.Heredocs) > 0 {
		dest := args[len(args)-1]
		if _, ok := earthfile.ParseHeredocDecl(dest); ok {
			return newError(cmd.SourceLocation, "COPY destination %q cannot be a heredoc; missing destination path", dest)
		}

		nonHeredocSrcs := make([]string, 0, len(srcs))
		heredocIdx := 0

		for _, src := range srcs {
			decl, ok := earthfile.ParseHeredocDecl(src)
			if !ok {
				nonHeredocSrcs = append(nonHeredocSrcs, src)
				continue
			}

			if heredocIdx >= len(cmd.Heredocs) ||
				cmd.Heredocs[heredocIdx].Name != decl.Name ||
				cmd.Heredocs[heredocIdx].FileDescriptor != decl.FileDescriptor {
				return newError(cmd.SourceLocation, "heredoc declaration %q does not match parsed heredoc", src)
			}

			heredocIdx++
		}

		if heredocIdx != len(cmd.Heredocs) {
			return newError(
				cmd.SourceLocation,
				"COPY heredoc count (%d) does not match matched declarations (%d)",
				len(cmd.Heredocs),
				heredocIdx,
			)
		}

		srcs = nonHeredocSrcs
	}

	for _, src := range srcs {
		err := l.handleCopySrc(ctx, cmd, src, mustExist)
		if err != nil {
			return err
		}
	}

	return nil
}

func containsShellExpr(s string) bool {
	var (
		last    string
		depth   int
		hasExpr bool
	)

	scan := bufio.NewScanner(strings.NewReader(s))
	scan.Split(bufio.ScanRunes)

	for scan.Scan() {
		c := scan.Text()
		switch {
		case c == "(" && last == "$":
			hasExpr = true
			depth++
		case c == ")":
			depth--
		}

		if depth < 0 {
			return false
		}

		last = c
	}

	return depth == 0 && hasExpr
}

func (l *loader) handleCopySrc(ctx context.Context, cmd earthfile.Command, src string, mustExist bool) error {
	var (
		classical   bool
		artifactSrc domain.Artifact
		extraArgs   []string
		err         error
	)

	// Complex form with args: (+target --arg=1). We'll wait to expand any args
	// until the full target is processed below.
	//nolint:nestif // TODO(jhorsts): simplify
	if flagutil.IsInParamsForm(src) {
		var artifactName string

		classical = false

		artifactName, extraArgs, err = flagutil.ParseParams(src)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to parse COPY params")
		}

		var expandedArtifact string

		expandedArtifact, err = l.expandArgs(artifactName)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to expand COPY artifact")
		}

		artifactSrc, err = domain.ParseArtifact(expandedArtifact)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to parse artifact")
		}
	} else { // Simpler form: '+target/artifact' or 'file/path'
		var expandedSrc string

		expandedSrc, err = l.expandArgs(src)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to expand COPY artifact")
		}

		artifactSrc, err = domain.ParseArtifact(expandedSrc)
		if err != nil {
			classical = true
		}
	}

	if !classical {
		if len(cmd.Heredocs) > 0 {
			return newError(cmd.SourceLocation, "combining artifacts and heredocs in a single COPY command is not allowed")
		}

		extraArgs, err = l.expandArgsSlice(extraArgs)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to expand args")
		}

		targetName := artifactSrc.Target.String()

		err = l.loadTargetFromString(ctx, targetName, extraArgs, false, cmd.SourceLocation)
		if err != nil {
			return err
		}

		return nil
	}

	// COPY classical (not from another target). The args are expanded here as
	// files and directories will by read from.

	src, err = l.expandArgs(src)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to expand args")
	}

	if containsShellExpr(src) {
		return newError(cmd.SourceLocation, "dynamic COPY source %q cannot be resolved", src)
	}

	var (
		files []string
		path  = filepath.Join(l.target.GetLocalPath(), src)
	)

	files, err = l.expandCopyFiles(path, mustExist)
	if err != nil {
		return addErrorSrc(err, cmd.SourceLocation)
	}

	sort.Strings(files)

	for _, file := range files {
		err = l.hasher.HashFile(ctx, file)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !mustExist {
				continue
			}

			return wrapError(err, cmd.SourceLocation, "failed to hash file %s", path)
		}
	}

	return nil
}

var sha1RE = regexp.MustCompile("^[0-9a-f]{40}$")

func supportedRemoteTarget(t domain.Target) bool {
	return strings.HasPrefix(t.GetTag(), "tags/") || sha1RE.MatchString(t.GetTag())
}

// expandCopyFiles expands a single COPY source into a slice containing all
// nested files. The file names will then be used in our hash.
func (l *loader) expandCopyFiles(src string, mustExist bool) ([]string, error) {
	if strings.Contains(src, "**") {
		return nil, errors.New("globstar (**) not supported")
	}

	if strings.Contains(src, "*") {
		matches, err := filepath.Glob(src)
		if err != nil {
			return nil, fmt.Errorf("unable to expand glob pattern: %w", err)
		}

		return l.expandDirs(matches...)
	}

	stat, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !mustExist {
			return []string{src}, nil
		}

		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	if stat.IsDir() {
		return l.expandDirs(src)
	}

	return []string{src}, nil
}

// expandDirs takes a list of paths (directories and files) and recursively
// expands all directories into a list of nested files. The final list will not
// contain directories.
func (l *loader) expandDirs(dirs ...string) ([]string, error) {
	ret := []string{}

	for _, dir := range dirs {
		stat, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("failed to stat file: %w", err)
		}

		if stat.IsDir() {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, fmt.Errorf("failed to read dir: %w", err)
			}

			children := []string{}

			for _, entry := range entries {
				child := filepath.Join(dir, entry.Name())
				children = append(children, child)
			}

			found, err := l.expandDirs(children...)
			if err != nil {
				return nil, err
			}

			ret = append(ret, found...)
		} else {
			ret = append(ret, dir)
		}
	}

	return uniqStrs(ret), nil
}

func (l *loader) expandArgs(args string) (string, error) {
	expanded, err := l.varCollection.Expand(args, func(_ string) (string, error) {
		return args, nil // Return the original expression so it can be referenced later.
	})
	if err != nil {
		return "", err
	}

	return expanded, nil
}

func (l *loader) expandArgsSlice(args []string) ([]string, error) {
	ret := []string{}

	for _, arg := range args {
		expanded, err := l.expandArgs(arg)
		if err != nil {
			return nil, err
		}

		ret = append(ret, expanded)
	}

	return ret, nil
}

func (l *loader) handleCommand(ctx context.Context, cmd earthfile.Command) error {
	// Hash the raw command. Args will be expanded and hashed later.
	l.hashCommand(cmd)

	// Some commands require more processing.
	//nolint:exhaustive // Only commands modifying build inputs or variables require special handling by the loader.
	switch cmd.Name {
	case earthfile.CmdFrom:
		return l.handleFrom(ctx, cmd)
	case earthfile.CmdBuild:
		return l.handleBuild(ctx, cmd)
	case earthfile.CmdCopy:
		return l.handleCopy(ctx, cmd)
	case earthfile.CmdArg:
		return l.handleArg(cmd, false)
	case earthfile.CmdLet:
		return l.handleLet(cmd)
	case earthfile.CmdSet:
		return l.handleSet(cmd)
	case earthfile.CmdFromDockerfile:
		return l.handleFromDockerfile(ctx, cmd)
	case earthfile.CmdImport:
		return l.handleImport(cmd, false)
	default:
		// By default, no special handling is required. The raw command has been
		// hashed above and all argument values have been hashed independently.
		return nil
	}
}

func (l *loader) handleImport(cmd earthfile.Command, isBase bool) error {
	var alias string
	if len(cmd.Args) == 3 {
		alias = cmd.Args[2]
	}

	err := l.varCollection.Imports().Add(cmd.Args[0], alias, isBase, false, false)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to add import")
	}

	return nil
}

func (l *loader) handleFromDockerfile(ctx context.Context, cmd earthfile.Command) error {
	var opts cmdopts.FromDockerfile

	args, err := flagutil.ParseArgsCleaned(string(earthfile.CmdFromDockerfile), &opts, flagutil.GetArgsCopy(cmd))
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to parse args")
	}

	if opts.Path != "" {
		err = l.handleCopySrc(ctx, cmd, opts.Path, false)
		if err != nil {
			return err
		}
	}

	if len(args) > 0 {
		err = l.handleCopySrc(ctx, cmd, args[0], false)
		if err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) handleArg(cmd earthfile.Command, isBase bool) error {
	opts, key, valueOrNil, err := flagutil.ParseArgArgs(cmd, isBase, l.features.ExplicitGlobal)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to parse args")
	}

	declOpts := []variables.DeclareOpt{
		variables.AsArg(),
	}

	var expanded string

	if valueOrNil != nil {
		expanded, err = l.expandArgs(*valueOrNil)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to expand args")
		}

		declOpts = append(declOpts, variables.WithValue(expanded))
	}

	l.hasher.HashString(fmt.Sprintf("ARG %s=%s", key, expanded))

	if opts.Global {
		declOpts = append(declOpts, variables.AsGlobal())
	}

	_, _, err = l.varCollection.DeclareVar(key, declOpts...)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to declare variable")
	}

	return nil
}

func (l *loader) handleLet(cmd earthfile.Command) error {
	var opts cmdopts.Let

	argsCpy := flagutil.GetArgsCopy(cmd)

	args, err := flagutil.ParseArgsCleaned("LET", &opts, argsCpy)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to parse LET args")
	}
	// performing minimal validation to avoid index out of bound (full validation occurs in the interpreter)
	if len(args) != 3 {
		return newError(cmd.SourceLocation, "failed to parse LET args")
	}

	key := args[0]
	baseVal := args[2]

	val, err := l.expandArgs(baseVal)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to expand LET value %q", baseVal)
	}

	l.hasher.HashString(fmt.Sprintf("LET %s=%s", key, val))

	_, _, err = l.varCollection.DeclareVar(key, variables.WithValue(val))
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to declare variable")
	}

	return nil
}

func (l *loader) handleSet(cmd earthfile.Command) error {
	var opts cmdopts.Set

	argsCpy := flagutil.GetArgsCopy(cmd)

	args, err := flagutil.ParseArgsCleaned("SET", &opts, argsCpy)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to parse SET args")
	}
	// performing minimal validation to avoid index out of bound (full validation occurs in the interpreter)
	if len(args) != 3 {
		return newError(cmd.SourceLocation, "failed to parse SET args")
	}

	key := args[0]
	baseVal := args[2]

	val, err := l.expandArgs(baseVal)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to expand SET value %q", baseVal)
	}

	l.hasher.HashString(fmt.Sprintf("SET %s=%s", key, val))

	err = l.varCollection.UpdateVar(key, val, nil)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to declare variable")
	}

	return nil
}

func (l *loader) handleWith(ctx context.Context, with earthfile.WithStatement) error {
	if with.Command.Name != earthfile.CmdDocker {
		return newError(with.Command.SourceLocation, "expected WITH DOCKER")
	}

	err := l.handleWithDocker(ctx, with.Command)
	if err != nil {
		return err
	}

	return l.loadBlock(ctx, with.Body)
}

func (l *loader) handleWithDocker(ctx context.Context, cmd earthfile.Command) error {
	// Special case since handleWithDocker doesn't get called from handleCommand.
	var err error

	cmd.Args, err = l.expandArgsSlice(cmd.Args)
	if err != nil {
		return wrapError(err, cmd.SourceLocation, "failed to expand args")
	}

	l.hashCommand(cmd)

	var opts cmdopts.WithDocker

	_, err = flagutil.ParseArgsCleaned("WITH DOCKER", &opts, flagutil.GetArgsCopy(cmd))
	if err != nil {
		return newError(cmd.SourceLocation, "failed to parse WITH DOCKER flags")
	}

	for _, load := range opts.Loads {
		_, target, extraArgs, err := flagutil.ParseLoad(load)
		if err != nil {
			return wrapError(err, cmd.SourceLocation, "failed to parse --load value")
		}

		err = l.loadTargetFromString(ctx, target, extraArgs, false, cmd.SourceLocation)
		if err != nil {
			return err
		}
	}

	return nil
}

// evalConditions will first split compound expressions by OR (||) and evaluate
// each set of sub-expressions until a positive result is encountered. When an
// AND (&&) is encountered, the function will recursively call itself to compute
// a final boolean result for that set of expressions.
func evalConditions(c []string) (bool, bool) {
	all := strings.Join(c, " ")
	orGroups := strings.SplitSeq(all, "||")

	for orGroup := range orGroups {
		cur := []string{}
		result, inExpr := false, false

		parts := strings.Split(orGroup, " ")
		for i, v := range parts {
			switch v {
			case "[[", "]]":
				// Extended expressions not yet supported.
				return false, false
			case "[":
				inExpr = true
				cur = make([]string, 0, len(parts))
			case "]":
				if !inExpr {
					return false, false
				}

				var ok bool

				result, ok = evalCondition(cur)
				if !ok {
					return false, false
				}
			case "&&":
				rest, ok := evalConditions(parts[i+1:])
				if !ok {
					return false, false
				}

				result = result && rest
			default:
				cur = append(cur, v)
			}
		}

		if result {
			return true, true
		}
	}

	return false, true
}

// evalCondition will compute the result of a single expression (e.g., '[ true
// ]'). It currently only handles POSIX shell expressions.
func evalCondition(c []string) (bool, bool) {
	// Strip quotes
	for i, v := range c {
		c[i] = strings.Trim(v, ` "`)
	}

	switch len(c) {
	case 1:
		switch c[0] {
		case "true":
			return true, true
		case "false":
			return false, true
		default:
			return len(c[0]) > 0, true
		}
	case 2:
		switch c[0] {
		case "-z":
			return c[1] == "", true
		case "-n":
			return c[1] != "", true
		}
	case 3:
		switch c[1] {
		case "==", "!=", "=", ">", "<", "<=", ">=":
			switch c[1] {
			case "==", "=":
				return c[0] == c[2], true
			case "!=":
				return c[0] != c[2], true
			case ">":
				return c[0] > c[2], true
			case ">=":
				return c[0] >= c[2], true
			case "<":
				return c[0] < c[2], true
			case "<=":
				return c[0] <= c[2], true
			}
		case "-eq", "-ne", "-gt", "-lt", "-le", "-ge":
			a, errA := strconv.Atoi(c[0])

			b, errB := strconv.Atoi(c[2])
			if errA != nil || errB != nil {
				return false, false
			}

			switch c[1] {
			case "-eq":
				return a == b, true
			case "-ne":
				return a != b, true
			case "-gt", ">":
				return a > b, true
			case "-lt", "<":
				return a < b, true
			case "-le", "<=":
				return a <= b, true
			case "-ge", ">=":
				return a >= b, true
			}
		}
	}

	return false, false
}

func (l *loader) handleIf(ctx context.Context, ifStmt earthfile.IfStatement) error {
	l.hashIfStatement(ifStmt)

	err := l.handleIfEval(ctx, ifStmt)
	if err != nil {
		if errors.Is(err, errComplexCondition) {
			return l.handleIfDefault(ctx, ifStmt)
		}

		return err
	}

	return nil
}

func (l *loader) expandAndEval(expr []string) (bool, error) {
	expr, err := l.expandArgsSlice(expr)
	if err != nil {
		return false, err
	}

	result, ok := evalConditions(expr)
	if !ok {
		return false, errComplexCondition
	}

	return result, nil
}

func (l *loader) handleIfEval(ctx context.Context, ifStmt earthfile.IfStatement) error {
	result, err := l.expandAndEval(ifStmt.Expression)
	if err != nil {
		return err
	}

	if result {
		return l.loadBlock(ctx, ifStmt.IfBody)
	}

	for _, elseIf := range ifStmt.ElseIf {
		result, err := l.expandAndEval(elseIf.Expression)
		if err != nil {
			return err
		}

		if result {
			return l.loadBlock(ctx, elseIf.Body)
		}
	}

	if ifStmt.ElseBody != nil {
		return l.loadBlock(ctx, *ifStmt.ElseBody)
	}

	return nil
}

func (l *loader) handleIfDefault(ctx context.Context, ifStmt earthfile.IfStatement) error {
	err := l.loadBlock(ctx, ifStmt.IfBody)
	if err != nil {
		return err
	}

	for _, elseIf := range ifStmt.ElseIf {
		l.hashElseIf(elseIf)

		err = l.loadBlock(ctx, elseIf.Body)
		if err != nil {
			return err
		}
	}

	if ifStmt.ElseBody != nil {
		err = l.loadBlock(ctx, *ifStmt.ElseBody)
		if err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) handleFor(ctx context.Context, forStmt earthfile.ForStatement) error {
	l.hashForStatement(forStmt)

	opts := cmdopts.NewFor()

	args, err := flagutil.ParseArgsCleaned("FOR", opts, forStmt.Args)
	if err != nil {
		return fmt.Errorf("failed to parse FOR args: %w", err)
	}

	expandedArgs, err := l.expandArgsSlice(args)
	if err != nil {
		return err
	}

	name := expandedArgs[0]
	vals := flattenForArgs(expandedArgs, opts.Separators)

	l.hasher.HashInt(len(vals))

	for _, val := range vals {
		l.hasher.HashString(fmt.Sprintf("FOR %s=%s", name, val))
		l.varCollection.SetArg(name, val)

		err := l.loadBlock(ctx, forStmt.Body)
		if err != nil {
			return err
		}

		l.varCollection.UnsetArg(name)
	}

	return nil
}

func flattenForArgs(args []string, seps string) []string {
	// The first 2 args will be the index variable name and IN so we ignore the
	// first 2 values. Example: "FOR idx IN vars..." etc.
	if len(args) < 3 {
		return nil
	}

	var ret []string

	for _, arg := range args[2:] {
		if strings.ContainsAny(arg, seps) {
			found := strings.FieldsFunc(arg, func(r rune) bool {
				return strings.ContainsRune(seps, r)
			})
			ret = append(ret, found...)
		} else {
			ret = append(ret, arg)
		}
	}

	return ret
}

func (l *loader) handleWait(ctx context.Context, waitStmt earthfile.WaitStatement) error {
	l.hashWaitStatement(waitStmt)
	return l.handleStatements(ctx, waitStmt.Body)
}

func (l *loader) handleTry(ctx context.Context, tryStmt earthfile.TryStatement) error {
	l.hashTryStatement()

	err := l.handleStatements(ctx, tryStmt.TryBody)
	if err != nil {
		return err
	}

	if tryStmt.CatchBody != nil {
		err = l.handleStatements(ctx, *tryStmt.CatchBody)
		if err != nil {
			return err
		}
	}

	if tryStmt.FinallyBody != nil {
		err = l.handleStatements(ctx, *tryStmt.FinallyBody)
		if err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) handleStatements(ctx context.Context, stmts []earthfile.Statement) error {
	l.hasher.HashInt(len(stmts))

	for _, stmt := range stmts {
		err := l.handleStatement(ctx, stmt)
		if err != nil {
			return err
		}
	}

	return nil
}

func (l *loader) handleStatement(ctx context.Context, stmt earthfile.Statement) error {
	if stmt.Command != nil {
		return l.handleCommand(ctx, *stmt.Command)
	}

	if stmt.With != nil {
		return l.handleWith(ctx, *stmt.With)
	}

	if stmt.If != nil {
		return l.handleIf(ctx, *stmt.If)
	}

	if stmt.For != nil {
		return l.handleFor(ctx, *stmt.For)
	}

	if stmt.Wait != nil {
		return l.handleWait(ctx, *stmt.Wait)
	}

	if stmt.Try != nil {
		return l.handleTry(ctx, *stmt.Try)
	}

	return errors.New("unexpected statement type")
}

func (l *loader) loadBlock(ctx context.Context, b earthfile.Block) error {
	return l.handleStatements(ctx, b)
}

func (l *loader) forTarget(target domain.Target, args []string, passArgs bool) (*loader, error) {
	fullTargetName := target.String()

	visited := copyVisited(l.visited)
	visited[fullTargetName] = struct{}{}

	flagArgs, err := variables.ParseFlagArgs(args)
	if err != nil {
		return nil, err
	}

	overriding, err := variables.ParseCommandLineArgs(flagArgs)
	if err != nil {
		return nil, err
	}

	if passArgs {
		overriding = variables.CombineScopes(overriding, l.overridingVars)
	}

	ret := &loader{
		log:            l.log,
		target:         target,
		visited:        visited,
		hasher:         hasher.New(),
		builtinArgs:    l.builtinArgs,
		overridingVars: overriding,
		hashCache:      l.hashCache,
		resolver:       l.resolver, // share so gitMetaCache dedups across the walk
		stats:          l.stats,
		primaryTarget:  false,
	}

	if target.IsLocalInternal() {
		ret.baseProcessed = true
		ret.globalImports = l.varCollection.Imports().Global()
	}

	return ret, nil
}

func (l *loader) loadTargetFromString(
	ctx context.Context, targetName string, args []string, passArgs bool, srcLoc earthfile.SourceLocation,
) error {
	targetName, err := l.expandArgs(targetName)
	if err != nil {
		return wrapError(err, srcLoc, "failed to expand args")
	}

	args, err = l.expandArgsSlice(args)
	if err != nil {
		return wrapError(err, srcLoc, "failed to expand args")
	}

	// If the target name contains a variable that hasn't been expanded, we
	// won't be able to explore the rest of the graph and generate a valid hash.
	if containsShellExpr(targetName) {
		return newError(srcLoc, "dynamic target %q cannot be resolved", targetName)
	}

	target, err := l.derefedTarget(targetName)
	if err != nil {
		return addErrorSrc(err, srcLoc)
	}

	if target.IsRemote() {
		if supportedRemoteTarget(target) {
			l.hasher.HashString(target.StringCanonical())
			return nil
		}

		return addErrorSrc(errInvalidRemoteTarget, srcLoc)
	}

	fullTargetName := target.String()
	if fullTargetName == "" {
		return newError(srcLoc, "missing target string")
	}

	if _, exists := l.visited[fullTargetName]; exists {
		// Prevent infinite loops; the converter does a better job since it also
		// looks at args and if conditions.
		return newError(srcLoc, "circular dependency detected; %s already called", fullTargetName)
	}

	newLoader, err := l.forTarget(target, args, passArgs)
	if err != nil {
		return wrapError(err, srcLoc, "failed to create loader for target %q", targetName)
	}

	hash, err := newLoader.load(ctx)
	if err != nil {
		return err
	}

	l.hasher.HashBytes(hash)

	return nil
}

func (l *loader) targetCacheKey() string {
	h := hasher.New()
	h.HashString(l.target.StringCanonical())

	if l.overridingVars != nil {
		for _, val := range l.overridingVars.BuildArgs() {
			h.HashString("VAR " + val)
		}
	}

	return hex.EncodeToString(h.GetHash())
}

func (l *loader) load(ctx context.Context) ([]byte, error) {
	if l.target.IsRemote() {
		return nil, errCannotLoadRemoteTarget
	}

	l.stats.TargetsVisited++

	// We can avoid reprocessing this target if it's already been hashed. This
	// hash key is computed using the canonical target name & the provided
	// arguments.
	cacheKey := l.targetCacheKey()
	if b, ok := l.hashCache[cacheKey]; ok {
		l.stats.TargetCacheHits++
		return b, nil
	}

	buildCtx, err := l.resolver.Resolve(ctx, nil, nil, l.target)
	if err != nil {
		return nil, err
	}

	l.features = buildCtx.Features

	collOpt := variables.NewCollectionOpt{
		Log:            l.log,
		Target:         l.target,
		BuiltinArgs:    l.builtinArgs,
		OverridingVars: l.overridingVars,
		GitMeta:        buildCtx.GitMetadata,
		Features:       l.features,
		GlobalImports:  l.globalImports,
	}
	l.varCollection = variables.NewCollection(collOpt)

	// Ensure that args passed to this target are always hashed. Globals,
	// built-ins, and ARG values are hashed elsewhere.
	if l.overridingVars != nil {
		for _, val := range l.overridingVars.BuildArgs() {
			l.hasher.HashString("VAR " + val)
		}
	}

	ef := buildCtx.Earthfile
	if ef.Version != nil {
		l.hashVersion(*ef.Version)
	}

	// Ensure all "base" target commands are processed once.
	if !l.baseProcessed {
		for _, stmt := range ef.BaseRecipe {
			switch {
			case stmt.Command == nil: // noop
			case stmt.Command.Name == earthfile.CmdImport:
				err = l.handleImport(*stmt.Command, true)
			case stmt.Command.Name == earthfile.CmdArg:
				err = l.handleArg(*stmt.Command, true)
			case stmt.Command.Name == earthfile.CmdFrom:
				err = l.handleFrom(ctx, *stmt.Command)
			}

			if err != nil {
				return nil, err
			}
		}
	}

	isBase := l.target.Target == earthfile.TargetBase

	// Since "base" is always processed above, there's not need to revisit it here.
	if !isBase {
		var block earthfile.Block

		for _, t := range ef.Targets {
			if t.Name == l.target.Target {
				block = t.Recipe
				break
			}
		}

		if block == nil {
			return nil, fmt.Errorf("target %q not found", l.target.Target)
		}

		err = l.loadBlock(ctx, block)
		if err != nil {
			return nil, err
		}
	}

	v := l.hasher.GetHash()
	l.hashCache[cacheKey] = v

	l.stats.TargetsHashed++
	if l.primaryTarget {
		l.stats.Duration = time.Since(l.stats.StartTime)
	}

	return v, nil
}
