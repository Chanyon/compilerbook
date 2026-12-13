// Package lexer turns Cub source text into a stream of tokens.
package lexer

import (
	"fmt"
	"strconv"
	"unicode"

	"cub/token"
)

// Lexer scans a source file rune by rune.
type Lexer struct {
	src  []rune
	pos  int
	line int
	col  int
}

// New creates a lexer. Location information starts at line 1, column 1.
func New(src string) *Lexer {
	return &Lexer{src: []rune(src), line: 1, col: 1}
}

func (l *Lexer) peek() rune {
	if l.pos >= len(l.src) {
		return 0
	}
	return l.src[l.pos]
}

func (l *Lexer) peek2() rune {
	if l.pos+1 >= len(l.src) {
		return 0
	}
	return l.src[l.pos+1]
}

func (l *Lexer) next() rune {
	if l.pos >= len(l.src) {
		return 0
	}
	r := l.src[l.pos]
	l.pos++
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *Lexer) skipSpaceAndComments() error {
	for {
		r := l.peek()
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			l.next()
			continue
		}
		if r == '/' && l.peek2() == '/' {
			for l.peek() != '\n' && l.peek() != 0 {
				l.next()
			}
			continue
		}
		if r == '/' && l.peek2() == '*' {
			startLine, startCol := l.line, l.col
			l.next()
			l.next()
			for {
				if l.peek() == 0 {
					return fmt.Errorf("%d:%d: unterminated block comment", startLine, startCol)
				}
				if l.peek() == '*' && l.peek2() == '/' {
					l.next()
					l.next()
					break
				}
				l.next()
			}
			continue
		}
		return nil
	}
}

// Next returns the next token.
func (l *Lexer) Next() (token.Token, error) {
	if err := l.skipSpaceAndComments(); err != nil {
		return token.Token{}, err
	}
	line, col := l.line, l.col
	r := l.peek()
	if r == 0 {
		return token.Token{Kind: token.EOF, Line: line, Col: col}, nil
	}

	if isLetter(r) {
		start := l.pos
		for isLetter(l.peek()) || isDigit(l.peek()) {
			l.next()
		}
		text := string(l.src[start:l.pos])
		k := token.LookupIdent(text)
		return token.Token{Kind: k, Text: text, Line: line, Col: col}, nil
	}

	if isDigit(r) {
		start := l.pos
		if r == '0' && (l.peek2() == 'x' || l.peek2() == 'X') {
			l.next()
			l.next()
			for isHex(l.peek()) {
				l.next()
			}
		} else {
			for isDigit(l.peek()) {
				l.next()
			}
		}
		text := string(l.src[start:l.pos])
		base := 10
		digits := text
		if len(text) > 2 && text[0] == '0' && (text[1] == 'x' || text[1] == 'X') {
			base = 16
			digits = text[2:]
		}
		v, err := strconv.ParseInt(digits, base, 64)
		if err != nil {
			return token.Token{}, fmt.Errorf("%d:%d: invalid integer %q", line, col, text)
		}
		return token.Token{Kind: token.IntLit, Text: text, Val: v, Line: line, Col: col}, nil
	}

	if r == '"' {
		l.next()
		var out []rune
		for {
			c := l.next()
			if c == 0 || c == '\n' {
				return token.Token{}, fmt.Errorf("%d:%d: unterminated string literal", line, col)
			}
			if c == '"' {
				break
			}
			if c == '\\' {
				e := l.next()
				switch e {
				case 'n':
					out = append(out, '\n')
				case 't':
					out = append(out, '\t')
				case 'r':
					out = append(out, '\r')
				case '\\':
					out = append(out, '\\')
				case '"':
					out = append(out, '"')
				case '0':
					out = append(out, 0)
				default:
					return token.Token{}, fmt.Errorf("%d:%d: unknown escape \\%c", l.line, l.col, e)
				}
				continue
			}
			out = append(out, c)
		}
		return token.Token{Kind: token.StringLit, Text: string(out), Str: string(out), Line: line, Col: col}, nil
	}

	// multi-character operators first
	two := func(k token.Kind) token.Token {
		l.next()
		l.next()
		return token.Token{Kind: k, Text: k.String(), Line: line, Col: col}
	}
	if r == '=' && l.peek2() == '=' {
		return two(token.Eq), nil
	}
	if r == '!' && l.peek2() == '=' {
		return two(token.Ne), nil
	}
	if r == '<' && l.peek2() == '=' {
		return two(token.Le), nil
	}
	if r == '>' && l.peek2() == '=' {
		return two(token.Ge), nil
	}
	if r == '&' && l.peek2() == '&' {
		return two(token.AndAnd), nil
	}
	if r == '|' && l.peek2() == '|' {
		return two(token.OrOr), nil
	}

	single := map[rune]token.Kind{
		'(': token.LParen, ')': token.RParen,
		'{': token.LBrace, '}': token.RBrace,
		'[': token.LBracket, ']': token.RBracket,
		',': token.Comma, ';': token.Semi, ':': token.Colon, '.': token.Dot,
		'=': token.Assign, '+': token.Plus, '-': token.Minus,
		'*': token.Star, '/': token.Slash, '%': token.Percent,
		'<': token.Lt, '>': token.Gt, '!': token.Bang, '&': token.Amp,
	}
	if k, ok := single[r]; ok {
		l.next()
		return token.Token{Kind: k, Text: k.String(), Line: line, Col: col}, nil
	}

	return token.Token{}, fmt.Errorf("%d:%d: unexpected character %q", line, col, r)
}

func isLetter(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isHex(r rune) bool {
	return isDigit(r) || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}
