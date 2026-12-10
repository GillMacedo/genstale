package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// goPackage is one package type-checked from source, with its imports read
// from the export data the go command builds. Errors are kept per file, so a
// generated file that no longer compiles can be told apart from a broken
// package.
type goPackage struct {
	Dir    string
	Name   string
	Fset   *token.FileSet
	Files  []*ast.File
	Paths  []string // absolute path of each file in Files
	Types  *types.Package
	Info   *types.Info
	Errors []types.Error
}

type listedPackage struct {
	Dir        string
	ImportPath string
	Name       string
	Export     string
	GoFiles    []string
	CgoFiles   []string
	ImportMap  map[string]string
	Standard   bool
	DepOnly    bool
	Error      *struct{ Err string }
	DepsErrors []*struct{ Err string }
}

// loadPackage runs `go list -export -deps` in dir and type-checks the
// package there from source. tags are passed to the go command as -tags.
func loadPackage(dir string, tags string) (*goPackage, error) {
	args := []string{"list", "-e", "-json", "-export", "-deps"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, ".")
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("go list failed: %s", firstLines(msg, 3))
	}
	dec := json.NewDecoder(&stdout)
	exports := map[string]string{}
	var target *listedPackage
	for {
		var p listedPackage
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list output: %v", err)
		}
		if p.Export != "" {
			exports[p.ImportPath] = p.Export
		}
		if !p.DepOnly {
			pp := p
			target = &pp
		}
	}
	if target == nil {
		return nil, errors.New("go list found no package")
	}
	if target.Error != nil && len(target.GoFiles) == 0 {
		return nil, fmt.Errorf("go list: %s", firstLines(target.Error.Err, 3))
	}
	if len(target.CgoFiles) > 0 {
		return nil, errors.New("the package uses cgo, which genstale doesn't type-check yet")
	}
	if len(target.DepsErrors) > 0 {
		return nil, fmt.Errorf("a dependency doesn't build: %s", firstLines(target.DepsErrors[0].Err, 3))
	}

	fset := token.NewFileSet()
	pkg := &goPackage{Dir: target.Dir, Name: target.Name, Fset: fset}
	for _, name := range target.GoFiles {
		path := filepath.Join(target.Dir, name)
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("can't parse %s: %v", name, err)
		}
		pkg.Files = append(pkg.Files, f)
		pkg.Paths = append(pkg.Paths, path)
	}
	lookup := func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	}
	gc := importer.ForCompiler(fset, "gc", lookup)
	conf := types.Config{
		Importer: importerFunc(func(path string) (*types.Package, error) {
			if mapped, ok := target.ImportMap[path]; ok {
				path = mapped
			}
			return gc.Import(path)
		}),
		Error: func(err error) {
			if te, ok := err.(types.Error); ok {
				pkg.Errors = append(pkg.Errors, te)
			}
		},
	}
	pkg.Info = &types.Info{
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
		Types: map[ast.Expr]types.TypeAndValue{},
	}
	pkg.Types, _ = conf.Check(target.ImportPath, fset, pkg.Files, pkg.Info)
	return pkg, nil
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

// errorsOutside returns the type errors in files other than path.
func (p *goPackage) errorsOutside(path string) []types.Error {
	var out []types.Error
	for _, e := range p.Errors {
		if p.Fset.Position(e.Pos).Filename != path {
			out = append(out, e)
		}
	}
	return out
}

// errorsIn returns the type errors in the file at path.
func (p *goPackage) errorsIn(path string) []types.Error {
	var out []types.Error
	for _, e := range p.Errors {
		if p.Fset.Position(e.Pos).Filename == path {
			out = append(out, e)
		}
	}
	return out
}

func (p *goPackage) file(path string) *ast.File {
	for i, f := range p.Files {
		if p.Paths[i] == path {
			return f
		}
	}
	return nil
}

func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "...")
	}
	return strings.Join(lines, " / ")
}
