package earthfile

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// itemType identifies the type of lex items.
type itemType int

// itemType constants.
const (
	// itemError represents an error.
	itemError itemType = iota // error occurred; value is text of error
	itemEOF
	itemNL      // newline
	itemIndent  // indentation increase
	itemDedent  // indentation decrease
	itemWS      // whitespace
	itemComment // comment
	itemEOLComment

	// Keywords.

	itemFrom
	itemFromDockerfile
	itemLocally
	itemCopy
	itemSaveArtifact
	itemSaveImage
	itemRun
	itemExpose
	itemVolume
	itemEnv
	itemArg
	itemSet
	itemLet
	itemLabel
	itemBuild
	itemWorkdir
	itemIf
	itemElseIf
	itemElse
	itemEnd
	itemCmd
	itemEntrypoint
	itemGitClone
	itemAdd
	itemStopSignal
	itemOnBuild
	itemHealthCheck
	itemShell
	itemDo
	itemCommand
	itemFunctionKW
	itemImport
	itemVersion
	itemCache
	itemHost
	itemProject
	itemUser

	// Block keywords.

	itemWith
	itemDocker
	itemTry
	itemCatch
	itemFinally
	itemFor
	itemWait

	// Other structures.

	itemTarget
	itemUserCommand
	itemFunction
	itemAtom
	itemEquals
	itemHeredoc
)

// Cmd represents a custom string type for Earthfile command names.
type Cmd string

// Command name string constants.
const (
	CmdAdd            Cmd = "ADD"
	CmdArg            Cmd = "ARG"
	CmdBuild          Cmd = "BUILD"
	CmdCache          Cmd = "CACHE"
	CmdCatch          Cmd = "CATCH"
	CmdCmd            Cmd = "CMD"
	CmdCommand        Cmd = "COMMAND"
	CmdCopy           Cmd = "COPY"
	CmdDo             Cmd = "DO"
	CmdDocker         Cmd = "DOCKER"
	CmdElse           Cmd = "ELSE"
	CmdElseIf         Cmd = "ELSE IF"
	CmdEnd            Cmd = "END"
	CmdEntrypoint     Cmd = "ENTRYPOINT"
	CmdEnv            Cmd = "ENV"
	CmdExpose         Cmd = "EXPOSE"
	CmdFinally        Cmd = "FINALLY"
	CmdFor            Cmd = "FOR"
	CmdFrom           Cmd = "FROM"
	CmdFromDockerfile Cmd = "FROM DOCKERFILE"
	CmdFunction       Cmd = "FUNCTION"
	CmdGitClone       Cmd = "GIT CLONE"
	CmdHealthCheck    Cmd = "HEALTHCHECK"
	CmdHost           Cmd = "HOST"
	CmdIf             Cmd = "IF"
	CmdImport         Cmd = "IMPORT"
	CmdLabel          Cmd = "LABEL"
	CmdLet            Cmd = "LET"
	CmdLoad           Cmd = "LOAD"
	CmdLocally        Cmd = "LOCALLY"
	CmdOnBuild        Cmd = "ONBUILD"
	CmdProject        Cmd = "PROJECT"
	CmdRun            Cmd = "RUN"
	CmdSaveArtifact   Cmd = "SAVE ARTIFACT"
	CmdSaveImage      Cmd = "SAVE IMAGE"
	CmdSet            Cmd = "SET"
	CmdShell          Cmd = "SHELL"
	CmdStopSignal     Cmd = "STOPSIGNAL"
	CmdTry            Cmd = "TRY"
	CmdUser           Cmd = "USER"
	CmdVersion        Cmd = "VERSION"
	CmdVolume         Cmd = "VOLUME"
	CmdWait           Cmd = "WAIT"
	CmdWith           Cmd = "WITH"
	CmdWorkdir        Cmd = "WORKDIR"
)

const eof = -1

// pos represents a byte position in the original input text.
type pos int

// item represents a token or text string returned from the scanner.
type item struct {
	Val  string
	Typ  itemType
	pos  pos
	Line int
	Col  int
}

func (i item) String() string {
	switch i.Typ {
	case itemEOF:
		return "EOF"
	case itemError:
		return i.Val
	case itemNL, itemEOLComment:
		return "newline"
	case itemIndent:
		return "indent"
	case itemDedent:
		return "dedent"
	case itemWS:
		return "whitespace"
	case itemHeredoc:
		return "heredoc"
	case itemComment, itemFrom, itemFromDockerfile, itemLocally, itemCopy, itemSaveArtifact,
		itemSaveImage, itemRun, itemExpose, itemVolume, itemEnv, itemArg,
		itemSet, itemLet, itemLabel, itemBuild, itemWorkdir, itemIf,
		itemElseIf, itemElse, itemEnd, itemCmd, itemEntrypoint, itemGitClone,
		itemAdd, itemStopSignal, itemOnBuild, itemHealthCheck, itemShell,
		itemDo, itemCommand, itemFunctionKW, itemImport, itemVersion, itemCache,
		itemHost, itemProject, itemUser, itemWith, itemDocker, itemTry,
		itemCatch, itemFinally, itemFor, itemWait, itemTarget, itemUserCommand,
		itemFunction, itemAtom, itemEquals:
		if i.Val != "" {
			return i.Val
		}

		return fmt.Sprintf("token(%d)", i.Typ)
	default:
		return fmt.Sprintf("token(%d)", i.Typ)
	}
}

// stateFn represents the state of the scanner as a function that returns the next state.
type stateFn func(*lexer) stateFn

type heredocPrefixState uint8

const (
	heredocPrefixUnknown heredocPrefixState = iota
	heredocPrefixNo
	heredocPrefixYes
)

