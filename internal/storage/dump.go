package storage

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	maxDumpLine      = 64 << 20
	maxDumpStatement = 4 << 20
)

var (
	ErrUnsafeDump = errors.New("the database dump contains something Bootimus never writes to a backup")

	dumpCopy       = regexp.MustCompile(`^COPY [^ ;()]+ \([^;()]*\) FROM stdin;$`)
	dumpRestrict   = regexp.MustCompile(`^\\(un)?restrict [A-Za-z0-9]+$`)
	dumpStatement  = regexp.MustCompile(`^(SET [a-z_.]+ ?(=|TO) ?|SELECT pg_catalog\.(set_config|setval)\(|(CREATE|ALTER|DROP) (UNLOGGED )?(TABLE|SEQUENCE|INDEX|UNIQUE INDEX|SCHEMA)\b|COMMENT ON (TABLE|COLUMN|INDEX|SEQUENCE|SCHEMA|CONSTRAINT)\b)`)
	dumpForbidden  = regexp.MustCompile(`(?i)\b(program|execute|dblink\w*|lo_\w+|pg_(read|ls|stat_file|sleep|terminate|cancel|reload|write|file)\w*|query_to_xml\w*|copy)\b`)
	dumpSelectWord = regexp.MustCompile(`(?i)\bselect\b`)
)

type dumpChecker struct {
	statement strings.Builder
	quote     byte
	copying   bool
}

func (c *dumpChecker) accept(line string) (bool, error) {
	if c.copying {
		c.copying = line != `\.`
		return true, nil
	}
	if c.quote == 0 && strings.TrimSpace(c.statement.String()) == "" {
		if dumpRestrict.MatchString(line) {
			return false, nil
		}
		if dumpCopy.MatchString(line) && strings.Count(line, `"`)%2 == 0 && !strings.ContainsAny(line, `'\`) {
			c.copying = true
			return true, nil
		}
	}
	if strings.ContainsAny(line, "\\\x00") {
		return false, fmt.Errorf("%w: a client command", ErrUnsafeDump)
	}
	return true, c.scan(line)
}

func (c *dumpChecker) scan(line string) error {
	for i := 0; i < len(line); i++ {
		char := line[i]
		switch {
		case c.quote != 0:
			if char == c.quote {
				c.quote = 0
			}
			if char != '\'' && c.quote != '\'' {
				c.statement.WriteByte(char)
			}
			continue
		case char == '-' && strings.HasPrefix(line[i:], "--"):
			c.statement.WriteByte(' ')
			return nil
		case char == '/' && strings.HasPrefix(line[i:], "/*"), char == '$':
			return fmt.Errorf("%w: %.20q", ErrUnsafeDump, line[i:])
		case char == '\'' || char == '"':
			c.quote = char
			c.statement.WriteByte(char)
		case char == ';':
			if err := checkDumpStatement(c.statement.String()); err != nil {
				return err
			}
			c.statement.Reset()
		default:
			c.statement.WriteByte(char)
		}
		if c.statement.Len() > maxDumpStatement {
			return fmt.Errorf("%w: a statement that is too long", ErrUnsafeDump)
		}
	}
	c.statement.WriteByte(' ')
	return nil
}

func (c *dumpChecker) end() error {
	if c.copying || c.quote != 0 || strings.TrimSpace(c.statement.String()) != "" {
		return fmt.Errorf("%w: it ends in the middle of a statement", ErrUnsafeDump)
	}
	return nil
}

func checkDumpStatement(statement string) error {
	text := strings.Join(strings.Fields(statement), " ")
	if text == "" {
		return nil
	}
	allowed := dumpStatement.MatchString(text) && !dumpForbidden.MatchString(text)
	if allowed && !strings.HasPrefix(text, "SELECT ") {
		allowed = !dumpSelectWord.MatchString(text)
	}
	if allowed && strings.HasPrefix(text, "SELECT ") {
		allowed = len(dumpSelectWord.FindAllString(text, -1)) == 1
	}
	if !allowed {
		return fmt.Errorf("%w: %.60q", ErrUnsafeDump, text)
	}
	return nil
}

func filterDump(dst io.Writer, src io.Reader) error {
	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 1<<20), maxDumpLine)
	checker := &dumpChecker{}
	for scanner.Scan() {
		line := scanner.Text()
		inData := checker.copying
		keep, err := checker.accept(line)
		if err != nil {
			return err
		}
		if !keep || (!inData && !keepDumpLine(line)) {
			continue
		}
		if _, err := io.WriteString(dst, line+"\n"); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return checker.end()
}
