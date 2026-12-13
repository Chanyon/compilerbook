// Package token defines the lexical tokens of the Cub language.
package token

import "fmt"

// Kind is the kind of a token.
type Kind int

const (
	EOF Kind = iota
	Ident
	IntLit
	StringLit

	// keywords
	Func
	Var
	If
	Else
	While
	Return
	Break
	Continue
	True
	False
	Null
	Module
	Import
	Pub

	// punctuation and operators
	LParen
	RParen
	LBrace
	RBrace
	LBracket
	RBracket
	Comma
	Semi
	Colon
	Dot

	Assign // =
	Plus
	Minus
	Star
	Slash
	Percent

	Eq // ==
	Ne // !=
	Lt
	Le
	Gt
	Ge
	AndAnd
	OrOr
	Bang
	Amp
)

var names = map[Kind]string{
	EOF:       "EOF",
	Ident:     "identifier",
	IntLit:    "integer",
	StringLit: "string",
	Func:      "func",
	Var:       "var",
	If:        "if",
	Else:      "else",
	While:     "while",
	Return:    "return",
	Break:     "break",
	Continue:  "continue",
	True:      "true",
	False:     "false",
	Null:      "null",
	Module:    "module",
	Import:    "import",
	Pub:       "pub",
	LParen:    "(",
	RParen:    ")",
	LBrace:    "{",
	RBrace:    "}",
	LBracket:  "[",
	RBracket:  "]",
	Comma:     ",",
	Semi:      ";",
	Colon:     ":",
	Dot:       ".",
	Assign:    "=",
	Plus:      "+",
	Minus:     "-",
	Star:      "*",
	Slash:     "/",
	Percent:   "%",
	Eq:        "==",
	Ne:        "!=",
	Lt:        "<",
	Le:        "<=",
	Gt:        ">",
	Ge:        ">=",
	AndAnd:    "&&",
	OrOr:      "||",
	Bang:      "!",
	Amp:       "&",
}

func (k Kind) String() string {
	if s, ok := names[k]; ok {
		return s
	}
	return fmt.Sprintf("token(%d)", int(k))
}

// Token is a single lexical token with its source position.
type Token struct {
	Kind Kind
	Text string
	Val  int64  // for IntLit
	Str  string // for StringLit
	Line int
	Col  int
}

var keywords = map[string]Kind{
	"func":     Func,
	"var":      Var,
	"if":       If,
	"else":     Else,
	"while":    While,
	"return":   Return,
	"break":    Break,
	"continue": Continue,
	"true":     True,
	"false":    False,
	"null":     Null,
	"module":   Module,
	"import":   Import,
	"pub":      Pub,
}

// LookupIdent returns the keyword kind for s, or Ident.
func LookupIdent(s string) Kind {
	if k, ok := keywords[s]; ok {
		return k
	}
	return Ident
}