// lexer holds the state of the scanner.
type lexer struct {
	input             string
	name              string
	currentCmd        Cmd
	state             stateFn
	pendingHeredocs   []pendingHeredoc
	itemsArr          [32]item
	indentArr         [16]int
	itemsStart        int
	itemsEnd          int
	indentLen         int
	line              int
	lastPos           pos
	width             pos
	start             pos
	col               int
	startLine         int
	startCol          int
	pos               pos
	heredocCheckedPos pos
	heredocPrefix     heredocPrefixState
	isStartOfLine     bool
}

// next returns the next rune in the input.
func (l *lexer) next() rune {
	if int(l.pos) >= len(l.input) {
		l.width = 0
		return eof
	}

	c := l.input[l.pos]
	if c < utf8.RuneSelf {
		l.width = 1
		l.pos++

		if c == '\n' {
			l.line++
			l.col = 1
		} else {
			l.col++
		}

		return rune(c)
	}

	return l.nextUnicode()
}

func (l *lexer) nextUnicode() rune {
	r, w := utf8.DecodeRuneInString(l.input[l.pos:])
	l.width = pos(w)
	l.pos += l.width

	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}

	return r
}

// peek returns but does not consume the next rune in the input.
func (l *lexer) peek() rune {
	if int(l.pos) >= len(l.input) {
		return eof
	}

	c := l.input[l.pos]
	if c < utf8.RuneSelf {
		return rune(c)
	}

	r, _ := utf8.DecodeRuneInString(l.input[l.pos:])

	return r
}

// emit passes an item back to the client.
func (l *lexer) emit(t itemType) {
	if l.itemsEnd < len(l.itemsArr) {
		l.itemsArr[l.itemsEnd] = item{
			Typ:  t,
			pos:  l.start,
			Val:  l.input[l.start:l.pos],
			Line: l.startLine,
			Col:  l.startCol,
		}
		l.itemsEnd++
	}

	if t == itemAtom && CanContainHeredoc(l.currentCmd) {
		if cleaned, _, ok := cleanHeredocAtom(l.input[l.start:l.pos]); ok {
			if decl, ok := ParseHeredocDecl(cleaned); ok {
				l.pendingHeredocs = append(l.pendingHeredocs, pendingHeredoc{
					HeredocDecl: decl,
					line:        l.startLine,
				})
			}
		}
	}

	l.start = l.pos
	l.startLine = l.line
	l.startCol = l.col
	l.heredocPrefix = heredocPrefixUnknown
	l.heredocCheckedPos = 0

	if t == itemNL || t == itemEOF {
		l.isStartOfLine = true
		l.currentCmd = ""
	} else if t != itemWS && t != itemComment {
		l.isStartOfLine = false
	}
}

// ignore skips over the pending input before this point.
func (l *lexer) ignore() {
	l.start = l.pos
	l.startLine = l.line
	l.startCol = l.col
	l.heredocPrefix = heredocPrefixUnknown
	l.heredocCheckedPos = 0
}

// errorf returns an error token and terminates the scan by passing
// back a nil pointer that will be the next state, terminating l.nextItem.
func (l *lexer) errorf(format string, args ...any) stateFn {
	if l.itemsEnd < len(l.itemsArr) {
		l.itemsArr[l.itemsEnd] = item{
			Typ:  itemError,
			pos:  l.start,
			Val:  fmt.Sprintf(format, args...),
			Line: l.startLine,
			Col:  l.startCol,
		}
		l.itemsEnd++
	}

	return nil
}

// nextItem returns the next item from the input.
func (l *lexer) nextItem() item {
	for l.itemsStart == l.itemsEnd && l.state != nil {
		l.itemsStart = 0
		l.itemsEnd = 0
		l.state = l.state(l)
	}

	if l.itemsStart < l.itemsEnd {
		itm := l.itemsArr[l.itemsStart]
		l.itemsStart++
		l.lastPos = itm.pos

		return itm
	}

	return item{
		Typ:  itemEOF,
		pos:  l.pos,
		Line: l.line,
		Col:  l.col,
	}
}

// lex creates a new scanner for the input string.
func lex(name, input string) *lexer {
	l := &lexer{
		name:          name,
		input:         input,
		line:          1,
		col:           1,
		startLine:     1,
		startCol:      1,
		isStartOfLine: true,
		state:         lexDefault,
		indentLen:     1,
	}

	return l
}

// isSpace reports whether r is a space character.
func isSpace(r rune) bool {
	return r == ' ' || r == '\t'
}

// skipSpace consumes consecutive space and tab characters.
func (l *lexer) skipSpace() {
	for int(l.pos) < len(l.input) {
		c := l.input[l.pos]
		if c != ' ' && c != '\t' {
			break
		}

		l.pos++
		l.col++
	}
}

// skipSpaceCount consumes consecutive space and tab characters, returning the number of characters consumed.
func (l *lexer) skipSpaceCount() int {
	start := l.pos
	l.skipSpace()

	return int(l.pos - start)
}

// isEndOfLine reports whether r is an end-of-line character.
func isEndOfLine(r rune) bool {
	return r == '\r' || r == '\n'
}

func lineBreakLen(s string, i int) int {
	if i < len(s) && s[i] == '\n' {
		return 1
	}

	if i+1 < len(s) && s[i] == '\r' && s[i+1] == '\n' {
		return 2
	}

	return 0
}

func skipHorizontalSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}

	return i
}

func (l *lexer) advanceBytes(n int) {
	for end := l.pos + pos(n); l.pos < end; {
		l.next()
	}
}

func (l *lexer) consumeLineBreak() bool {
	n := lineBreakLen(l.input, int(l.pos))
	l.advanceBytes(n)

	return n > 0
}

// isAlphaNumeric reports whether r is an alphabetic, digit, or underscore.
func isAlphaNumeric(r rune) bool {
	return ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || r == '_'
}

