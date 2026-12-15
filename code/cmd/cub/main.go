package main

import (
	"fmt"
	"os"

	"cub/asmtext"
	"cub/ast"
	"cub/bytecode"
	"cub/interp"
	"cub/ir"
	"cub/loader"
	"cub/regalloc"
	"cub/sema"
	"cub/vm"
	"cub/x64"
)

func usage() {
	fmt.Fprintf(os.Stderr, `Cub compiler

usage:
  cub run   <file.cub>          run with the tree-walking interpreter
  cub vm    <file.cub>          run with the bytecode virtual machine
  cub build <file.cub> [-o x]   build a Linux x86-64 ELF executable (stack backend)
  cub asm   <file.cub>          print register-allocated x86-64 assembly
  cub regbuild <file.cub> [-o x] [-direct]
                                build via register allocation (text asm, or direct memory mode)
  cub ir    <file.cub>          print IR before and after optimization
  cub bc    <file.cub>          print optimized bytecode
  cub help
`)
}

func main() {
	if len(os.Args) < 3 {
		usage()
		os.Exit(2)
	}
	cmd, path := os.Args[1], os.Args[2]
	prog, err := loader.Load(path)
	if err != nil {
		die(err)
	}
	if err := sema.Check(prog); err != nil {
		die(err)
	}

	switch cmd {
	case "run":
		code, err := interp.Run(prog)
		if err != nil {
			die(err)
		}
		if code != 0 {
			os.Exit(code)
		}
	case "vm":
		bc, err := buildBytecode(prog)
		if err != nil {
			die(err)
		}
		code, err := vm.Run(bc)
		if err != nil {
			die(err)
		}
		if code != 0 {
			os.Exit(code)
		}
	case "build":
		out := "a.out"
		if len(os.Args) >= 5 && os.Args[3] == "-o" {
			out = os.Args[4]
		}
		bc, err := buildBytecode(prog)
		if err != nil {
			die(err)
		}
		img, err := x64.BuildELF(bc)
		if err != nil {
			die(err)
		}
		if err := os.WriteFile(out, img, 0o755); err != nil {
			die(err)
		}
		fmt.Printf("wrote %s (%d bytes)\n", out, len(img))
	case "asm":
		text, err := regAsm(prog)
		if err != nil {
			die(err)
		}
		fmt.Print(text)
	case "regbuild":
		out := "a.out"
		direct := false
		for i := 3; i < len(os.Args); i++ {
			switch os.Args[i] {
			case "-o":
				if i+1 >= len(os.Args) {
					usage()
					os.Exit(2)
				}
				out = os.Args[i+1]
				i++
			case "-direct":
				direct = true
			default:
				usage()
				os.Exit(2)
			}
		}
		var a *x64.Assembler
		if direct {
			irp, allocs, err := regIR(prog)
			if err != nil {
				die(err)
			}
			a, err = x64.GenerateRegAssembler(irp, allocs)
			if err != nil {
				die(err)
			}
		} else {
			text, err := regAsm(prog)
			if err != nil {
				die(err)
			}
			a, err = asmtext.Assemble(text)
			if err != nil {
				die(err)
			}
		}
		img, err := x64.LinkELF(a, "_start")
		if err != nil {
			die(err)
		}
		if err := os.WriteFile(out, img, 0o755); err != nil {
			die(err)
		}
		if direct {
			fmt.Printf("wrote %s (%d bytes, direct mode)\n", out, len(img))
		} else {
			fmt.Printf("wrote %s (%d bytes)\n", out, len(img))
		}
	case "ir":
		irp, err := ir.Compile(prog)
		if err != nil {
			die(err)
		}
		fmt.Println("== IR (unoptimized) ==")
		fmt.Print(ir.Dump(irp))
		st := ir.Optimize(irp)
		fmt.Println("== IR (optimized) ==")
		fmt.Print(ir.Dump(irp))
		fmt.Println(ir.DumpStats(st))
	case "bc":
		bc, err := buildBytecode(prog)
		if err != nil {
			die(err)
		}
		Dump(bc)
	default:
		usage()
		os.Exit(2)
	}
}

func regIR(prog *ast.Program) (*ir.Program, []*regalloc.Result, error) {
	irp, err := ir.Compile(prog)
	if err != nil {
		return nil, nil, err
	}
	ir.Optimize(irp)
	return irp, regalloc.AllocateProgram(irp), nil
}

func regAsm(prog *ast.Program) (string, error) {
	irp, allocs, err := regIR(prog)
	if err != nil {
		return "", err
	}
	return x64.GenerateRegAsm(irp, allocs)
}

func buildBytecode(prog *ast.Program) (*bytecode.Program, error) {
	irp, err := ir.Compile(prog)
	if err != nil {
		return nil, err
	}
	ir.Optimize(irp)
	return bytecode.CompileIR(irp)
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func Dump(p *bytecode.Program) {
	for i, f := range p.Funcs {
		fmt.Printf("func %d %s (args=%d locals=%d) @%d\n", i, f.Name, f.NArgs, f.NLocals, f.Start)
	}
	for pc, in := range p.Code {
		fmt.Printf("%4d  %-14s %d %d\n", pc, in.Op, in.A, in.B)
	}
}
