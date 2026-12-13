// Package ast defines the syntax tree shared by every stage of the compiler.
package ast

import "fmt"

// Pos is a source position. Lines and columns start at 1.
type Pos struct {
	Line int
	Col  int
}

func (p Pos) String() string { return fmt.Sprintf("%d:%d", p.Line, p.Col) }

// Type is a Cub static type. Cub has 64-bit integers, booleans and pointers.
type Type int

const (
	Invalid Type = iota
	Int
	Bool
	Ptr
	Str // only string literals have this type
	Void
)

func (t Type) String() string {
	switch t {
	case Int:
		return "int"
	case Bool:
		return "bool"
	case Ptr:
		return "ptr"
	case Str:
		return "str"
	case Void:
		return "void"
	default:
		return "<invalid>"
	}
}

// Program is a parsed source file or a whole loaded project.
type Program struct {
	// Per-file header, filled by the parser.
	ModuleName string
	Imports    []string

	Globals []*VarDecl
	Funcs   []*FuncDecl
	Strings []string

	// Project-level information, filled by the loader.
	Modules      []*ModuleInfo
	ModuleByName map[string]*ModuleInfo
	Root         string

	// Filled by semantic analysis. Keys are "module.name".
	FuncByName   map[string]*FuncDecl
	GlobalByName map[string]*VarDecl
}

// ModuleInfo groups every file that belongs to one directory.
type ModuleInfo struct {
	Name    string
	Dir     string
	Files   []string
	Imports []string
	Funcs   []*FuncDecl
	Globals []*VarDecl
}

// Qualified builds the key used in program symbol tables.
func Qualified(module, name string) string {
	if module == "" {
		return name
	}
	return module + "." + name
}

// MainFunc returns the main function of the root module.
func (p *Program) MainFunc() *FuncDecl {
	if p.Root != "" && p.ModuleByName != nil {
		if m := p.ModuleByName[p.Root]; m != nil {
			for _, f := range m.Funcs {
				if f.Name == "main" {
					return f
				}
			}
		}
	}
	if f := p.FuncByName["main"]; f != nil {
		return f
	}
	for _, f := range p.Funcs {
		if f.Name == "main" && (p.Root == "" || f.Module == p.Root) {
			return f
		}
	}
	return nil
}

// FuncDecl is a top-level function declaration.
type FuncDecl struct {
	P        Pos
	Name     string
	Module   string
	Pub      bool
	QualName string
	Params   []*Param
	Ret      Type
	Body     *Block
	Index    int // index in Program.Funcs, filled by sema
	NLocals  int // number of local slots including parameters
}

type Param struct {
	P    Pos
	Name string
	Typ  Type
	Slot int
}

// VarDecl is a local or global variable declaration.
type VarDecl struct {
	P        Pos
	Name     string
	Module   string
	Pub      bool
	Typ      Type
	Init     Expr
	IsGlobal bool
	Index    int // slot for locals, index for globals
}

// VarRef is the symbol-table entry attached to an identifier.
type VarRef struct {
	Name        string
	Module      string
	Typ         Type
	IsGlobal    bool
	Slot        int
	GlobalIndex int
	Decl        *VarDecl
}

// Block is a sequence of statements.
type Block struct {
	P     Pos
	Stmts []Stmt
}

// Expr is an expression node.
type Expr interface {
	Pos() Pos
	GetType() Type
	SetType(Type)
}

// Stmt is a statement node.
type Stmt interface {
	Pos() Pos
}

type IntLit struct {
	P   Pos
	Val int64
	Typ Type
}

type BoolLit struct {
	P   Pos
	Val bool
	Typ Type
}

type NullLit struct {
	P   Pos
	Typ Type
}

type StringLit struct {
	P     Pos
	Val   string
	Index int // index into Program.Strings
	Typ   Type
}

type Ident struct {
	P    Pos
	Name string
	Obj  *VarRef
	Typ  Type
}

type Unary struct {
	P   Pos
	Op  string
	X   Expr
	Typ Type
}

type Binary struct {
	P   Pos
	Op  string
	X   Expr
	Y   Expr
	Typ Type
}