// lexDefault is the starting state.
func lexDefault(l *lexer) stateFn {
	for {
		r := l.peek()
		switch {
		case r == eof:
			l.emit(itemEOF)
			return nil
		case isSpace(r):
			return lexSpace
		case isEndOfLine(r):
			return lexNL
		case r == '#':
			lexConsumeComment(l)
			return lexDefault
		default:
			// It might be a target, user command, function, or version.
			return lexIdentifier
		}
	}
}

// lexSpace consumes consecutive space and tab characters and emits an itemWS token.
func lexSpace(l *lexer) stateFn {
	l.skipSpace()

	l.emit(itemWS)

	return lexDefault
}

// lexNL consumes a newline sequence (including Windows-style CRLF) and emits an itemNL token.
func lexNL(l *lexer) stateFn {
	r := l.next()
	if r == '\r' && l.peek() == '\n' {
		l.next()
	}

	l.emit(itemNL)
	// Indentation is tracked when we are in RECIPE mode.
	// For now, return to default.
	return lexDefault
}

// lexConsumeComment consumes characters until the end of the line
// and emits either itemComment (if the comment starts the line) or itemEOLComment.
func lexConsumeComment(l *lexer) {
	l.next() // consume '#'

	for {
		r := l.peek()
		if isEndOfLine(r) || r == eof {
			break
		}

		l.next()
	}

	isOnlySpace := true

	for i := l.start - 1; i >= 0; i-- {
		if l.input[i] == '\n' || l.input[i] == '\r' {
			break
		}

		if l.input[i] != ' ' && l.input[i] != '\t' {
			isOnlySpace = false
			break
		}
	}

	typ := itemEOLComment
	if isOnlySpace {
		typ = itemComment
	}

	l.emit(typ)
}

// lexIdentifier parses target names, custom user commands, functions, or version keywords.
func lexIdentifier(l *lexer) stateFn {
	// A target starts with [a-z], user command/function with [A-Z].
	r := l.next()
	if !isAlphaNumeric(r) && r != '-' && r != '.' {
		return l.errorf("unexpected character in identifier: %#U", r)
	}

	for {
		r = l.peek()
		if isAlphaNumeric(r) || r == '-' || r == '.' {
			l.next()
		} else {
			break
		}
	}

	val := Cmd(l.input[l.start:l.pos])
	//nolint:exhaustive // Only CmdVersion is lexed in global context; other command checks are deferred.
	switch val {
	case CmdVersion:
		l.emit(itemVersion)

		return lexGlobalCommandArgs
	case CmdProject:
		l.emit(itemProject)

		return lexGlobalCommandArgs
	case CmdCommand, CmdFunction:
		if isSpace(l.peek()) {
			return lexUserCommandOrFunction(l, val)
		}
	}

	if l.peek() == ':' {
		// It's a target, user command, or function.
		l.next() // consume ':'

		l.emit(itemTarget)
		// Reset indent tracking for the new target
		l.indentArr[0] = 0
		l.indentLen = 1

		return lexRecipe
	}

	// Fallback to command keyword since it's not a target
	l.pos = l.start
	l.col = l.startCol
	l.line = l.startLine

	return lexCommandKeyword
}

// lexUserCommandOrFunction parses the name of a custom user command or function definition.
func lexUserCommandOrFunction(l *lexer, val Cmd) stateFn {
	l.next()

	for isAlphaNumeric(l.peek()) || l.peek() == '-' || l.peek() == '_' {
		l.next()
	}

	if l.peek() == ':' {
		l.next()
	}

	typ := itemFunction
	if val == CmdCommand {
		typ = itemUserCommand
	}

	l.emit(typ)

	l.indentArr[0] = 0
	l.indentLen = 1

	return lexRecipe
}

// lexRecipe processes tokens inside target recipes, handling indentation levels and keywords.
func lexRecipe(l *lexer) stateFn {
	// First, check for indentation changes at the start of a line
	if l.col == 1 {
		indent := l.skipSpaceCount()

		if l.pos > l.start {
			l.ignore() // we don't emit WS for indentation, we emit itemIndent/Dedent
		}

		nextState := l.checkIndent(indent)
		if nextState != nil {
			return nextState
		}
	}

	r := l.peek()
	switch {
	case r == eof:
		// Dedent everything
		for l.indentLen > 1 {
			l.indentLen--
			l.emit(itemDedent)
		}

		l.emit(itemEOF)

		return nil
	case isSpace(r):
		l.skipSpace()
		l.emit(itemWS)

		return lexRecipe
	case isEndOfLine(r):
		r = l.next()
		if r == '\r' && l.peek() == '\n' {
			l.next()
		}

		l.emit(itemNL)

		return lexRecipe
	case r == '#':
		lexConsumeComment(l)
		return lexRecipe
	default:
		// Command keyword like RUN, FROM
		return lexCommandKeyword
	}
}

