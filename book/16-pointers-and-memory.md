# 第 16 章 指针与内存

## 16.1 指针是“地址 + 类型”

在 Cub 里，指针只有一个类型：`ptr`，指向一个 64 位整数单元。

```c
var x: int = 42;
var p: ptr = &x;
*p = 43;
print_int(x);   // 43
```

`&x` 取地址，`*p` 解引用。指针本身也是一个 64 位值，可以赋给变量、作为参数传递、比较是否为空。

```c
func set(p: ptr, v: int): int {
    *p = v;
    return 0;
}

func main(): int {
    var x: int = 0;
    set(&x, 99);
    print_int(x);   // 99
    return 0;
}
```

这和 C 的 `int*` 很像，但 Cub 不做类型参数化：所有指针都指向 `int` 单元。少了一层泛型，类型系统简单很多。

## 16.2 左值与地址

不是所有表达式都有地址。Cub 规定三种左值：

- 变量：`x`
- 解引用：`*p`
- 下标：`p[i]`

只有左值可以取地址，也只有左值可以放在赋值号左边。

```c
&x        // 合法
&*p       // 合法，等价于 p
&p[1]     // 合法，等价于 p + 1
&(x + 1)  // 非法：临时值没有地址
&42       // 非法
```

语义分析用 `checkLValue` 统一检查：

```go
func (c *Checker) checkLValue(e ast.Expr) (ast.Type, error) {
    switch e.(type) {
    case *ast.Ident, *ast.Deref, *ast.Index:
        return c.checkExpr(e)
    default:
        return ast.Invalid, c.errf(e.Pos(), "expression is not assignable")
    }
}
```

### 16.2.1 取地址

```go
case *ast.Addr:
    t, err := c.checkLValue(n.X)
    if err != nil {
        return ast.Invalid, err
    }
    _ = t
    n.SetType(ast.Ptr)
    return ast.Ptr, nil
```

取地址的结果总是 `ptr`。被取地址的表达式可以是 `int`、`bool` 或 `ptr` 变量；Cub 不区分“指向 int 的指针”和“指向 bool 的指针”，因为指针运算只按 8 字节单元走。

### 16.2.2 解引用

```go
case *ast.Deref:
    t, err := c.checkExpr(n.X)
    if err != nil {
        return ast.Invalid, err
    }
    if t != ast.Ptr {
        return ast.Invalid, c.errf(n.P, "cannot dereference %s", t)
    }
    n.SetType(ast.Int)
    return ast.Int, nil
```

`*p` 的类型是 `int`。它也是左值，所以可以写 `*p = 1`，也可以 `&*p`。

### 16.2.3 下标

```go
case *ast.Index:
    bt, err := c.checkExpr(n.X)
    it, err := c.checkExpr(n.Idx)
    if bt != ast.Ptr || it != ast.Int {
        return ast.Invalid, c.errf(n.P, "indexing needs ptr[int], got %s[%s]", bt, it)
    }
    n.SetType(ast.Int)
    return ast.Int, nil
```

`p[i]` 在语义上等价于 `*(p + i)`。编译器甚至在字节码生成时直接复用 `addr(p[i]) = p + i`。

## 16.3 指针算术

Cub 允许：

```c
p + i
i + p
p - i
p[0]
```

不允许：

```c
p + q      // 两个指针相加没有意义
p - q      // 指针相减暂不支持
p * 2      // 指针乘法没有意义
```

`p + i` 的单位是**元素**，不是字节。`p + 1` 指向下一个 64 位单元。

这个区别在后端非常重要：

- 虚拟机的内存是 `[]int64`，地址就是单元下标，`p + i` 直接加 `i`；
- 机器码的地址是字节地址，`p + i` 必须加 `i * 8`。

字节码用 `PTR_ADD` 把“元素加法”单独表示出来：

```go
if n.Op == "+" && (n.X.GetType() == ast.Ptr || n.Y.GetType() == ast.Ptr) {
    // 统一成“指针在下，整数在上”
    c.emit(PtrAdd, 0, 0)
}
```

虚拟机实现：

```go
case bytecode.PtrAdd:
    x, y := v.bin()   // x=指针，y=下标
    v.push(x + y)
```

机器码实现：

```go
case bytecode.PtrAdd:
    a.Pop(RCX)        // 下标
    a.Pop(RAX)        // 指针
    a.ShlRI(RCX, 3)   // 下标 * 8
    a.AddRR(RAX, RCX)
    a.Push(RAX)
```

`shl rcx, 3` 就是乘以 8。因为 Cub 的单元固定是 8 字节，不需要运行时乘以类型大小。

## 16.4 null

`null` 是空指针：

```c
var p: ptr = null;
if p == null {
    print_str("empty\n");
}
```

Cub 只允许指针和指针比较，或者指针和 `null` 比较：

```go
case "==", "!=":
    if lt != rt {
        return ast.Invalid, c.errf(n.P, "cannot compare %s with %s", lt, rt)
    }
    if lt != ast.Int && lt != ast.Bool && lt != ast.Ptr {
        return ast.Invalid, c.errf(n.P, "cannot compare values of type %s", lt)
    }
```

