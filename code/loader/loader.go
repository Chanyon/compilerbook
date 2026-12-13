// Package loader builds a multi-file program from a directory-based module
// tree.
//
// The directory name is the module name. Every .cub file in that directory
// must begin with:
//
//	module <dirname>;
//
// Imports are resolved relative to the project root, which is the parent of
// the entry module's directory.
package loader

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"cub/ast"
	"cub/parser"
)

const legacyModule = "__main__"

type loader struct {
	root    string
	modules map[string]*ast.ModuleInfo
	state   map[string]int // 0 unvisited, 1 visiting, 2 done
	stack   []string
	order   []*ast.ModuleInfo
}

// Load parses the entry file and every module reachable from it.
// A file without a module directive is treated as a single-file legacy
// program, so the examples from earlier chapters keep working.
func Load(path string) (*ast.Program, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	entry, err := parser.Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if entry.ModuleName == "" {
		if len(entry.Imports) != 0 {
			return nil, fmt.Errorf("%s: import requires a module declaration", path)
		}
		return legacyProgram(entry, abs), nil
	}

	dir := filepath.Dir(abs)
	if filepath.Base(dir) != entry.ModuleName {
		return nil, fmt.Errorf("%s: module %q must live in a directory named %q",
			path, entry.ModuleName, entry.ModuleName)
	}
	l := &loader{
		root:    filepath.Dir(dir),
		modules: map[string]*ast.ModuleInfo{},
		state:   map[string]int{},
	}
	if err := l.load(entry.ModuleName); err != nil {
		return nil, err
	}

	p := &ast.Program{
		Root:         entry.ModuleName,
		Modules:      l.order,
		ModuleByName: l.modules,
	}
	for _, m := range l.order {
		p.Globals = append(p.Globals, m.Globals...)
		p.Funcs = append(p.Funcs, m.Funcs...)
	}
	return p, nil
}

func legacyProgram(p *ast.Program, abs string) *ast.Program {
	m := &ast.ModuleInfo{Name: legacyModule, Files: []string{abs}}
	for _, g := range p.Globals {
		g.Module = legacyModule
		m.Globals = append(m.Globals, g)
	}
	for _, f := range p.Funcs {
		f.Module = legacyModule
		m.Funcs = append(m.Funcs, f)
	}
	p.Root = legacyModule
	p.Modules = []*ast.ModuleInfo{m}
	p.ModuleByName = map[string]*ast.ModuleInfo{legacyModule: m}
	return p
}

func (l *loader) load(name string) error {
	switch l.state[name] {
	case 1:
		return fmt.Errorf("import cycle: %s -> %s", strings.Join(l.stack, " -> "), name)
	case 2:
		return nil
	}
	l.state[name] = 1
	l.stack = append(l.stack, name)
	defer func() {
		l.stack = l.stack[:len(l.stack)-1]
	}()

	dir := filepath.Join(l.root, name)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("module %q: %w", name, err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".cub") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return fmt.Errorf("module %q: no .cub files in %s", name, dir)
	}

	m := &ast.ModuleInfo{Name: name, Dir: dir, Files: files}
	importSet := map[string]bool{}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fp, err := parser.Parse(string(src))
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		if fp.ModuleName == "" {
			return fmt.Errorf("%s: missing module directive (expected module %s;)", file, name)
		}
		if fp.ModuleName != name {
			return fmt.Errorf("%s: declares module %q, but the directory is %q",
				file, fp.ModuleName, name)
		}
		for _, imp := range fp.Imports {
			importSet[imp] = true
		}
		for _, g := range fp.Globals {
			g.Module = name
			g.IsGlobal = true
			m.Globals = append(m.Globals, g)
		}
		for _, f := range fp.Funcs {
			f.Module = name
			m.Funcs = append(m.Funcs, f)
		}
	}
	if importSet[name] {
		return fmt.Errorf("module %q imports itself", name)
	}
	for imp := range importSet {
		m.Imports = append(m.Imports, imp)
	}
	sort.Strings(m.Imports)
	l.modules[name] = m
	for _, imp := range m.Imports {
		if err := l.load(imp); err != nil {
			return err
		}
	}
	l.state[name] = 2
	l.order = append(l.order, m)
	return nil
}