// lexCommandKeyword consumes characters of a command keyword (like RUN or FROM) and emits the matching itemType.
func lexCommandKeyword(l *lexer) stateFn {
	for {
		r := l.peek()
		if isAlphaNumeric(r) {
			l.next()
		} else {
			break
		}
	}

	val := Cmd(l.input[l.start:l.pos])

	var (
		typ       itemType
		nextState = lexRecipeCommandArgs
	)

	//nolint:exhaustive // Only specific command prefixes (SAVE, etc.) are checked here to identify keywords.
	switch val {
	case "SAVE":
		switch {
		case l.isWordBoundary(l.pos+9) && strings.HasPrefix(l.input[l.pos:], " ARTIFACT"):
			l.pos += 9
			l.col += 9
			typ = itemSaveArtifact
		case l.isWordBoundary(l.pos+6) && strings.HasPrefix(l.input[l.pos:], " IMAGE"):
			l.pos += 6
			l.col += 6
			typ = itemSaveImage
		default:
			return l.errorf("unknown command keyword: %q", val)
		}
	case "GIT":
		if l.isWordBoundary(l.pos+6) && strings.HasPrefix(l.input[l.pos:], " CLONE") {
			l.pos += 6
			l.col += 6
			typ = itemGitClone
		} else {
			return l.errorf("unknown command keyword: %q", val)
		}
	case CmdFrom:
		if l.isWordBoundary(l.pos+11) && strings.HasPrefix(l.input[l.pos:], " DOCKERFILE") {
			l.pos += 11
			l.col += 11
			typ = itemFromDockerfile
		} else {
			typ = itemFrom
		}
	case CmdElse:
		if l.isWordBoundary(l.pos+3) && strings.HasPrefix(l.input[l.pos:], " IF") {
			l.pos += 3
			l.col += 3
			typ = itemElseIf
		} else {
			typ = itemElse
		}
	case CmdLocally:
		typ = itemLocally
	case CmdExpose:
		typ = itemExpose
	case CmdVolume:
		typ = itemVolume
	case CmdEnv:
		typ = itemEnv
		nextState = lexKeyValueCommandArgs
	case CmdArg:
		typ = itemArg
		nextState = lexKeyValueCommandArgs
	case CmdSet:
		typ = itemSet
		nextState = lexKeyValueCommandArgs
	case CmdLet:
		typ = itemLet
		nextState = lexKeyValueCommandArgs
	case CmdLabel:
		typ = itemLabel
	case CmdBuild:
		typ = itemBuild
	case CmdUser:
		typ = itemUser
	case CmdCmd:
		typ = itemCmd
	case CmdEntrypoint:
		typ = itemEntrypoint
	case CmdAdd:
		typ = itemAdd
	case CmdStopSignal:
		typ = itemStopSignal
	case CmdOnBuild:
		typ = itemOnBuild
	case CmdHealthCheck:
		typ = itemHealthCheck
	case CmdShell:
		typ = itemShell
	case CmdDo:
		typ = itemDo
	case CmdCommand:
		typ = itemCommand
	case CmdFunction:
		typ = itemFunctionKW
	case CmdImport:
		typ = itemImport
	case CmdCache:
		typ = itemCache
	case CmdHost:
		typ = itemHost
	case CmdProject:
		typ = itemProject
	case CmdRun:
		typ = itemRun
	case CmdWorkdir:
		typ = itemWorkdir
	case CmdCopy:
		typ = itemCopy
	case CmdIf:
		typ = itemIf
	case CmdEnd:
		typ = itemEnd
	case CmdFor:
		typ = itemFor
	case CmdTry:
		typ = itemTry
	case CmdCatch:
		typ = itemCatch
	case CmdFinally:
		typ = itemFinally
	case CmdWith:
		typ = itemWith
	case CmdWait:
		typ = itemWait
	default:
		return l.errorf("unknown command keyword: %q", val)
	}

	l.currentCmd = val
	l.emit(typ)

	return nextState
}

// lexRecipeCommandArgs parses command arguments within a recipe, processing strings, shell outs, and continuations.
func lexRecipeCommandArgs(l *lexer) stateFn {
	for {
		r := l.peek()
		switch {
		case r == eof:
			if l.pos > l.start {
				l.emit(itemAtom)
			}

			if len(l.pendingHeredocs) > 0 {
				decl := l.pendingHeredocs[0]

				return l.errorf("unterminated heredoc %q (opened at line %d)", decl.Name, decl.line)
			}

			l.emit(itemEOF)

			return nil
		case isSpace(r):
			if l.shouldMergeHeredocOpSpace() {
				l.skipSpace()
				continue
			}

			if l.pos > l.start {
				l.emit(itemAtom)
			}

			return lexRecipeSpaceArgs
		case isEndOfLine(r):
			if l.pos > l.start {
				l.emit(itemAtom)
			}

			isCRLFOrLF := l.consumeLineBreak()
			if !isCRLFOrLF {
				l.next() // consume bare '\r'

				if len(l.pendingHeredocs) > 0 {
					decl := l.pendingHeredocs[0]
					return l.errorf("heredoc %q header must end with LF or CRLF (opened at line %d)", decl.Name, decl.line)
				}
			}

			l.emit(itemNL)

			if len(l.pendingHeredocs) > 0 {
				return lexHeredocBodies
			}

			return lexRecipe
		case r == '#':
			if !isCommentStart(l) {
				l.next()

				continue
			}

			if isFullLineComment(l) {
				lexSkipFullLineComment(l)
				continue
			}

			if l.pos > l.start {
				l.emit(itemAtom)
			}

			isOnlySpace := true

			for i := l.pos - 1; i >= 0; i-- {
				if l.input[i] == '\n' || l.input[i] == '\r' {
					break
				}

				if l.input[i] != ' ' && l.input[i] != '\t' {
					isOnlySpace = false
					break
				}
			}

			lexConsumeComment(l)

			if isOnlySpace {
				r2 := l.peek()
				if isEndOfLine(r2) {
					r2 = l.next()
					if r2 == '\r' && l.peek() == '\n' {
						l.next()
					}
				}
			}

			return lexRecipeCommandArgs
		case r == '\\':
			lexConsumeEscapeOrContinuation(l)
		case r == '"':
			isHeredocQuote := l.inHeredocAtomPrefix()

			l.next()

			var err error
			if isHeredocQuote {
				err = lexHeredocDoubleQuoteBody(l)
			} else {
				err = lexDoubleQuoteBody(l)
			}

			if err != nil {
				return l.errorf("%v", err)
			}
		case r == '\'':
			isHeredocQuote := l.inHeredocAtomPrefix()

			l.next()

			var err error
			if isHeredocQuote {
				err = lexPOSIXSingleQuoteBody(l)
			} else {
				err = lexSingleQuoteBody(l)
			}

			if err != nil {
				return l.errorf("%v", err)
			}
		case r == '$':
			l.next()

			if l.peek() == '(' && !l.inHeredocAtomPrefix() {
				l.next()

				err := lexShellOutBody(l)
				if err != nil {
					return l.errorf("%v", err)
				}
			}
		default:
			l.next()
		}
	}
}

