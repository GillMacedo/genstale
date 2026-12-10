package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"
)

// stringerArgs is what the header line says stringer was run with.
type stringerArgs struct {
	Types       []string
	TrimPrefix  string
	LineComment bool
	Tags        string
}

// parseStringerHeader reads `stringer -type=Pill,Color -linecomment` from
// the generator text.
func parseStringerHeader(gen string) (stringerArgs, error) {
	var a stringerArgs
	fields := strings.Fields(strings.Trim(gen, `"`))
	if len(fields) == 0 || fields[0] != "stringer" {
		return a, fmt.Errorf("unexpected header %q", gen)
	}
	for i := 1; i < len(fields); i++ {
		f := fields[i]
		if !strings.HasPrefix(f, "-") {
			continue // a directory or file list
		}
		f = strings.TrimLeft(f, "-")
		name, val, hasVal := strings.Cut(f, "=")
		needVal := func() (string, error) {
			if hasVal {
				return val, nil
			}
			if i+1 < len(fields) {
				i++
				return fields[i], nil
			}
			return "", fmt.Errorf("-%s has no value in the header", name)
		}
		var err error
		switch name {
		case "type":
			var v string
			v, err = needVal()
			a.Types = append(a.Types, strings.Split(v, ",")...)
		case "trimprefix":
			a.TrimPrefix, err = needVal()
		case "linecomment":
			a.LineComment = !hasVal || val == "true"
		case "tags":
			a.Tags, err = needVal()
		case "output":
			_, err = needVal()
		default:
			return a, fmt.Errorf("the header uses -%s, which genstale doesn't know", name)
		}
		if err != nil {
			return a, err
		}
	}
	if len(a.Types) == 0 {
		return a, fmt.Errorf("the header has no -type")
	}
	return a, nil
}

type strValue struct {
	name  string // constant name
	str   string // printed name
	value uint64
	repr  string // value as go/constant prints it
	sign  bool
}

// stringerValues finds the constants stringer would use for typeName, with
// stringer's own rule: a const spec counts when it names the type, or
// converts to it, directly or carried down from the spec above.
func stringerValues(pkg *goPackage, typeName string, args stringerArgs) ([]strValue, error) {
	var values []strValue
	var err error
	for _, f := range pkg.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			decl, ok := n.(*ast.GenDecl)
			if !ok || decl.Tok != token.CONST {
				return true
			}
			typ := ""
			for _, spec := range decl.Specs {
				vs := spec.(*ast.ValueSpec)
				if vs.Type == nil && len(vs.Values) > 0 {
					typ = ""
					if ce, ok := vs.Values[0].(*ast.CallExpr); ok {
						if id, ok := ce.Fun.(*ast.Ident); ok {
							typ = id.Name
						}
					}
				}
				if vs.Type != nil {
					id, ok := vs.Type.(*ast.Ident)
					if !ok {
						continue
					}
					typ = id.Name
				}
				if typ != typeName {
					continue
				}
				for _, name := range vs.Names {
					if name.Name == "_" {
						continue
					}
					obj, ok := pkg.Info.Defs[name].(*types.Const)
					if !ok || obj == nil {
						err = fmt.Errorf("no value for constant %s", name.Name)
						continue
					}
					basic, ok := obj.Type().Underlying().(*types.Basic)
					if !ok || basic.Info()&types.IsInteger == 0 {
						err = fmt.Errorf("%s is not an integer type", typeName)
						continue
					}
					val := obj.Val()
					if val.Kind() != constant.Int {
						err = fmt.Errorf("the value of %s is unknown (%s)", name.Name, val)
						continue
					}
					i64, isInt := constant.Int64Val(val)
					u64, isUint := constant.Uint64Val(val)
					if !isInt && !isUint {
						err = fmt.Errorf("the value of %s doesn't fit in 64 bits", name.Name)
						continue
					}
					if !isUint {
						u64 = uint64(i64)
					}
					v := strValue{name: name.Name, value: u64, repr: val.String(), sign: basic.Info()&types.IsUnsigned == 0}
					if c := vs.Comment; args.LineComment && c != nil && len(c.List) == 1 {
						v.str = strings.TrimSpace(c.Text())
					} else {
						v.str = strings.TrimPrefix(v.name, args.TrimPrefix)
					}
					values = append(values, v)
				}
			}
			return false
		})
	}
	return values, err
}

// stringerNames returns the printed names in the order stringer stores
// them: sorted by value, first name kept for each value.
func stringerNames(values []strValue) string {
	vs := append([]strValue(nil), values...)
	sort.SliceStable(vs, func(i, j int) bool {
		if vs[i].sign {
			return int64(vs[i].value) < int64(vs[j].value)
		}
		return vs[i].value < vs[j].value
	})
	var b strings.Builder
	for i, v := range vs {
		if i > 0 && v.value == vs[i-1].value {
			continue
		}
		b.WriteString(v.str)
	}
	return b.String()
}

// generatedStringer is what a stringer output file holds for one type.
type generatedStringer struct {
	checks []struct{ name, repr string } // the _ = x[Name - Value] lines
	names  string                        // _T_name, or _T_name_0 + _T_name_1 ...
	found  bool
}