type Call struct {
	P       Pos
	Module  string // empty for an unqualified call
	Name    string
	Args    []Expr
	Func    *FuncDecl
	Builtin string
	Typ     Type
}

// ModuleRef is x.name, a qualified access to another module's public symbol.
type ModuleRef struct {
	P      Pos
	Module string
	Name   string
	Obj    *VarRef
	Typ    Type
}

type Deref struct {
	P   Pos
	X   Expr
	Typ Type
}

// Index is p[i], equivalent to *(p + i).
type Index struct {
	P   Pos
	X   Expr
	Idx Expr
	Typ Type
}

// Addr is &x.
type Addr struct {
	P   Pos
	X   Expr
	Typ Type
}

func (e *IntLit) Pos() Pos    { return e.P }
func (e *BoolLit) Pos() Pos   { return e.P }
func (e *NullLit) Pos() Pos   { return e.P }
func (e *StringLit) Pos() Pos { return e.P }
func (e *Ident) Pos() Pos     { return e.P }
func (e *Unary) Pos() Pos     { return e.P }
func (e *Binary) Pos() Pos    { return e.P }
func (e *Call) Pos() Pos      { return e.P }
func (e *ModuleRef) Pos() Pos { return e.P }
func (e *Deref) Pos() Pos     { return e.P }
func (e *Index) Pos() Pos     { return e.P }
func (e *Addr) Pos() Pos      { return e.P }

func (e *IntLit) GetType() Type    { return e.Typ }
func (e *BoolLit) GetType() Type   { return e.Typ }
func (e *NullLit) GetType() Type   { return e.Typ }
func (e *StringLit) GetType() Type { return e.Typ }
func (e *Ident) GetType() Type     { return e.Typ }
func (e *Unary) GetType() Type     { return e.Typ }
func (e *Binary) GetType() Type    { return e.Typ }
func (e *Call) GetType() Type      { return e.Typ }
func (e *ModuleRef) GetType() Type { return e.Typ }
func (e *Deref) GetType() Type     { return e.Typ }
func (e *Index) GetType() Type     { return e.Typ }
func (e *Addr) GetType() Type      { return e.Typ }

func (e *IntLit) SetType(t Type)    { e.Typ = t }
func (e *BoolLit) SetType(t Type)   { e.Typ = t }
func (e *NullLit) SetType(t Type)   { e.Typ = t }
func (e *StringLit) SetType(t Type) { e.Typ = t }
func (e *Ident) SetType(t Type)     { e.Typ = t }
func (e *Unary) SetType(t Type)     { e.Typ = t }
func (e *Binary) SetType(t Type)    { e.Typ = t }
func (e *Call) SetType(t Type)      { e.Typ = t }
func (e *ModuleRef) SetType(t Type) { e.Typ = t }
func (e *Deref) SetType(t Type)     { e.Typ = t }
func (e *Index) SetType(t Type)     { e.Typ = t }
func (e *Addr) SetType(t Type)      { e.Typ = t }

type VarStmt struct {
	P    Pos
	Decl *VarDecl
}

type AssignStmt struct {
	P      Pos
	Target Expr
	Value  Expr
}

type ExprStmt struct {
	P Pos
	X Expr
}

type IfStmt struct {
	P    Pos
	Cond Expr
	Then *Block
	Else Stmt // nil, *Block, or *IfStmt
}

type WhileStmt struct {
	P    Pos
	Cond Expr
	Body *Block
}

type ReturnStmt struct {
	P     Pos
	Value Expr // may be nil
}

type BreakStmt struct{ P Pos }

type ContinueStmt struct{ P Pos }

type BlockStmt struct {
	P    Pos
	Body *Block
}

func (s *VarStmt) Pos() Pos      { return s.P }
func (s *AssignStmt) Pos() Pos   { return s.P }
func (s *ExprStmt) Pos() Pos     { return s.P }
func (s *IfStmt) Pos() Pos       { return s.P }
func (s *WhileStmt) Pos() Pos    { return s.P }
func (s *ReturnStmt) Pos() Pos   { return s.P }
func (s *BreakStmt) Pos() Pos    { return s.P }
func (s *ContinueStmt) Pos() Pos { return s.P }
func (s *BlockStmt) Pos() Pos    { return s.P }