// lexRecipeSpaceArgs consumes whitespace within a recipe command's arguments list.
func lexRecipeSpaceArgs(l *lexer) stateFn {
	l.skipSpace()

	l.emit(itemWS)

	return lexRecipeCommandArgs
}

// lexKeyValueCommandArgs parses flag, key, and equals tokens for commands like ENV, ARG, SET, or LET.
func lexKeyValueCommandArgs(l *lexer) stateFn {
	// 1. Skip leading space
	l.skipSpace()

	if l.pos > l.start {
		l.emit(itemWS)
	}

	// 2. Check for flags (atoms starting with '-')
	if l.peek() == '-' {
		for {
			r := l.peek()
			switch {
			case isSpace(r) || isEndOfLine(r) || r == eof || (r == '#' && isCommentStart(l)):
				l.emit(itemAtom)

				return lexKeyValueCommandArgs
			case r == '\\':
				lexConsumeEscapeOrContinuation(l)
			case r == '"':
				l.next()

				err := lexDoubleQuoteBody(l)
				if err != nil {
					return l.errorf("%v", err)
				}
			case r == '\'':
				l.next()

				err := lexSingleQuoteBody(l)
				if err != nil {
					return l.errorf("%v", err)
				}
			default:
				l.next()
			}
		}
	}

	// 3. We are now expecting the key (the env variable name)
	r := l.peek()
	if r == eof || isEndOfLine(r) || r == '#' {
		// Empty key or comment/newline, let standard lexer handle EOF/newline/comment
		return lexRecipeCommandArgs
	}

	// Ensure the first character is valid for variable name
	if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && r != '_' {
		// Consuming the rest of the invalid identifier for a better error message
		for {
			nextR := l.peek()
			if isSpace(nextR) || nextR == '=' || isEndOfLine(nextR) || nextR == eof || nextR == '#' {
				break
			}

			l.next()
		}

		return l.errorf("invalid %s key definition %s", l.currentCmd, l.input[l.start:l.pos])
	}

	l.next() // consume first char

	// Read subsequent valid characters
	for {
		r = l.peek()
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			l.next()
		} else {
			break
		}
	}

	// The key is complete. Let's inspect the next character to make sure it is a valid boundary.
	// Valid boundaries after a key: space, '=', newline, comment, EOF.
	nextR := l.peek()
	if !isSpace(nextR) && nextR != '=' && !isEndOfLine(nextR) && nextR != eof && nextR != '#' {
		// Consume the rest of the invalid identifier for error message
		for {
			nextR = l.peek()
			if isSpace(nextR) || nextR == '=' || isEndOfLine(nextR) || nextR == eof || nextR == '#' {
				break
			}

			l.next()
		}

		return l.errorf("invalid %s key definition %s", l.currentCmd, l.input[l.start:l.pos])
	}

	// Key is valid! Emit it.
	l.emit(itemAtom)

	// If the next character is '=', consume it and emit as itemAtom
	if l.peek() == '=' {
		l.next()
		l.emit(itemAtom)
	}

	// Now that we have lexed the key and optional '=', transition to the standard lexRecipeCommandArgs for values
	return lexRecipeCommandArgs
}

// lexGlobalCommandArgs parses arguments for global scope commands such as VERSION or PROJECT.
func lexGlobalCommandArgs(l *lexer) stateFn {
	for {
		r := l.peek()
		switch {
		case r == eof:
			if l.pos > l.start {
				l.emit(itemAtom)
			}

			l.emit(itemEOF)

			return nil
		case isSpace(r):
			if l.pos > l.start {
				l.emit(itemAtom)
			}

			return lexGlobalSpaceArgs
		case isEndOfLine(r):
			if l.pos > l.start {
				l.emit(itemAtom)
			}

			return lexNL
		case r == '#':
			if !isCommentStart(l) {
				l.next()

				continue
			}

			if isFullLineComment(l) {
				lexSkipFullLineComment(l)
				continue
			}

			if l.pos > l.start {
				l.emit(itemAtom)
			}

			isOnlySpace := true

			for i := l.pos - 1; i >= 0; i-- {
				if l.input[i] == '\n' || l.input[i] == '\r' {
					break
				}

				if l.input[i] != ' ' && l.input[i] != '\t' {
					isOnlySpace = false
					break
				}
			}

			lexConsumeComment(l)

			if isOnlySpace {
				r2 := l.peek()
				if isEndOfLine(r2) {
					r2 = l.next()
					if r2 == '\r' && l.peek() == '\n' {
						l.next()
					}
				}
			}

			return lexGlobalCommandArgs
		case r == '\\':
			lexConsumeEscapeOrContinuation(l)
		case r == '"':
			l.next()

			err := lexDoubleQuoteBody(l)
			if err != nil {
				return l.errorf("%v", err)
			}
		case r == '\'':
			l.next()

			err := lexSingleQuoteBody(l)
			if err != nil {
				return l.errorf("%v", err)
			}
		case r == '$':
			l.next()

			if l.peek() == '(' {
				l.next()

				err := lexShellOutBody(l)
				if err != nil {
					return l.errorf("%v", err)
				}
			}
		default:
			l.next()
		}
	}
}

// lexGlobalSpaceArgs consumes whitespace within global command arguments lists.
func lexGlobalSpaceArgs(l *lexer) stateFn {
	l.skipSpace()
	l.emit(itemWS)

	return lexGlobalCommandArgs
}