// readStringerFile reads the check function and the name tables for each
// type. The k-th func _() belongs to the k-th type that has a name table.
func readStringerFile(f *ast.File, typeNames []string) (map[string]*generatedStringer, error) {
	out := map[string]*generatedStringer{}
	type part struct {
		idx int
		s   string
	}
	parts := map[string][]part{}
	var present []string
	for _, t := range typeNames {
		out[t] = &generatedStringer{}
	}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				for _, t := range typeNames {
					prefix := "_" + t + "_name"
					if !strings.HasPrefix(id.Name, prefix) || i >= len(vs.Values) {
						continue
					}
					rest := strings.TrimPrefix(id.Name, prefix)
					idx := 0
					if rest != "" {
						n, err := strconv.Atoi(strings.TrimPrefix(rest, "_"))
						if err != nil || !strings.HasPrefix(rest, "_") {
							continue
						}
						idx = n
					}
					s, err := evalBytes(vs.Values[i])
					if err != nil {
						return nil, fmt.Errorf("can't read %s: %v", id.Name, err)
					}
					if len(parts[t]) == 0 {
						present = append(present, t)
					}
					parts[t] = append(parts[t], part{idx, string(s)})
				}
			}
		}
	}
	for t, ps := range parts {
		sort.Slice(ps, func(i, j int) bool { return ps[i].idx < ps[j].idx })
		var b strings.Builder
		for _, p := range ps {
			b.WriteString(p.s)
		}
		out[t].names = b.String()
		out[t].found = true
	}
	// Order the present types as the header lists them.
	var ordered []string
	for _, t := range typeNames {
		if out[t].found {
			ordered = append(ordered, t)
		}
	}
	k := 0
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "_" || fd.Recv != nil || fd.Body == nil {
			continue
		}
		if k >= len(ordered) {
			return nil, fmt.Errorf("it has more check functions than types")
		}
		g := out[ordered[k]]
		k++
		for _, st := range fd.Body.List {
			as, ok := st.(*ast.AssignStmt)
			if !ok || len(as.Rhs) != 1 {
				continue
			}
			ix, ok := as.Rhs[0].(*ast.IndexExpr)
			if !ok {
				continue
			}
			be, ok := ix.Index.(*ast.BinaryExpr)
			if !ok || be.Op != token.SUB {
				continue
			}
			id, ok := be.X.(*ast.Ident)
			if !ok {
				continue
			}
			g.checks = append(g.checks, struct{ name, repr string }{id.Name, exprString(be.Y)})
		}
	}
	return out, nil
}

func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Value
	case *ast.UnaryExpr:
		return e.Op.String() + exprString(e.X)
	case *ast.ParenExpr:
		return exprString(e.X)
	}
	return "?"
}

// checkStringer compares a stringer output file with the constants in its
// package.
func checkStringer(g *genFile, pkgs *pkgCache, res *fileResult) {
	args, err := parseStringerHeader(g.Generator)
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	if strings.HasSuffix(g.Path, "_test.go") {
		res.unchecked("stringer output for test files isn't supported yet")
		return
	}
	pkg, err := pkgs.load(g, args.Tags)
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
	gen, err := readStringerFile(f, args.Types)
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	any := false
	for _, t := range args.Types {
		gs := gen[t]
		if !gs.found {
			continue // stringer writes types from other packages elsewhere
		}
		any = true
		if !hasStringMethod(f, t) {
			res.unchecked(fmt.Sprintf("it has no String method for %s, so it may be cut off", t))
			return
		}
		values, err := stringerValues(pkg, t, args)
		if err != nil {
			res.unchecked(fmt.Sprintf("type %s: %v", t, err))
			return
		}
		if len(values) == 0 {
			res.stale(fmt.Sprintf("type %s: has no constants any more", t))
			continue
		}
		listed := map[string]string{}
		for _, c := range gs.checks {
			listed[c.name] = c.repr
		}
		cur := map[string]bool{}
		for _, v := range values {
			cur[v.name] = true
			repr, ok := listed[v.name]
			switch {
			case !ok:
				res.stale(fmt.Sprintf("type %s: constant %s = %s is not in the generated code, so %s(%s).String() returns %q", t, v.name, v.repr, t, v.repr, fallbackString(t, v, values, gs)))
			case repr != v.repr:
				res.stale(fmt.Sprintf("type %s: constant %s is %s, the generated code has %s", t, v.name, v.repr, repr))
			}
		}
		for _, c := range gs.checks {
			if !cur[c.name] {
				res.stale(fmt.Sprintf("type %s: constant %s is in the generated code, not in the package", t, c.name))
			}
		}
		if len(res.Findings) == 0 && len(gs.checks) == len(values) {
			for i, v := range values {
				if gs.checks[i].name != v.name {
					res.stale(fmt.Sprintf("type %s: the constants are declared in a different order than in the generated code", t))
					break
				}
			}
		}
		if want := stringerNames(values); want != gs.names && len(res.Findings) == 0 {
			res.stale(fmt.Sprintf("type %s: the printed names changed (-linecomment or -trimprefix text): the generated code has %q, the constants give %q", t, gs.names, want))
		}
	}
	if !any {
		res.unchecked("none of the types in its header has a name table in it")
	}
}

// fallbackString is what a stale String method prints for a value it
// doesn't know: another constant's name if one with the same value was
// generated, otherwise T(value).
func fallbackString(t string, v strValue, values []strValue, gs *generatedStringer) string {
	for _, c := range gs.checks {
		if c.repr == v.repr {
			for _, o := range values {
				if o.name == c.name {
					return o.str
				}
			}
		}
	}
	return t + "(" + v.repr + ")"
}

func hasStringMethod(f *ast.File, t string) bool {
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "String" || fd.Recv == nil || len(fd.Recv.List) != 1 {
			continue
		}
		if id, ok := fd.Recv.List[0].Type.(*ast.Ident); ok && id.Name == t {
			return true
		}
	}
	return false
}
