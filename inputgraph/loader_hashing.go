package inputgraph

import (
	"math"
	"strconv"

	"github.com/EarthBuild/earthbuild/internal/earthfile"
)

func (l *loader) hashIfStatement(s earthfile.IfStatement) {
	l.hasher.HashString("IF")
	l.hasher.HashJSONMarshalled(s.Expression)
	l.hasher.HashBool(s.ExecMode)
	l.hasher.HashInt(len(s.IfBody))
	l.hasher.HashInt(len(s.ElseIf))

	if s.ElseBody != nil {
		l.hasher.HashInt(len(*s.ElseBody))
	}
}

func (l *loader) hashElseIf(e earthfile.ElseIfStatement) {
	l.hasher.HashString("ELSE IF")
	l.hasher.HashJSONMarshalled(e.Expression)
	l.hasher.HashBool(e.ExecMode)
	l.hasher.HashInt(len(e.Body))
}

func (l *loader) hashWaitStatement(w earthfile.WaitStatement) {
	l.hasher.HashString("WAIT")
	l.hasher.HashInt(len(w.Body))
	l.hasher.HashJSONMarshalled(w.Args)
}

func (l *loader) hashVersion(v earthfile.Version) {
	l.hasher.HashString("VERSION")
	l.hasher.HashJSONMarshalled(v.Args)
}

func (l *loader) hashCommand(c earthfile.Command) {
	l.hasher.HashString(string(c.Name))
	l.hasher.HashJSONMarshalled(c.Args)
	l.hasher.HashBool(c.ExecMode)

	if len(c.Heredocs) > 0 {
		l.hasher.HashInt(len(c.Heredocs))

		for _, h := range c.Heredocs {
			l.hasher.HashString(h.Name)
			l.hasher.HashString(h.Content)

			if h.FileDescriptor <= math.MaxInt {
				l.hasher.HashInt(int(h.FileDescriptor))
			} else {
				l.hasher.HashString(strconv.FormatUint(uint64(h.FileDescriptor), 10))
			}

			l.hasher.HashBool(h.Chomp)
			l.hasher.HashBool(h.Expand)
		}
	}
}

func (l *loader) hashForStatement(f earthfile.ForStatement) {
	l.hasher.HashString("FOR")
	l.hasher.HashJSONMarshalled(f.Args)
}

func (l *loader) hashTryStatement() {
	l.hasher.HashString("TRY")
}