// lexConsumeEscape consumes an escaped character, including windows-style line endings.
func lexConsumeEscape(l *lexer) {
	r := l.next()
	if r == '\r' && l.peek() == '\n' {
		l.next() // consume \n
	}
}

func lexSkipFullLineComment(l *lexer) {
	if l.pos > l.start {
		l.emit(itemAtom)
	}

	l.next() // consume '#'

	for {
		r2 := l.peek()
		if isEndOfLine(r2) || r2 == eof {
			break
		}

		l.next()
	}

	l.consumeLineBreak()

	l.ignore()
}

func isFullLineComment(l *lexer) bool {
	if l.peek() != '#' {
		return false
	}

	for i := int(l.pos) - 1; i >= 0; i-- {
		c := l.input[i]
		if c == '\n' || c == '\r' {
			return true
		}

		if c != ' ' && c != '\t' {
			return false
		}
	}

	return true
}

func isCommentStart(l *lexer) bool {
	if l.peek() != '#' {
		return false
	}

	if l.pos == 0 {
		return true
	}

	prev := l.input[l.pos-1]

	return prev == ' ' || prev == '\t' || prev == '\n' || prev == '\r'
}

// lexConsumeEscapeOrContinuation determines whether a backslash indicates
// a line continuation or an escaped character, and consumes it accordingly.
func lexConsumeEscapeOrContinuation(l *lexer) {
	atStart := l.pos == l.start

	if n := matchLineContinuationFrom(l.input, int(l.pos)); n > 0 {
		l.advanceBytes(n)

		if atStart {
			l.ignore()
		}

		return
	}

	idx := skipHorizontalSpace(l.input, int(l.pos)+1)
	if idx < len(l.input) && l.input[idx] == '#' {
		for idx < len(l.input) && l.input[idx] != '\n' && l.input[idx] != '\r' {
			idx++
		}

		l.advanceBytes(idx - int(l.pos))

		if atStart {
			l.ignore()
		}

		return
	}

	if idx >= len(l.input) && atStart {
		l.advanceBytes(len(l.input) - int(l.pos))
		l.ignore()

		return
	}

	l.next() // consume \

	if p := l.peek(); !isEndOfLine(p) && p != eof {
		l.next()
	}
}

// lexDoubleQuoteBody parses the contents inside double quotes, including nested shell substitutions.
func lexDoubleQuoteBody(l *lexer) error {
	for {
		r := l.next()
		switch r {
		case eof:
			return errors.New("unclosed double quote")
		case '"':
			return nil // done
		case '\\':
			lexConsumeEscape(l) // consume escaped char
		case '$':
			if l.peek() == '(' {
				l.next() // consume '('

				err := lexShellOutBody(l)
				if err != nil {
					return err
				}
			}
		}
	}
}

// consumeQuotedLineContinuation consumes the remainder of a quoted backslash line
// continuation. Callers must invoke it immediately after consuming '\\' (so l.pos-1
// points to the backslash).
func (l *lexer) consumeQuotedLineContinuation() bool {
	n := matchQuotedLineContinuationFrom(l.input, int(l.pos-1))
	if n <= 0 {
		return false
	}

	l.advanceBytes(n - 1)

	return true
}

// lexHeredocDoubleQuoteBody parses double-quoted heredoc delimiters where "$(" is literal.
func lexHeredocDoubleQuoteBody(l *lexer) error {
	for {
		r := l.next()
		switch r {
		case eof, '\n', '\r':
			return errors.New("unclosed double quote")
		case '"':
			return nil // done
		case '\\':
			if l.consumeQuotedLineContinuation() {
				continue
			}

			nextR := l.next()
			if nextR == eof || nextR == '\n' || nextR == '\r' {
				return errors.New("unclosed double quote")
			}
		}
	}
}

// lexSingleQuoteBody parses the contents inside single quotes.
func lexSingleQuoteBody(l *lexer) error {
	for {
		r := l.next()
		switch r {
		case eof:
			return errors.New("unclosed single quote")
		case '\'':
			return nil
		case '\\':
			lexConsumeEscape(l)
		}
	}
}

// lexPOSIXSingleQuoteBody parses single-quoted heredoc delimiters using POSIX rules,
// where backslashes are literal (never escaping the closing single quote) except
// when introducing a `*WSP [CR] LF` line continuation, matching earthfile.abnf.
func lexPOSIXSingleQuoteBody(l *lexer) error {
	for {
		switch l.next() {
		case eof, '\n', '\r':
			return errors.New("unclosed single quote")
		case '\'':
			return nil
		case '\\':
			l.consumeQuotedLineContinuation()
		}
	}
}

// lexShellOutBody parses the contents of a $(...) shell execution body, balancing parentheses and nested strings.
func lexShellOutBody(l *lexer) error {
	parenCount := 1
	for parenCount > 0 {
		r := l.next()
		switch r {
		case eof:
			return errors.New("unclosed shell substitution")
		case '"':
			err := lexDoubleQuoteBody(l)
			if err != nil {
				return err
			}
		case '\'':
			err := lexSingleQuoteBody(l)
			if err != nil {
				return err
			}
		case '$':
			if l.peek() == '(' {
				l.next()

				parenCount++
			}
		case ')':
			parenCount--
		case '\\':
			lexConsumeEscape(l)
		}
	}

	return nil
}

func (l *lexer) isWordBoundary(pos pos) bool {
	if int(pos) >= len(l.input) {
		return true
	}

	r := rune(l.input[pos])

	return isSpace(r) || isEndOfLine(r)
}