`null` 的类型就是 `ptr`，所以 `p == null` 合法。

### 16.4.1 地址 0 不能是有效指针

三种后端都必须保证 `null` 和合法指针可区分。

**解释器**：`null` 是 `nil` 的 `*Pointer`，合法指针非 nil。

**虚拟机**：内存单元 0 保留给 `null`，全局变量从 1 开始，堆从 `G+1` 开始：

```go
heap: p.Globals + 1
```

**机器码**：`null` 是 0，而 `mmap` 返回的堆地址、栈地址、数据段地址都不可能是 0。Linux 默认不允许映射地址 0，所以 0 永远不可解引用。

这是一条很容易被忽略的规则。如果虚拟机让第一次 `alloc` 返回 0，`p == null` 就会误判，程序会出现难以理解的 bug。

## 16.5 alloc：堆内存

```c
var a: ptr = alloc(5);
a[0] = 10;
a[4] = 50;
```

`alloc(n)` 分配 `n` 个 64 位单元，返回指向第一个单元的指针。内存初始为零。

### 16.5.1 解释器

解释器直接用 Go 切片：

```go
case "alloc":
    n := eval(...)
    if n < 0 || n > (1<<24) {
        return error
    }
    mem := make([]Value, int(n))
    id := new(int)
    for i := range mem {
        mem[i] = Value{K: KInt}
    }
    return Value{K: KPtr, P: &Pointer{Mem: mem, ID: id}}, nil
```

`Pointer` 保存 `Mem`、`Index` 和 `ID`。`ID` 用来判断两个指针是否指向同一个分配：

```go
func samePtr(a, b *Pointer) bool {
    if a == nil || b == nil {
        return a == nil && b == nil
    }
    return a.ID == b.ID && a.Index == b.Index
}
```

### 16.5.2 虚拟机

虚拟机的堆是一块 `[]int64` 的高地址区域：

```go
case bytecode.Alloc:
    n := v.pop()
    if n < 0 || v.heap+int(n) > StackBase {
        return 0, fmt.Errorf("out of heap memory")
    }
    addr := int64(v.heap)
    v.heap += int(n)
    v.push(addr)
```

`v.heap` 从全局变量之后开始，向上增长。内存初始为零，所以不需要显式清零。

### 16.5.3 机器码

机器码在 `_start` 里用 `mmap` 预留 64 MiB：

```asm
mov rax, 9          ; SYS_mmap
xor rdi, rdi
mov rsi, 67108864
mov rdx, 3
mov r10, 0x22
mov r8, -1
xor r9, r9
syscall
```

`__alloc` 是一个 bump allocator：

```asm
__alloc:
    mov rax, rdi
    shl rax, 3
    mov rcx, [heap_ptr]
    mov rdx, rcx
    add rdx, rax
    cmp rdx, [heap_end]
    jbe .ok
    ; 堆耗尽，退出
.ok:
    mov [heap_ptr], rdx
    mov rax, rcx
    ret
```

它只前进，不回收。对于短命的教学程序，这足够了。第 16.7 节会讨论如何加入释放。

## 16.6 栈、堆与生命周期

三种存储位置：

| 区域 | 存放什么 | 生命周期 |
|---|---|---|
| 栈 | 局部变量、参数、临时值 | 函数调用期间 |
| 堆 | `alloc` 分配的对象 | 直到程序结束（本书不释放） |
| 数据段 | 全局变量、字符串 | 整个程序 |

```c
func make(): ptr {
    var x: int = 7;
    return &x;      // 危险：x 在函数返回后失效
}
```

`make` 返回后，`x` 的栈槽位会被下一次调用复用。返回的指针变成**悬空指针**（dangling pointer）。Cub 不检查这种情况，行为是未定义的。

工业语言会用逃逸分析把 `x` 分配到堆上，或者用所有权/借用检查禁止返回局部变量的地址。Cub 保持简单：编译器不阻止你写出危险代码，但书里会明确指出。

### 16.6.1 指针作为参数

```c
func set(p: ptr, v: int): int {
    *p = v;
    return 0;
}

func main(): int {
    var x: int = 0;
    set(&x, 42);
    return x;
}
```

`&x` 指向 `main` 的栈帧。`set` 执行期间，`main` 的帧仍然存在，所以指针有效。这是最常见的指针用法。

### 16.6.2 指针作为返回值

```c
func bad(): ptr {
    var x: int = 1;
    return &x;      // 悬空
}
```

如果一定要返回，应该 `alloc`：

```c
func good(): ptr {
    var p: ptr = alloc(1);
    *p = 1;
    return p;
}
```

堆上的单元在函数返回后仍然有效（本书不释放）。

## 16.7 没有垃圾回收

`alloc` 只分配，不释放。程序运行越久，堆越大。对于本书的示例，64 MiB 足够；对于真实程序，需要：

- **引用计数**：每个对象记录有多少指针指向它，归零时释放；
- **标记-清除**：从根（全局变量、栈）出发标记可达对象，回收不可达对象；
- **分代收集**：把对象按年龄分代，减少扫描成本。

实现 GC 需要知道：

