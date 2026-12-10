package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"sort"
	"strings"
)

// pkgCache loads each package once.
type pkgCache struct {
	tags string
	m    map[string]pkgEntry
}

type pkgEntry struct {
	pkg *goPackage
	err error
}

func (c *pkgCache) load(g *genFile, extraTags string) (*goPackage, error) {
	tags := c.tags
	if extraTags != "" {
		if tags != "" {
			tags += ","
		}
		tags += strings.ReplaceAll(extraTags, " ", ",")
	}
	dir := filepath.Dir(g.Abs)
	key := dir + "\x00" + tags
	if e, ok := c.m[key]; ok {
		return e.pkg, e.err
	}
	pkg, err := loadPackage(dir, tags)
	c.m[key] = pkgEntry{pkg, err}
	return pkg, err
}

// reportBuildErrors refuses a package that doesn't type-check, wherever
// the error is. An error inside the generated file usually means it is out
// of date, but the same error comes from a source file that is cut off or
// half edited, and genstale can't tell those apart, so it gives no result
// and quotes the error. It returns false when the file can't be checked.
func (p *goPackage) reportBuildErrors(g *genFile, res *fileResult) bool {
	if errs := p.errorsOutside(g.Abs); len(errs) > 0 {
		res.unchecked(fmt.Sprintf("the package doesn't compile: %s", shortTypeError(p, errs[0])))
		return false
	}
	if errs := p.errorsIn(g.Abs); len(errs) > 0 {
		more := ""
		if len(errs) > 1 {
			more = fmt.Sprintf(" (and %d more)", len(errs)-1)
		}
		res.unchecked(fmt.Sprintf("the package doesn't compile with this generated file: %s%s. It is out of date, or a source file is broken; fix the build, then run genstale again", shortTypeError(p, errs[0]), more))
		return false
	}
	return true
}

func shortTypeError(p *goPackage, e types.Error) string {
	pos := p.Fset.Position(e.Pos)
	return fmt.Sprintf("%s:%d: %s", rel(pos.Filename), pos.Line, e.Msg)
}

// checkDeepCopy compares the DeepCopyInto methods written by controller-gen
// or deepcopy-gen with the struct types they copy. A field that holds a
// pointer, slice, map or interface, directly or inside a struct, must be
// copied explicitly; DeepCopyInto starts with *out = *in, so a missing one
// is shared between the copy and the original.
func checkDeepCopy(g *genFile, pkgs *pkgCache, res *fileResult) {
	pkg, err := pkgs.load(g, "")
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	res.Source = "package " + pkg.Name + " in " + rel(pkg.Dir)
	f := pkg.file(g.Abs)
	if f == nil {
		res.unchecked("the go command doesn't build this file with these tags; pass -tags")
		return
	}
	if !pkg.reportBuildErrors(g, res) {
		return
	}
	memo := map[types.Type]bool{}
	n := 0
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "DeepCopyInto" || fd.Recv == nil || len(fd.Recv.List) != 1 || fd.Body == nil {
			continue
		}
		recvName := ""
		if len(fd.Recv.List[0].Names) == 1 {
			recvName = fd.Recv.List[0].Names[0].Name
		}
		obj := pkg.Info.Defs[fd.Name]
		if obj == nil {
			continue
		}
		sig := obj.Type().(*types.Signature)
		recv := sig.Recv().Type()
		if ptr, ok := recv.(*types.Pointer); ok {
			recv = ptr.Elem()
		}
		named, ok := recv.(*types.Named)
		if !ok {
			continue
		}
		n++
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			continue // slice and map types are copied as a whole
		}
		used := selectedFields(fd.Body, recvName)
		var missing []string
		for i := 0; i < st.NumFields(); i++ {
			field := st.Field(i)
			if field.Name() == "_" || !holdsReference(field.Type(), memo) {
				continue
			}
			if !used[field.Name()] {
				missing = append(missing, fmt.Sprintf("%s (%s)", field.Name(), types.TypeString(field.Type(), types.RelativeTo(pkg.Types))))
			}
		}
		sort.Strings(missing)
		for _, m := range missing {
			res.stale(fmt.Sprintf("%s.DeepCopyInto doesn't copy field %s, so a copy shares it with the original", named.Obj().Name(), m))
		}
	}
	if n == 0 {
		res.unchecked("it has no DeepCopyInto method")
	}
}

// selectedFields returns the names selected from the receiver in body,
// such as Spec in in.Spec.DeepCopyInto(&out.Spec).
func selectedFields(body *ast.BlockStmt, recv string) map[string]bool {
	used := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		se, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x := se.X
		if p, ok := x.(*ast.ParenExpr); ok {
			x = p.X
		}
		if st, ok := x.(*ast.StarExpr); ok {
			x = st.X
		}
		if id, ok := x.(*ast.Ident); ok && id.Name == recv {
			used[se.Sel.Name] = true
		}
		return true
	})
	return used
}

// holdsReference reports whether copying a value of type t by assignment
// shares memory with the original.
func holdsReference(t types.Type, memo map[types.Type]bool) bool {
	if v, ok := memo[t]; ok {
		return v
	}
	memo[t] = false // cycles only go through pointers, which return true
	var r bool
	switch u := t.Underlying().(type) {
	case *types.Basic:
		r = false
	case *types.Pointer, *types.Slice, *types.Map, *types.Interface, *types.Chan, *types.Signature:
		r = true
	case *types.Array:
		r = holdsReference(u.Elem(), memo)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if holdsReference(u.Field(i).Type(), memo) {
				r = true
				break
			}
		}
	}
	memo[t] = r
	return r
}
