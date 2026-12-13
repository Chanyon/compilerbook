# 第 2 章 一个简单的计算器：词法、语法与表达式

## 2.1 先把文本切成 token

编译器看到的第一样东西不是“表达式”，而是字符。字符流里有空格、换行、注释、数字、标识符和运算符。词法分析器（lexer / scanner）的任务，是把这些字符按照规则组合成有意义的**词法单元**（token）。

例如：

```c
var answer: int = 6 * 7;
```

会被切成：

```text
var      关键字
answer   标识符
:        冒号
int      标识符（类型名）
=        赋值号
6        整数字面量
*        乘号
7        整数字面量
;        分号
```

注意：词法分析器不关心 `var answer: int = 6 * 7;` 是否语法正确，它只负责“切”。`6 * 7` 的优先级是语法分析器的事。

### 2.1.1 token 的定义

[`code/token/token.go`](../code/token/token.go) 用枚举表示 token 类别：

```go
type Kind int

const (
    EOF Kind = iota
    Ident
    IntLit
    StringLit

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

    LParen
    RParen
    LBrace
    RBrace
    LBracket
    RBracket
    Comma
    Semi
    Colon

    Assign
    Plus
    Minus
    Star
    Slash
    Percent

    Eq
    Ne
    Lt
    Le
    Gt
    Ge
    AndAnd
    OrOr
    Bang
    Amp
)
```

每个 token 除了类别，还带原始文本、源码位置和字面量值：

```go
type Token struct {
    Kind Kind
    Text string
    Val  int64  // IntLit 的值
    Str  string // StringLit 解码后的内容
    Line int
    Col  int
}
```

位置信息非常重要。编译器报错时不能只说“有语法错误”，而要说“第 12 行第 5 列：期望 `;`，却遇到了 `}`”。

### 2.1.2 手写词法分析器

词法分析器本质上是“看当前字符，决定走哪条分支”。核心循环可以写成：

```go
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
        // 标识符或关键字
    }
    if isDigit(r) {
        // 十进制或十六进制整数
    }
    if r == '"' {
        // 字符串字面量
    }
    // 多字符运算符：== != <= >= && ||
    // 单字符运算符和标点
}
```

几个容易踩坑的地方：

**第一，关键字是标识符的特例。** 先按标识符规则读出完整的单词，再查关键字表：

```go
var keywords = map[string]Kind{
    "func": Func, "var": Var, "if": If, "else": Else,
    "while": While, "return": Return, "break": Break,
    "continue": Continue, "true": True, "false": False,
    "null": Null,
}
```

这样 `iff` 仍然是普通标识符，不会因为前缀是 `if` 就被误判。

**第二，最长匹配。** 看到 `=` 时不能立刻返回，要先看下一个字符是不是 `=`；看到 `&&` 时不能只读一个 `&`。词法分析器必须先尝试双字符运算符，再回退到单字符。

**第三，注释要当空白处理。** Cub 支持 `//` 行注释和 `/* ... */` 块注释。块注释如果到文件结尾还没闭合，要报错。

**第四，字符串转义。** `"a\nb"` 在 token 里应该已经是包含换行的字符串，而不是两个字符 `\` 和 `n`。转义解码放在词法分析器里，语法分析器就不必再处理。

## 2.2 抽象语法树

token 是线性的，语法树是嵌套的。对于表达式：

```c
1 + 2 * 3
```

我们希望得到：

```text
      +
     / \
    1   *
       / \
      2   3
```

而不是：

```text
      *
     / \
    +   3
   / \
  1   2
```

前者表示 `1 + (2 * 3)`，后者表示 `(1 + 2) * 3`。语法分析器的任务，就是根据优先级和括号，构造正确的树。

[`code/ast/ast.go`](../code/ast/ast.go) 为每种节点定义结构体。表达式接口只有三个方法：

```go
type Expr interface {
    Pos() Pos
    GetType() Type
    SetType(Type)
}
```

`Pos` 用于报错，`Type` 是语义分析填充的静态类型。本章只关心结构，不看类型。

几个核心节点：

```go
type IntLit struct {
    P   Pos
    Val int64
    Typ Type
}

type Binary struct {
    P   Pos
    Op  string
    X   Expr
    Y   Expr
    Typ Type
}

type Unary struct {
    P   Pos
    Op  string
    X   Expr
    Typ Type
}