func (l *lexer) peekNextNonCommentIndent() int {
	idx := l.pos
	// Skip the current comment line
	for idx < pos(len(l.input)) {
		c := l.input[idx]
		if c == '\n' || c == '\r' {
			idx++
			if c == '\r' && idx < pos(len(l.input)) && l.input[idx] == '\n' {
				idx++
			}

			break
		}

		idx++
	}

	// Now scan lines until we find a non-comment, non-empty line
	for idx < pos(len(l.input)) {
		isComment := false
		isEmpty := true
		indent := 0

		// Scan the line
		for idx < pos(len(l.input)) {
			c := l.input[idx]
			if c == '\n' || c == '\r' {
				idx++
				if c == '\r' && idx < pos(len(l.input)) && l.input[idx] == '\n' {
					idx++
				}

				break
			}

			switch c {
			case ' ', '\t':
				if isEmpty {
					indent++
				}

			case '#':
				isComment = true
				isEmpty = false

			default:
				isEmpty = false
			}

			idx++
		}

		if !isComment && !isEmpty {
			return indent
		}
	}

	return 0
}

// checkIndent evaluates changes in indentation for target recipes and emits indent/dedent tokens.
// It returns a stateFn if a state transition is required (e.g., returning lexDefault when returning
// to 0 indentation), or nil if lexing should continue in the current recipe context.
//
// For non-comment lines:
// - Transition from unindented to indented emits itemIndent.
// - Transition from indented to unindented emits itemDedent and returns lexDefault.
// - Unindented lines without previous indentation transition back to lexDefault.
//
// For comment lines starting with '#':
//   - If the comment is indented, it is ignored without emitting indent tokens.
//   - If the comment is at 0 indentation but the next non-comment line is indented, the 0-indent
//     comment is ignored to avoid premature dedenting.
//   - If both the comment and the next non-comment line are at 0 indentation, it dedents (if
//     previously indented) and returns lexDefault.
func (l *lexer) checkIndent(indent int) stateFn {
	if l.peek() != '#' {
		if !isEndOfLine(l.peek()) && l.peek() != eof {
			isIndented := indent > 0
			wasIndented := l.indentLen > 1

			switch {
			case isIndented && !wasIndented:
				if l.indentLen < len(l.indentArr) {
					l.indentArr[l.indentLen] = 1
					l.indentLen++
				}

				l.emit(itemIndent)

			case !isIndented && wasIndented:
				l.indentLen = 1
				l.emit(itemDedent)

				return lexDefault

			case !isIndented && !wasIndented:
				return lexDefault
			}
		}

		return nil
	}

	if indent != 0 {
		l.ignore()

		return nil
	}

	nextIndent := l.peekNextNonCommentIndent()
	if nextIndent != 0 {
		l.ignore()

		return nil
	}

	wasIndented := l.indentLen > 1
	if wasIndented {
		l.indentLen = 1
		l.emit(itemDedent)

		return lexDefault
	}

	return nil
}

// HeredocDecl represents a parsed heredoc declaration from command arguments.
type HeredocDecl struct {
	Name           string
	FileDescriptor uint
	Chomp          bool
	Expand         bool
}

type pendingHeredoc struct {
	HeredocDecl

	line int
}

func isHeredocMergeByte(b byte) bool {
	return b != '#' && b != '<' && b != 0x7f && (b >= 0x20 || b == '\t')
}

func (l *lexer) shouldMergeHeredocOpSpace() bool {
	if !CanContainHeredoc(l.currentCmd) {
		return false
	}

	_, rem, ok := cleanHeredocAtom(l.input[l.start:l.pos])
	if !ok || (rem != "" && rem != "-") {
		return false
	}

	idx := int(l.pos)
	for {
		idx = skipHorizontalSpace(l.input, idx)

		if idx >= len(l.input) || l.input[idx] != '\\' {
			break
		}

		if n := matchLineContinuationFrom(l.input, idx); n > 0 {
			idx += n
			continue
		}

		if j := skipHorizontalSpace(l.input, idx+1); j >= len(l.input) || l.input[j] == '#' {
			return false
		}

		// Test the escaped byte itself (e.g. reject control bytes, '#', or '\<'; accept '\ ').
		escaped := l.input[idx+1]

		return isHeredocMergeByte(escaped)
	}

	if idx >= len(l.input) {
		return false
	}

	nextByte := l.input[idx]

	return isHeredocMergeByte(nextByte)
}

func (l *lexer) inHeredocAtomPrefix() bool {
	if l.heredocPrefix == heredocPrefixNo {
		return false
	}

	if l.heredocPrefix == heredocPrefixYes {
		seg := l.input[l.heredocCheckedPos:l.pos]
		l.heredocCheckedPos = l.pos

		// replaceHeredocEscape strips '<' inside unquoted '#' continuation comments.
		if strings.IndexByte(seg, '<') >= 0 && strings.IndexByte(replaceHeredocEscape(seg), '<') >= 0 {
			l.heredocPrefix = heredocPrefixNo

			return false
		}

		return true
	}

	if CanContainHeredoc(l.currentCmd) {
		if _, rem, ok := cleanHeredocAtom(l.input[l.start:l.pos]); ok && !strings.ContainsRune(rem, '<') {
			l.heredocPrefix = heredocPrefixYes
			l.heredocCheckedPos = l.pos

			return true
		}
	}

	l.heredocPrefix = heredocPrefixNo

	return false
}

func parseHeredocPrefix(s string) (fd uint, rem string, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}

	if i > 0 {
		parsedFD, err := strconv.ParseUint(s[:i], 10, 32)
		if err != nil {
			return 0, "", false
		}

		fd = uint(parsedFD)
	}

	rem, ok = strings.CutPrefix(s[i:], "<<")
	if !ok {
		return 0, "", false
	}

	return fd, rem, true
}