- 哪些内存字是指针（类型信息）；
- 栈上的哪些槽位是活跃的；
- 何时可以安全地暂停程序。

这些都需要编译器在生成代码时保留额外的元数据。这是另一个完整的话题。

## 16.8 边界检查

Cub 的指针没有边界信息。`alloc(5)` 返回的指针，编译器不知道它指向 5 个单元；`p[10]` 会读写越界内存，行为未定义。

解释器做了边界检查，因为 `Pointer` 保存了 `Mem` 和 `Index`：

```go
func ptrAdd(v Value, n int64, p ast.Pos) (*Pointer, error) {
    idx := int64(v.P.Index) + n
    if idx < 0 || idx >= int64(len(v.P.Mem)) {
        return nil, fmt.Errorf("%d:%d: pointer out of bounds", p.Line, p.Col)
    }
    return &Pointer{Mem: v.P.Mem, Index: int(idx), ID: v.P.ID}, nil
}
```

虚拟机和机器码没有边界信息，只检查地址是否落在整个内存范围内（虚拟机）或依赖硬件（机器码）。

如果要实现安全的指针，需要**胖指针**：

```text
ptr = { base, length, offset }
```

每次下标访问都检查 `0 <= offset < length`。代价是：

- 指针占 3 个机器字；
- 每次访问多几条指令；
- 需要传递长度。

Rust 的切片、Go 的切片都是类似的设计。Cub 选择“裸指针”，把安全问题留给程序员。

## 16.9 一个完整的指针程序

```c
var g: int = 7;
var p: ptr = null;

func add(a: int, b: int): int {
    return a + b;
}

func main(): int {
    var x: int = 42;
    var q: ptr = &x;
    print_int(*q);       // 42
    println();

    *q = *q + 1;
    print_int(x);        // 43
    println();

    var arr: ptr = alloc(5);
    var i: int = 0;
    while i < 5 {
        arr[i] = i * i;
        i = i + 1;
    }
    print_int(arr[3]);   // 9
    println();

    p = arr;
    print_int(p[4]);     // 16
    println();

    print_int(add(g, 35)); // 42
    println();
    return 0;
}
```

三种执行方式输出一致：

```text
42
43
9
16
42
```

这个程序覆盖了：

- 取局部变量地址；
- 通过指针读写；
- 堆分配；
- 下标访问；
- 全局指针；
- 指针作为函数参数（`add` 没有用指针，但 `set` 例子有）；
- 全局变量与局部变量同名解析。

## 16.10 常见错误

**错误一：`p + 1` 在机器码里只加了 1 字节。**
必须用 `PTR_ADD`，后端乘以 8。虚拟机里碰巧正确，会掩盖这个 bug。

**错误二：`null` 和合法地址冲突。**
虚拟机必须保留地址 0。机器码的 `mmap` 地址非 0，解释器的 `nil` 也非 0。

**错误三：返回局部变量地址。**
函数返回后栈帧失效，指针悬空。用 `alloc` 或把变量放到调用者的帧里。

**错误四：越界访问。**
Cub 不检查。`alloc(5)` 后访问 `p[5]` 是未定义行为，可能读到相邻分配，也可能段错误。

**错误五：误以为 `alloc` 会清零已释放的内存。**
本书不释放，所以内存一直是零。如果将来加入 `free` 和复用，必须在 `alloc` 时显式清零，否则会泄漏旧数据。

## 16.11 练习

1. 给 Cub 增加 `free(p)`。你需要记录每个分配的起始地址和大小；简单版本可以用一个链表。
2. 实现边界检查：让 `alloc` 返回“基址 + 长度”的胖指针，所有下标访问都检查。
3. 增加 `ptr` 到 `int` 的显式转换 `ptrtoint(p)` 和 `inttoptr(n)`，用于调试地址。
4. 实现一个简单的逃逸分析：如果函数返回 `&x`，把 `x` 分配到堆上，避免悬空。
5. 给 `alloc` 增加对齐参数，支持 16 字节对齐的对象。
6. 思考：如果要支持结构体，指针算术的“元素大小”就不再固定为 8。类型系统、字节码和机器码各需要改什么？

## 16.12 结语

到这里，你已经走完了从源代码到机器码的完整路径：

```text
字符 → token → AST → 带注解的 AST → 字节码 → x86-64 指令 → ELF → 进程
```

你写过一个解释器、一台虚拟机、一个汇编器、一个代码生成器和一个 ELF 构造器。更重要的是，你现在能回答这些问题：

- 变量到底存在哪里？
- 函数调用为什么能返回？
- 指针加一为什么有时加 1、有时加 8？
- `if` 和 `while` 在机器层面是什么？
- 一个可执行文件凭什么能被内核加载？

编译器不再是一个黑盒。它是一条你可以随时走进去、拆开、修改的流水线。

接下来，你可以选择：

- 给语言加数组、结构体、字符串；
- 实现寄存器分配，让生成的代码更快；
- 加入优化：常量折叠、死代码消除、内联；
- 支持 ARM64，看看同样的字节码如何映射到另一套指令；
- 或者，写一个自己的语言。

无论选哪条路，你已经有了一张地图。