type Call struct {
    P    Pos
    Name string
    Args []Expr
    Typ  Type
}
```

`Binary.P` 记录的是运算符的位置，而不是左操作数的位置。这样报“不能把 bool 和 int 相加”时，可以指向 `+`。

## 2.3 递归下降与优先级

Cub 的表达式文法可以写成：

```text
expr        := or
or          := and ( "||" and )*
and         := equality ( "&&" equality )*
equality    := relational ( ("==" | "!=") relational )*
relational  := additive ( ("<" | "<=" | ">" | ">=") additive )*
additive    := multiplicative ( ("+" | "-") multiplicative )*
multiplicative := unary ( ("*" | "/" | "%") unary )*
unary       := ("-" | "!" | "&" | "*") unary | postfix
postfix     := primary ("[" expr "]")*
primary     := INT | STRING | "true" | "false" | "null"
             | IDENT ("(" args ")")?
             | "(" expr ")"
```

每一层只处理一种优先级，并把下一层当作“更紧的表达式”。这就是**递归下降**。

### 2.3.1 加减与乘除

先看加法层：

```go
func (p *parser) parseAdditive() (ast.Expr, error) {
    x, err := p.parseMultiplicative()
    if err != nil {
        return nil, err
    }
    for p.cur.Kind == token.Plus || p.cur.Kind == token.Minus {
        op := p.cur.Text
        pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
        if err := p.advance(); err != nil {
            return nil, err
        }
        y, err := p.parseMultiplicative()
        if err != nil {
            return nil, err
        }
        x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
    }
    return x, nil
}
```

这段代码有三个关键点：

1. 先解析一个**乘除表达式**，它是加法层的“原子”；
2. `for` 循环处理连续的 `+`、`-`，因此是**左结合**：`1 - 2 - 3` 变成 `(1 - 2) - 3`；
3. 每次构造 `Binary` 时，把当前的 `x` 作为左子树，新解析的 `y` 作为右子树。

乘除层完全类似，只是调用 `parseUnary`：

```go
func (p *parser) parseMultiplicative() (ast.Expr, error) {
    x, err := p.parseUnary()
    if err != nil {
        return nil, err
    }
    for p.cur.Kind == token.Star || p.cur.Kind == token.Slash || p.cur.Kind == token.Percent {
        op := p.cur.Text
        pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
        if err := p.advance(); err != nil {
            return nil, err
        }
        y, err := p.parseUnary()
        if err != nil {
            return nil, err
        }
        x = &ast.Binary{P: pos, Op: op, X: x, Y: y}
    }
    return x, nil
}
```

### 2.3.2 为什么优先级“越高越深”

`parseAdditive` 调用 `parseMultiplicative`，意味着乘除表达式先被组装成子树，然后才成为加法的操作数。所以 `1 + 2 * 3` 自然得到 `1 + (2 * 3)`。

如果要支持 `**` 这种右结合运算符，循环就要换成递归：

```text
power := unary ( "**" power )?
```

右结合的语言通常这样写。Cub 没有幂运算，这里不展开。

### 2.3.3 一元运算

一元运算符和二元运算符的区别是：它只吃一个操作数，而且通常优先级最高（除了后缀）。

```go
func (p *parser) parseUnary() (ast.Expr, error) {
    switch p.cur.Kind {
    case token.Minus, token.Bang, token.Amp, token.Star:
        op := p.cur.Text
        pos := ast.Pos{Line: p.cur.Line, Col: p.cur.Col}
        if err := p.advance(); err != nil {
            return nil, err
        }
        x, err := p.parseUnary()
        if err != nil {
            return nil, err
        }
        switch op {
        case "*":
            return &ast.Deref{P: pos, X: x}, nil
        case "&":
            return &ast.Addr{P: pos, X: x}, nil
        default:
            return &ast.Unary{P: pos, Op: op, X: x}, nil
        }
    }
    return p.parsePostfix()
}
```

注意 `parseUnary` 递归调用自己，所以 `--x`、`!!flag` 都能解析。`-` 和 `!` 放进 `Unary`，`*` 和 `&` 有专门的节点，因为它们在语义上不是普通算术：`*` 是解引用，`&` 是取地址。

### 2.3.4 后缀与函数调用

后缀运算符包括数组下标 `p[i]` 和函数调用 `f(x, y)`。Cub 不允许 `f()()`，所以调用只在标识符后面出现。

```go
func (p *parser) parsePrimary() (ast.Expr, error) {
    t := p.cur
    switch t.Kind {
    case token.Ident:
        if err := p.advance(); err != nil {
            return nil, err
        }
        if p.cur.Kind == token.LParen {
            return p.parseCall(t)
        }
        return &ast.Ident{Name: t.Text}, nil
    case token.LParen:
        if err := p.advance(); err != nil {
            return nil, err
        }
        x, err := p.parseExpr()
        if err != nil {
            return nil, err
        }
        if _, err := p.expect(token.RParen); err != nil {
            return nil, err
        }
        return x, nil
    // INT、STRING、true/false/null……
    }
}
```

括号的处理很巧妙：它不创建新节点，而是直接返回括号里的表达式。`(1 + 2) * 3` 的树和“先算 1+2”的树完全一样。

下标由 `parsePostfix` 循环处理：

```go
for p.cur.Kind == token.LBracket {
    // 解析 [expr]
    x = &ast.Index{P: pos, X: x, Idx: idx}
}
```

因此 `a[0][1]` 会变成 `Index(Index(a, 0), 1)`。Cub 的类型系统只允许对 `ptr` 取下标，所以第二层下标是否合法，由语义分析决定。

## 2.4 从表达式到值

在进入完整解释器之前，先写一个只支持整数表达式的求值器，验证语法树是否正确：

```go
func eval(e ast.Expr) (int64, error) {
    switch n := e.(type) {
    case *ast.IntLit:
        return n.Val, nil
    case *ast.Unary:
        v, err := eval(n.X)
        if err != nil {
            return 0, err
        }
        switch n.Op {
        case "-":
            return -v, nil
        case "!":
            if v == 0 { return 1, nil }
            return 0, nil
        }
    case *ast.Binary:
        x, err := eval(n.X)
        if err != nil {
            return 0, err
        }
        y, err := eval(n.Y)
        if err != nil {
            return 0, err
        }
        switch n.Op {
        case "+": return x + y, nil
        case "-": return x - y, nil
        case "*": return x * y, nil
        case "/":
            if y == 0 { return 0, fmt.Errorf("division by zero") }
            return x / y, nil
        case "%":
            if y == 0 { return 0, fmt.Errorf("division by zero") }
            return x % y, nil
        }
    }
    return 0, fmt.Errorf("unsupported expression")
}
```

这段代码很短，却揭示了编译器的本质：**语法树是数据，求值是对数据的递归遍历**。

解释器章节会把 `int64` 换成 `Value`，把“只有一个表达式”扩展成“程序、变量、函数”。

## 2.5 一个完整的解析入口

[`code/parser/parser.go`](../code/parser/parser.go) 的入口先读第一个 token，然后循环解析顶层声明：

```go
func Parse(src string) (*ast.Program, error) {
    p := &parser{lx: lexer.New(src)}
    if err := p.advance(); err != nil {
        return nil, err
    }
    prog := &ast.Program{
        FuncByName:   map[string]*ast.FuncDecl{},
        GlobalByName: map[string]*ast.VarDecl{},
    }
    for p.cur.Kind != token.EOF {
        switch p.cur.Kind {
        case token.Func:
            f, err := p.parseFunc()
            // ...
            prog.Funcs = append(prog.Funcs, f)
        case token.Var:
            v, err := p.parseVar(true)
            // ...
            prog.Globals = append(prog.Globals, v)
        default:
            return nil, p.errf("expected 'func' or 'var'")
        }
    }
    return prog, nil
}
```

`p.advance()` 负责“看下一个 token”。所有 `expect`、`parseXxx` 都建立在它之上。语法分析器不需要一次性读入所有 token；它只需要当前 token 和足够的前瞻。

## 2.6 错误处理

递归下降的一个好处是错误位置很准。每次 `expect` 失败，都指向当前 token：

```go
func (p *parser) expect(k token.Kind) (token.Token, error) {
    if p.cur.Kind != k {
        return token.Token{}, p.errf("expected %s, got %s", k, p.cur.Kind)
    }
    // ...
}
```

例如：

```c
func main(): int {
    var x: int = 1
    return 0;
}
```

会在 `return` 处报：

```text
3:5: expected ;, got return
```

工业编译器会在这里插入一个“虚拟分号”，继续解析后面的代码，以便一次报告多个错误。本书选择“遇到第一个错误就停”，让实现保持简单。

## 2.7 验证

把下面的表达式放进一个最小程序：

```c
func main(): int {
    print_int(1 + 2 * 3);   // 7
    println();
    print_int((1 + 2) * 3); // 9
    println();
    print_int(-5 + 2);      // -3
    println();
    return 0;
}
```

运行：

```bash
./cub run examples/calc.cub
```

如果输出是 `7`、`9`、`-3`，说明优先级、括号和一元运算都正确。

## 2.8 练习

1. 在词法分析器中加入 `>=`、`<=`、`!=` 的识别，并写测试确认 `a<=b` 不会被切成 `a < = b`。
2. 为 Cub 增加一元 `+`。它应该生成什么 AST？类型规则是什么？
3. 修改 `parseAdditive`，让 `-` 成为右结合。表达式 `1 - 2 - 3` 的结果会变成多少？这符合直觉吗？
4. 给 `parsePrimary` 增加对十六进制整数的支持（词法分析器已经支持 `0x`）。
5. 写一个 `dump(e ast.Expr) string`，把语法树打印成带括号的前缀形式，例如 `1 + 2 * 3` 输出 `(+ 1 (* 2 3))`。这个工具在后面调试字节码时很有用。

下一章，我们让表达式拥有“记忆”：变量、作用域和静态类型检查。