func stripRawHeredocPrefix(raw string) (cleanedPrefix, rawTail string, ok bool) {
	if len(raw) < 2 || (raw[0] != '<' && (raw[0] < '0' || raw[0] > '9')) {
		return "", "", false
	}

	if strings.IndexByte(raw, '\\') < 0 {
		_, rem, ok := parseHeredocPrefix(raw)
		if !ok {
			return "", "", false
		}

		return raw[:len(raw)-len(rem)], rem, true
	}

	var digits strings.Builder

	i := 0
	for i < len(raw) {
		if raw[i] >= '0' && raw[i] <= '9' {
			digits.WriteByte(raw[i])

			i++

			continue
		}

		if n := matchLineContinuationFrom(raw, i); n > 0 {
			i += n

			continue
		}

		break
	}

	if digits.Len() > 0 {
		_, err := strconv.ParseUint(digits.String(), 10, 32)
		if err != nil {
			return "", "", false
		}
	}

	ltCount := 0
	for i < len(raw) && ltCount < 2 {
		if raw[i] == '<' {
			ltCount++
			i++

			continue
		}

		if n := matchLineContinuationFrom(raw, i); n > 0 {
			i += n

			continue
		}

		break
	}

	if ltCount != 2 {
		return "", "", false
	}

	return digits.String() + "<<", raw[i:], true
}

func cleanHeredocAtom(raw string) (cleaned, rem string, ok bool) {
	prefix, rawTail, ok := stripRawHeredocPrefix(raw)
	if !ok {
		return "", "", false
	}

	rem = replaceHeredocEscape(rawTail)

	return prefix + rem, rem, true
}

// ParseHeredocDecl parses a heredoc declaration token (e.g., "<<EOF", "<<-EOF", "<<'EOF'", "3<<IN1").
func ParseHeredocDecl(src string) (HeredocDecl, bool) {
	fd, rem, ok := parseHeredocPrefix(src)
	if !ok {
		return HeredocDecl{}, false
	}

	rem, chomp := strings.CutPrefix(rem, "-")
	rem = strings.TrimLeft(rem, " \t")

	if rem == "" || strings.ContainsRune(rem, '<') {
		return HeredocDecl{}, false
	}

	for j := range len(rem) {
		b := rem[j]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return HeredocDecl{}, false
		}
	}

	name, hasQuotes, ok := scanHeredocDelimiter(rem)
	if !ok || name == "" {
		return HeredocDecl{}, false
	}

	return HeredocDecl{
		Name:           name,
		FileDescriptor: fd,
		Chomp:          chomp,
		Expand:         !hasQuotes,
	}, true
}

func scanHeredocDelimiter(rem string) (string, bool, bool) {
	var (
		b         strings.Builder
		hasQuotes bool
		quote     byte
	)

	b.Grow(len(rem))

	for i := 0; i < len(rem); i++ {
		c := rem[i]

		switch quote {
		case '\'':
			if c == '\'' {
				quote = 0
			} else {
				b.WriteByte(c)
			}

		case '"':
			switch c {
			case '"':
				quote = 0
			case '\\':
				if i+1 >= len(rem) {
					return "", false, false
				}

				next := rem[i+1]
				if next == '"' || next == '$' || next == '\\' || next == '`' {
					i++

					b.WriteByte(next)
				} else {
					b.WriteByte(c)
				}
			default:
				b.WriteByte(c)
			}

		default:
			switch c {
			case '\'', '"':
				quote = c
				hasQuotes = true
			case '\\':
				if i+1 >= len(rem) {
					return "", false, false
				}

				j := skipHorizontalSpace(rem, i+1)

				if j < len(rem) && rem[j] == '#' {
					return "", false, false
				}

				i++
				b.WriteByte(rem[i])
			case ' ', '\t':
				return "", false, false
			default:
				b.WriteByte(c)
			}
		}
	}

	if quote != 0 {
		return "", false, false
	}

	return b.String(), hasQuotes, true
}

// ChompHeredocContent removes leading tabs from each line of the heredoc string.
func ChompHeredocContent(src string) string {
	if !strings.Contains(src, "\t") {
		return src
	}

	var b strings.Builder

	b.Grow(len(src))

	for line := range strings.Lines(src) {
		b.WriteString(strings.TrimLeft(line, "\t"))
	}

	return b.String()
}

func lexHeredocBodies(l *lexer) stateFn {
	if len(l.pendingHeredocs) == 0 {
		return lexRecipe
	}

	decl := l.pendingHeredocs[0]
	l.pendingHeredocs[0] = pendingHeredoc{}
	l.pendingHeredocs = l.pendingHeredocs[1:]

	if len(l.pendingHeredocs) == 0 {
		l.pendingHeredocs = nil
	}

	startLine := l.line
	startCol := l.col
	startPos := l.pos

	for {
		lineStartPos := l.pos

		for {
			r := l.next()
			if r == eof || r == '\n' {
				break
			}
		}

		lineText := l.input[lineStartPos:l.pos]
		if len(lineText) == 0 {
			return l.errorf("unterminated heredoc %q (opened at line %d)", decl.Name, decl.line)
		}

		possibleTerminator := lineText
		if before, ok := strings.CutSuffix(possibleTerminator, "\n"); ok {
			possibleTerminator = strings.TrimSuffix(before, "\r")
		}

		if decl.Chomp {
			possibleTerminator = strings.TrimLeft(possibleTerminator, "\t")
		}

		if possibleTerminator == decl.Name {
			content := l.input[startPos:lineStartPos]

			if l.itemsEnd < len(l.itemsArr) {
				l.itemsArr[l.itemsEnd] = item{
					Typ:  itemHeredoc,
					pos:  startPos,
					Val:  content,
					Line: startLine,
					Col:  startCol,
				}
				l.itemsEnd++
			}

			l.ignore()

			if len(l.pendingHeredocs) > 0 {
				return lexHeredocBodies
			}

			return lexRecipe
		}

		if l.peek() == eof {
			return l.errorf("unterminated heredoc %q (opened at line %d)", decl.Name, decl.line)
		}
	}
}
