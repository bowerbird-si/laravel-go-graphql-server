// Package language implements the GraphQL grammar from webonyx/graphql-php 15.54.6 (MIT).
package language

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Token indexes Unicode code points. End is exclusive.
type Token struct {
	Kind                     string
	Value                    string
	Start, End, Line, Column int
}

// SyntaxError carries the first invalid source position.
type SyntaxError struct {
	Message                string
	Position, Line, Column int
}

func (e *SyntaxError) Error() string { return e.Message }

type cursor struct {
	src           []rune
	i, line, base int
}

func (c *cursor) peek() rune {
	if c.i >= len(c.src) {
		return -1
	}
	return c.src[c.i]
}
func (c *cursor) take() rune {
	ch := c.peek()
	if ch < 0 {
		return ch
	}
	c.i++
	if ch == '\r' || ch == '\n' {
		if ch != '\n' || c.i < 2 || c.src[c.i-2] != '\r' {
			c.line++
		}
		c.base = c.i
	}
	return ch
}
func (c *cursor) eat(ch rune) bool {
	if c.peek() != ch {
		return false
	}
	c.take()
	return true
}
func (c *cursor) part(n int) string { return string(c.src[c.i:min(c.i+n, len(c.src))]) }
func (c *cursor) err(msg string) *SyntaxError {
	return &SyntaxError{"Syntax Error: " + msg, c.i, c.line, c.i - c.base + 1}
}
func describe(ch rune) string {
	if ch < 0 {
		return "<EOF>"
	}
	if ch >= 127 {
		return fmt.Sprintf(`"\u%x"`, ch)
	}
	if ch == '/' {
		return `"\/"`
	}
	if ch == '<' || ch == '>' || ch == '&' {
		return strconv.Quote(string(ch))
	}
	b, _ := json.Marshal(string(ch))
	return string(b)
}
func digit(ch rune) bool { return ch >= '0' && ch <= '9' }
func name(ch rune) bool  { return ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' }
func (c *cursor) digits() bool {
	start := c.i
	for digit(c.peek()) {
		c.take()
	}
	return c.i > start
}
func (c *cursor) number(t *Token) *SyntaxError {
	invalid := func() *SyntaxError { return c.err("Invalid number, expected digit but got: " + describe(c.peek())) }
	t.Kind = "Int"
	c.eat('-')
	if c.eat('0') {
		if digit(c.peek()) {
			return c.err("Invalid number, unexpected digit after 0: " + describe(c.peek()))
		}
	} else if !c.digits() {
		return invalid()
	}
	if c.eat('.') {
		t.Kind = "Float"
		if !c.digits() {
			return invalid()
		}
	}
	if c.eat('e') || c.eat('E') {
		t.Kind = "Float"
		if !c.eat('-') {
			c.eat('+')
		}
		if !c.digits() {
			return invalid()
		}
	}
	if name(c.peek()) || c.peek() == '.' {
		return invalid()
	}
	t.Value = string(c.src[t.Start:c.i])
	return nil
}

func hex(s string) (rune, bool) {
	for _, ch := range s {
		if !digit(ch) && !(ch >= 'a' && ch <= 'f') && !(ch >= 'A' && ch <= 'F') {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 16, 32)
	return rune(n), err == nil
}
func (c *cursor) unicodeEscape() (rune, *SyntaxError) {
	pos := *c
	c.take()
	if c.eat('{') {
		start := c.i
		for c.i-start < 8 {
			if _, ok := hex(c.part(1)); !ok {
				break
			}
			c.take()
		}
		n, ok := hex(string(c.src[start:c.i]))
		if ok && utf8.ValidRune(n) && c.eat('}') {
			return n, nil
		}
		return 0, pos.err("Invalid character escape sequence: " + `\u{` + string(c.src[start:c.i]) + c.part(1))
	}
	raw := c.part(4)
	n, ok := hex(raw)
	if !ok || len(raw) != 4 || n >= 0xdc00 && n <= 0xdfff {
		return 0, pos.err(`Invalid character escape sequence: \u` + raw)
	}
	c.i += 4
	if n >= 0xd800 && n <= 0xdbff {
		tail := c.part(6)
		m, ok := hex(strings.TrimPrefix(tail, `\u`))
		if !ok || len(tail) != 6 || !strings.HasPrefix(tail, `\u`) || m < 0xdc00 || m > 0xdfff {
			pos.i += 6
			return 0, pos.err("Invalid UTF-16 trailing surrogate: " + tail)
		}
		c.i += 6
		n = 0x10000 + (n-0xd800)*1024 + m - 0xdc00
	}
	return n, nil
}

// Dedent removes common indentation after the first line of a block string.
func Dedent(raw string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"), "\n")
	indent := len(raw)
	for _, line := range lines[1:] {
		if trim := strings.TrimLeft(line, " \t"); trim != "" {
			indent = min(indent, len(line)-len(trim))
		}
	}
	for i := 1; i < len(lines); i++ {
		lines[i] = lines[i][min(indent, len(lines[i])):]
	}
	for len(lines) > 0 && strings.Trim(lines[0], " \t") == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.Trim(lines[len(lines)-1], " \t") == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
func (c *cursor) quoted(t *Token) *SyntaxError {
	block := c.part(3) == `"""`
	t.Kind = "String"
	c.take()
	if block {
		c.i += 2
		t.Kind = "BlockString"
	}
	var b strings.Builder
	for c.peek() >= 0 {
		ch := c.peek()
		if block {
			if c.part(3) == `"""` {
				c.i += 3
				t.Value = Dedent(b.String())
				return nil
			}
			if ch == '\\' && c.part(4) == `\"""` {
				c.i += 4
				b.WriteString(`"""`)
				continue
			}
		} else {
			if c.eat('"') {
				t.Value = b.String()
				return nil
			}
			if ch == '\n' || ch == '\r' {
				break
			}

			if c.eat('\\') {
				if c.peek() < 0 {
					break
				}
				if c.peek() == 'u' {
					r, err := c.unicodeEscape()
					if err != nil {
						return err
					}
					b.WriteRune(r)
					continue
				}
				i := strings.IndexRune(`"\/bfnrt`, c.peek())
				if i < 0 {
					return c.err("Invalid character escape sequence: \\" + c.part(1))
				}
				c.take()
				b.WriteByte("\"\\/\b\f\n\r\t"[i])
				continue
			}
		}
		if ch < 32 && ch != '\t' && ch != '\r' && ch != '\n' {
			return c.err("Invalid character within String: " + describe(ch))
		}
		b.WriteRune(c.take())
	}
	return c.err("Unterminated string.")
}
func (c *cursor) next() (Token, *SyntaxError) {
	for strings.ContainsRune(" \t\r\n,\ufeff", c.peek()) {
		c.take()
	}
	t := Token{Start: c.i, Line: c.line, Column: c.i - c.base + 1}
	ch := c.peek()
	switch {
	case ch < 0:
		t.Kind = "<EOF>"
	case ch == '#':
		c.take()
		for c.peek() >= 32 || c.peek() == '\t' {
			c.take()
		}
		t.Kind = "Comment"
		t.Value = string(c.src[t.Start+1 : min(c.i+1, len(c.src))])
	case name(ch):
		for name(c.peek()) || digit(c.peek()) {
			c.take()
		}
		t.Kind = "Name"
		t.Value = string(c.src[t.Start:c.i])
	case digit(ch) || ch == '-':
		if err := c.number(&t); err != nil {
			return t, err
		}
	case ch == '"':
		if err := c.quoted(&t); err != nil {
			return t, err
		}
	case strings.ContainsRune("!$&():=@[]{|}", ch):
		t.Kind = string(c.take())
	case c.part(3) == "...":
		t.Kind = "..."
		c.i += 3
	case ch < 32:
		return t, c.err("Cannot contain the invalid character " + describe(ch))
	case ch == 39:
		return t, c.err(`Unexpected single quote character ('), did you mean to use a double quote (")?`)
	default:
		return t, c.err("Cannot parse the unexpected character " + describe(ch) + ".")
	}
	t.End = c.i
	return t, nil
}

// Lex returns comments and a final EOF. A zero limit selects 4096 tokens.
func Lex(source string, limit int) ([]Token, *SyntaxError) {
	return scan(source, limit, false)
}
func scan(source string, limit int, trusted bool) ([]Token, *SyntaxError) {
	if !trusted && len(source) > 65536 {
		return nil, (&cursor{line: 1}).err("Request limit exceeded.")
	}
	if limit <= 0 || limit > 4096 {
		limit = 4096
	}
	if !utf8.ValidString(source) {
		for i, r := range source {
			if r == utf8.RuneError {
				if _, size := utf8.DecodeRuneInString(source[i:]); size == 1 {
					pos := utf8.RuneCountInString(source[:i])
					line, col := NewSource(source, "").Location(pos)
					return nil, &SyntaxError{fmt.Sprintf("Syntax Error: Invalid UTF-8 byte: 0x%02X", source[i]), pos, line, col}
				}
			}
		}
	}
	c := cursor{src: []rune(source), line: 1}
	var tokens []Token
	n := 0
	for {
		t, err := c.next()
		if err != nil {
			return tokens, err
		}
		if t.Kind != "Comment" && t.Kind != "<EOF>" {
			n++
			if !trusted && n > limit {
				return tokens, &SyntaxError{fmt.Sprintf("Syntax Error: Document contains more than %d tokens. Parsing aborted.", limit), t.Start, t.Line, t.Column}
			}
		}
		tokens = append(tokens, t)
		if t.Kind == "<EOF>" {
			return tokens, nil
		}
	}
}

// Lexer supports lookahead without consuming the next significant token.
type Lexer struct {
	tokens []Token
	err    *SyntaxError
	i      int
}

// NewLexer scans one source with the specified token limit.
func NewLexer(source string, limit int) *Lexer {
	tokens, err := Lex(source, limit)
	return &Lexer{tokens: tokens, err: err}
}

// Lookahead returns the next significant token or the first lexical error.
func (l *Lexer) Lookahead() (Token, *SyntaxError) {
	for l.i < len(l.tokens) && l.tokens[l.i].Kind == "Comment" {
		l.i++
	}
	if l.i >= len(l.tokens) {
		return Token{}, l.err
	}
	return l.tokens[l.i], nil
}

// Advance consumes one significant token. EOF remains available.
func (l *Lexer) Advance() (Token, *SyntaxError) {
	t, err := l.Lookahead()
	if err == nil && t.Kind != "<EOF>" {
		l.i++
	}
	return t, err
}

// Description is the token representation used by syntax errors.
func (t Token) Description() string { return description(t) }
