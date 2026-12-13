# 附录 A：Cub 语言语法与词法

## A.1 词法

### A.1.1 空白与注释

```text
空白：空格、制表符、回车、换行
行注释：// 直到行尾
块注释：/* ... */，不能嵌套
```

### A.1.2 标识符

```text
ident := (letter | "_") (letter | digit | "_")*
```

`letter` 包括 Unicode 字母；实际使用中建议只用 ASCII 字母、数字和下划线。

### A.1.3 整数

```text
decimal := digit+
hex     := "0" ("x" | "X") hexdigit+
```

整数是 64 位有符号数。超出范围会在词法分析阶段报错。

### A.1.4 字符串

```text
string  := '"' (char | escape)* '"'
escape  := "\n" | "\t" | "\r" | "\\" | "\"" | "\0"
```

字符串不能跨行。字符串只作为 `print_str` 的字面量参数。

### A.1.5 关键字

```text
func var if else while return break continue true false null
module import pub
```

### A.1.6 运算符与标点

```text
( ) { } [ ] , ; : .
= + - * / %
== != < <= > >=
&& || ! &
```

### A.1.7 运算符优先级

从低到高：

| 优先级 | 运算符 | 结合性 |
|---|---|---|
| 1 | `\|\|` | 左 |
| 2 | `&&` | 左 |
| 3 | `==` `!=` | 左 |
| 4 | `<` `<=` `>` `>=` | 左 |
| 5 | `+` `-` | 左 |
| 6 | `*` `/` `%` | 左 |
| 7 | 一元 `-` `!` `&` `*` | 右 |
| 8 | `p[i]`、`f(...)`、`m.f(...)` | 后缀 |

## A.2 语法

### A.2.1 程序

```text
file    := ("module" ident ";")? import* item*
import  := "import" ident ";"
item    := ("pub")? (funcDecl | globalVar)
```

- 单文件程序可以省略 `module`，加载器会把它当作隐式模块 `__main__`；
- 使用 `import` 时必须先写 `module`；
- `module` 和 `import` 必须出现在所有声明之前；
- 目录名必须与 `module` 后面的名字一致。

### A.2.2 函数

```text
funcDecl := "func" ident "(" params? ")" ":" type block
params   := param ("," param)*
param    := ident ":" type
type     := "int" | "bool" | "ptr"
```

所有函数返回值，`main` 必须无参并返回 `int`。

### A.2.3 全局变量

```text
globalVar := "var" ident ":" type ("=" expr)? ";"
```

### A.2.4 语句

```text
stmt := varStmt
      | ifStmt
      | whileStmt
      | returnStmt
      | breakStmt
      | continueStmt
      | blockStmt
      | assignStmt
      | exprStmt

varStmt      := "var" ident ":" type ("=" expr)? ";"
ifStmt       := "if" expr block ("else" (ifStmt | block))?
whileStmt    := "while" expr block
returnStmt   := "return" expr? ";"
breakStmt    := "break" ";"
continueStmt := "continue" ";"
blockStmt    := block
block        := "{" stmt* "}"
assignStmt   := lvalue "=" expr ";"
exprStmt     := expr ";"
```

### A.2.5 表达式

```text
expr        := or
or          := and ("||" and)*
and         := equality ("&&" equality)*
equality    := relational (("==" | "!=") relational)*
relational  := additive (("<" | "<=" | ">" | ">=") additive)*
additive    := multiplicative (("+" | "-") multiplicative)*
multiplicative := unary (("*" | "/" | "%") unary)*
unary       := ("-" | "!" | "&" | "*") unary | postfix
postfix     := primary ("[" expr "]")*
primary     := INT
             | STRING
             | "true" | "false" | "null"
             | ident ("." ident)? ("(" args? ")")?
             | "(" expr ")"
args        := expr ("," expr)*
```

### A.2.6 左值

```text
lvalue := ident | "*" unary | postfix "[" expr "]"
```

## A.3 类型规则

### A.3.1 基本类型

```text
int   64 位有符号整数
bool  布尔值，运行时 0/1
ptr   指针，指向 64 位单元
str   仅用于字符串字面量，不能声明变量
```

### A.3.2 表达式

| 表达式 | 要求 | 结果 |
|---|---|---|
| `-x` | `x: int` | `int` |
| `!x` | `x: bool` | `bool` |
| `&x` | `x` 是左值 | `ptr` |
| `*p` | `p: ptr` | `int`（左值） |
| `p[i]` | `p: ptr`, `i: int` | `int`（左值） |
| `x + y` | `int + int` | `int` |
| `p + i` | `ptr + int` | `ptr` |
| `i + p` | `int + ptr` | `ptr` |
| `p - i` | `ptr - int` | `ptr` |
| `x - y` | `int - int` | `int` |
| `x * y` | `int * int` | `int` |
| `x / y` | `int / int` | `int` |
| `x % y` | `int % int` | `int` |
| `x < y` 等 | `int` 与 `int` | `bool` |
| `x == y` | `int/int`、`bool/bool`、`ptr/ptr` | `bool` |
| `x && y` | `bool` 与 `bool` | `bool` |
| `x \|\| y` | `bool` 与 `bool` | `bool` |

### A.3.3 赋值

左值类型必须和右值类型完全一致。Cub 不做隐式数值转换。

### A.3.4 函数调用

实参个数和类型必须与声明一致。实参从左到右求值。

### A.3.5 内建函数

```text
print_int(int)   -> int
print_bool(bool) -> int
print_str(str)   -> int   // 只接受字符串字面量
println()        -> int
alloc(int)       -> ptr
```

用户函数和全局变量不能与内建函数重名；局部变量可以同名，但在调用位置会被当作变量而报错。

## A.4 作用域

- 非限定名字只查当前函数的局部作用域和**当前模块**的全局变量/函数；
- 导入模块的公开符号必须用 `模块名.符号名` 访问；
- 函数参数和函数体顶层局部变量在同一个作用域；
- 每个 `{ ... }` 块引入新作用域；
- 内层声明可以遮蔽外层同名变量；
- 同一作用域不能重复声明同名变量；
- 同一模块内全局变量和函数不能重名；
- 不同模块可以定义同名符号；
- 默认所有顶层声明私有，`pub` 公开；
- 函数只能顶层声明，不能嵌套；
- 每个模块目录下的所有 `.cub` 文件都属于该模块，import 取模块级并集；
- 根模块必须提供 `main`；被导入模块的 `main` 不作为程序入口。

## A.5 程序入口

- 必须存在 `main`；
- `main` 无参数；
- `main` 返回 `int`；
- 返回值作为进程退出码（低 8 位有效）。

## A.6 语义限制

- 函数必须在所有路径上返回值（保守判定）；
- `break` / `continue` 只能在循环内；
- 条件必须是 `bool`；
- 不能对非左值取地址；
- 不能解引用非 `ptr`；
- 字符串不能参与算术或比较；
- `void` 和 `str` 不能作为变量、参数或返回类型（字符串字面量除外）。
