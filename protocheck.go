package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/linker"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// protoChecker compares .pb.go files with the .proto files they came from.
type protoChecker struct {
	includes  []string                                     // -I directories, absolute
	protos    []string                                     // every .proto file found under the scanned roots, absolute
	generated map[string]*descriptorpb.FileDescriptorProto // descriptors embedded in the scanned .pb.go files, by proto name
	cache     map[string]compiled
	modules   []goModule      // Go modules found in and above the scanned roots
	goDeps    map[string]bool // directories whose Go imports were read
}

type compiled struct {
	fd      *descriptorpb.FileDescriptorProto
	path    string // the .proto file, absolute
	err     error
	missing bool // an import wasn't found
}

// Names of the variables that hold a file's descriptor, by generator:
// protoc-gen-go v1.20 and later use file_<path>_rawDesc; older protoc-gen-go
// and protoc-gen-gogo use a gzipped fileDescriptor_<hash> (or
// fileDescriptor0, fileDescriptor<N> in very old versions).
var rawDescRE = regexp.MustCompile(`^(file_\w+_rawDesc|fileDescriptor_?[0-9a-fA-F]*\w*)$`)

// embeddedDescriptor parses a generated file and returns the
// FileDescriptorProto embedded in it.
func embeddedDescriptor(g *genFile) (*descriptorpb.FileDescriptorProto, *ast.File, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, g.Path, g.Src, parser.ParseComments)
	if err != nil {
		return nil, nil, fmt.Errorf("can't parse it as Go (cut off or edited?): %v", firstLines(err.Error(), 1))
	}
	var raw []byte
	var name string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || (gd.Tok != token.VAR && gd.Tok != token.CONST) {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if !rawDescRE.MatchString(id.Name) || i >= len(vs.Values) {
					continue
				}
				b, err := evalBytes(vs.Values[i])
				if err != nil {
					return nil, f, fmt.Errorf("can't read %s: %v", id.Name, err)
				}
				if raw != nil {
					return nil, f, fmt.Errorf("it has two descriptors, %s and %s", name, id.Name)
				}
				raw, name = b, id.Name
			}
		}
	}
	if raw == nil {
		return nil, f, errors.New("it has no embedded file descriptor (file_..._rawDesc or fileDescriptor_...): it may be cut off, or made by gogo with descriptor registration turned off, which genstale can't check; use -skip for those")
	}
	if !hasInitFunc(f) {
		return nil, f, errors.New("it has no init function registering the descriptor, so it may be cut off")
	}
	if len(raw) > 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, f, fmt.Errorf("%s is not valid gzip: %v", name, err)
		}
		raw, err = io.ReadAll(zr)
		if err != nil {
			return nil, f, fmt.Errorf("%s is not valid gzip: %v", name, err)
		}
	}
	fd := &descriptorpb.FileDescriptorProto{}
	if err := proto.Unmarshal(raw, fd); err != nil {
		return nil, f, fmt.Errorf("%s is not a valid FileDescriptorProto: %v", name, err)
	}
	if fd.GetName() == "" {
		return nil, f, fmt.Errorf("%s has no file name", name)
	}
	return fd, f, nil
}

// evalBytes evaluates the constant expressions generators use for
// descriptors: string literals joined with +, []byte{...} literals, and
// conversions between the two.
func evalBytes(e ast.Expr) ([]byte, error) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return evalBytes(e.X)
	case *ast.BasicLit:
		switch e.Kind {
		case token.STRING:
			s, err := strconv.Unquote(e.Value)
			return []byte(s), err
		case token.INT:
			n, err := strconv.ParseUint(e.Value, 0, 8)
			return []byte{byte(n)}, err
		}
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			break
		}
		a, err := evalBytes(e.X)
		if err != nil {
			return nil, err
		}
		b, err := evalBytes(e.Y)
		if err != nil {
			return nil, err
		}
		return append(a, b...), nil
	case *ast.CallExpr:
		if len(e.Args) == 1 {
			return evalBytes(e.Args[0])
		}
	case *ast.CompositeLit:
		var out []byte
		for _, el := range e.Elts {
			b, err := evalBytes(el)
			if err != nil {
				return nil, err
			}
			out = append(out, b...)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unexpected expression at offset %d", e.Pos())
}

// findProtos lists the .proto files under the scanned roots and -I
// directories, with the same directory rules as findFiles.
func findProtos(roots []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			root = filepath.Dir(root)
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if path != root && (name == "node_modules" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, ".proto") {
				abs, err := filepath.Abs(path)
				if err != nil {
					return err
				}
				if !seen[abs] {
					seen[abs] = true
					out = append(out, abs)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// source finds the .proto file for a descriptor name such as
// "api/v1/user.proto". The -I directories come first. Otherwise it is the
// file under the scanned roots whose path ends in name; when several do,
// the one in genDir (the generated file's directory) wins, then the only
// one outside a vendor directory.
func (c *protoChecker) source(name, genDir string) (path, root string, err error) {
	for _, inc := range c.includes {
		p := filepath.Join(inc, filepath.FromSlash(name))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, inc, nil
		}
	}
	// Protos named by Go module path, such as
	// "github.com/moby/buildkit/session/auth/auth.proto", inside that module.
	for _, m := range c.modules {
		if p, ok := m.file(name); ok {
			return p, "", nil
		}
	}
	suffix := string(filepath.Separator) + filepath.FromSlash(name)
	var found []string
	for _, p := range c.protos {
		if strings.HasSuffix(p, suffix) {
			found = append(found, p)
		}
	}
	pick := func(p string) (string, string, error) {
		return p, strings.TrimSuffix(p, suffix), nil
	}
	switch len(found) {
	case 0:
		return "", "", fmt.Errorf("%s isn't under the scanned directories; pass its import root with -I", name)
	case 1:
		return pick(found[0])
	}
	for _, p := range found {
		if filepath.Dir(p) == genDir {
			return pick(p)
		}
	}
	var outside []string
	for _, p := range found {
		if !strings.Contains(p, string(filepath.Separator)+"vendor"+string(filepath.Separator)) {
			outside = append(outside, p)
		}
	}
	if len(outside) == 1 {
		return pick(outside[0])
	}
	return "", "", fmt.Errorf("%d files match %s (%s and %s); pass the right import root with -I", len(found), name, rel(found[0]), rel(found[1]))
}

// compile parses and links the .proto file named name. Imports are looked up
// next to it and in the -I directories, then in the descriptors embedded in
// the other scanned .pb.go files, then in protobuf's standard imports.
func (c *protoChecker) compile(name string, g *genFile) compiled {
	genDir := filepath.Dir(g.Abs)
	path, root, err := c.source(name, genDir)
	if err != nil {
		return compiled{err: err}
	}
	if r, ok := c.cache[path]; ok && !r.missing {
		return r
	}
	r := c.doCompile(name, path, root)
	if r.missing && c.readGoDeps(g) {
		r = c.doCompile(name, path, root)
	}
	c.cache[path] = r
	return r
}

// readGoDeps finds imports such as google/rpc/status.proto in the
// generated code of the Go packages a generated file imports, with go list
// and without the network. It returns true when it found new descriptors.
func (c *protoChecker) readGoDeps(g *genFile) bool {
	dir := filepath.Dir(g.Abs)
	if c.goDeps[dir] {
		return false
	}
	c.goDeps[dir] = true
	// The imports of every .pb.go file in the directory: a .proto's
	// imports may only be used by another file of the same package.
	args := []string{"list", "-e", "-find", "-f", "{{.Dir}}"}
	n := 0
	seen := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.pb.go"))
	for _, path := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			continue
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil || seen[p] || !strings.Contains(strings.SplitN(p, "/", 2)[0], ".") || strings.HasPrefix(p, "google.golang.org/protobuf/") {
				continue
			}
			seen[p] = true
			args = append(args, p)
			n++
		}
	}
	if n == 0 {
		return false
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	found := false
	for _, d := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if d == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(d, "*.pb.go"))
		for _, m := range matches {
			src, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			dg := classify(m, m, src)
			if dg == nil || (dg.Kind != kindProto && dg.Kind != kindGogo) {
				continue
			}
			if fd, _, err := embeddedDescriptor(dg); err == nil {
				if _, ok := c.generated[fd.GetName()]; !ok {
					c.generated[fd.GetName()] = fd
					found = true
				}
			}
		}
	}
	return found
}

func (c *protoChecker) doCompile(name, path, root string) compiled {
	if err := checkProtoSource(path); err != nil {
		return compiled{path: path, err: err}
	}
	var roots []string
	if root != "" {
		roots = append(roots, root)
	}
	roots = append(roots, c.includes...)
	open := func(p string) (protocompile.SearchResult, error) {
		f, err := os.Open(p)
		if err != nil {
			return protocompile.SearchResult{}, err
		}
		return protocompile.SearchResult{Source: f}, nil
	}
	resolver := protocompile.ResolverFunc(func(p string) (protocompile.SearchResult, error) {
		if p == name {
			return open(path)
		}
		for _, r := range roots {
			cand := filepath.Join(r, filepath.FromSlash(p))
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return open(cand)
			}
		}
		for _, m := range c.modules {
			if cand, ok := m.file(p); ok {
				return open(cand)
			}
		}
		if fd, ok := c.generated[p]; ok {
			return protocompile.SearchResult{Proto: proto.Clone(fd).(*descriptorpb.FileDescriptorProto)}, nil
		}
		return protocompile.SearchResult{}, fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	})
	comp := protocompile.Compiler{
		Resolver:       protocompile.WithStandardImports(resolver),
		SourceInfoMode: protocompile.SourceInfoNone,
	}
	files, err := comp.Compile(context.Background(), name)
	if err != nil {
		return compiled{path: path, err: fmt.Errorf("can't compile %s: %s", rel(path), firstLines(err.Error(), 2)), missing: errors.Is(err, fs.ErrNotExist)}
	}
	res, ok := files[0].(linker.Result)
	if !ok {
		return compiled{path: path, err: fmt.Errorf("can't compile %s: no descriptor", rel(path))}
	}
	return compiled{fd: proto.Clone(res.FileDescriptorProto()).(*descriptorpb.FileDescriptorProto), path: path}
}

// checkProto compares one .pb.go file with its source.
func (c *protoChecker) checkProto(g *genFile, fd *descriptorpb.FileDescriptorProto, res *fileResult) {
	src := c.compile(fd.GetName(), g)
	if src.err != nil {
		res.unchecked(src.err.Error())
		return
	}
	res.Source = rel(src.path)
	a, err := uniform(src.fd)
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	b, err := uniform(fd)
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	normalizeFile(a)
	normalizeFile(b)
	ignoreFileOptions(a, b)
	if bufManaged(src.path) || bufManaged(g.Abs) {
		// buf's managed mode sets go_package while generating, even over an
		// explicit option in the .proto.
		for _, fd := range []*descriptorpb.FileDescriptorProto{a, b} {
			if fd.Options != nil {
				fd.Options.GoPackage = nil
			}
		}
		ignoreFileOptions(a, b)
	}
	if g.Kind == kindGogo && !hasDependency(a, gogoProto) {
		// Kubernetes' go-to-protobuf compiles a copy of the .proto with
		// gogoproto options added and commits the copy without them, and
		// gogo's vanity plugins (protoc-gen-gogofast and others) set
		// gogoproto options while generating. Compare the rest.
		stripGogo(b)
	}
	for _, d := range diffDescriptors(a, b) {
		res.stale(d.format(filepath.Base(src.path)))
	}
}

// uniform re-encodes a descriptor with no extension types known, so custom
// options are unknown fields on both sides, however they were built.
func uniform(fd *descriptorpb.FileDescriptorProto) (*descriptorpb.FileDescriptorProto, error) {
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(fd)
	if err != nil {
		return nil, fmt.Errorf("can't encode the descriptor: %v", err)
	}
	out := &descriptorpb.FileDescriptorProto{}
	if err := (proto.UnmarshalOptions{Resolver: &protoregistry.Types{}}).Unmarshal(b, out); err != nil {
		return nil, fmt.Errorf("can't decode the descriptor: %v", err)
	}
	return out, nil
}

// ignoreFileOptions clears file options that only other languages' code
// generators read. buf's managed mode sets them while generating, so they
// differ from the .proto, and protoc-gen-go output doesn't depend on them
// beyond the copy of the descriptor. go_package is cleared on the generated
// side when the .proto doesn't set it, because managed mode or M flags
// supply it then.
func ignoreFileOptions(src, gen *descriptorpb.FileDescriptorProto) {
	for _, fd := range []*descriptorpb.FileDescriptorProto{src, gen} {
		o := fd.Options
		if o == nil {
			continue
		}
		o.JavaPackage, o.JavaOuterClassname, o.JavaMultipleFiles = nil, nil, nil
		o.JavaGenerateEqualsAndHash, o.JavaStringCheckUtf8 = nil, nil
		o.CsharpNamespace, o.ObjcClassPrefix, o.RubyPackage, o.SwiftPrefix = nil, nil, nil, nil
		o.PhpNamespace, o.PhpMetadataNamespace, o.PhpClassPrefix = nil, nil, nil
		o.CcEnableArenas, o.OptimizeFor = nil, nil
		o.CcGenericServices, o.JavaGenericServices, o.PyGenericServices = nil, nil, nil
	}
	if (src.Options == nil || src.Options.GoPackage == nil) && gen.Options != nil {
		gen.Options.GoPackage = nil
	}
	for _, fd := range []*descriptorpb.FileDescriptorProto{src, gen} {
		if fd.Options != nil && isEmpty(fd.Options.ProtoReflect()) && len(fd.Options.ProtoReflect().GetUnknown()) == 0 {
			fd.Options = nil
		}
	}
}

// normalizeFile clears what protoc-gen-go leaves out of the embedded
// descriptor, or what protoc fills in, so equal sources compare equal.
func normalizeFile(fd *descriptorpb.FileDescriptorProto) {
	fd.SourceCodeInfo = nil
	if fd.GetSyntax() == "proto2" {
		fd.Syntax = nil
	}
	for _, m := range fd.MessageType {
		normalizeMessage(m)
	}
	for _, f := range fd.Extension {
		normalizeField(f)
	}
}

func normalizeMessage(m *descriptorpb.DescriptorProto) {
	for _, f := range m.Field {
		normalizeField(f)
	}
	for _, f := range m.Extension {
		normalizeField(f)
	}
	for _, n := range m.NestedType {
		normalizeMessage(n)
	}
}

func normalizeField(f *descriptorpb.FieldDescriptorProto) {
	if f.JsonName == nil {
		f.JsonName = proto.String(defaultJSONName(f.GetName()))
	}
}

// defaultJSONName is protoc's ToJsonName: drop underscores and capitalize
// the letter after each.
func defaultJSONName(name string) string {
	var b strings.Builder
	up := false
	for _, r := range name {
		if r == '_' {
			up = true
			continue
		}
		if up && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		up = false
		b.WriteRune(r)
	}
	return b.String()
}

func rel(path string) string {
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	r, err := filepath.Rel(wd, path)
	if err != nil || strings.HasPrefix(r, "..") {
		return path
	}
	return r
}

const gogoProto = "github.com/gogo/protobuf/gogoproto/gogo.proto"

func hasDependency(fd *descriptorpb.FileDescriptorProto, name string) bool {
	for _, d := range fd.Dependency {
		if d == name || strings.HasSuffix(d, "/gogoproto/gogo.proto") || d == "gogoproto/gogo.proto" {
			return true
		}
	}
	return false
}

// stripGogo removes the gogo.proto import and the gogoproto options
// (extension numbers 62000 to 67999) from every options message.
func stripGogo(fd *descriptorpb.FileDescriptorProto) {
	var deps []string
	for _, d := range fd.Dependency {
		if !(d == gogoProto || strings.HasSuffix(d, "/gogoproto/gogo.proto") || d == "gogoproto/gogo.proto") {
			deps = append(deps, d)
		}
	}
	fd.Dependency = deps
	fd.PublicDependency, fd.WeakDependency = nil, nil
	stripUnknownRange(fd.ProtoReflect(), 62000, 68000)
}

// stripUnknownRange removes unknown fields numbered in [lo, hi) from m and
// every message inside it, and clears options messages left empty.
func stripUnknownRange(m protoreflect.Message, lo, hi protowire.Number) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsList() && fd.Message() != nil:
			l := v.List()
			for i := 0; i < l.Len(); i++ {
				stripUnknownRange(l.Get(i).Message(), lo, hi)
			}
		case fd.Message() != nil && !fd.IsMap():
			stripUnknownRange(v.Message(), lo, hi)
		}
		return true
	})
	b := m.GetUnknown()
	var kept []byte
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		k := protowire.ConsumeFieldValue(num, typ, b[n:])
		if k < 0 {
			return
		}
		if num < lo || num >= hi {
			kept = append(kept, b[:n+k]...)
		}
		b = b[n+k:]
	}
	m.SetUnknown(kept)
	// An options message that only held gogoproto options is now empty.
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Message() != nil && !fd.IsList() && !fd.IsMap() && fd.Name() == "options" {
			om := v.Message()
			if len(om.GetUnknown()) == 0 && isEmpty(om) {
				m.Clear(fd)
			}
		}
		return true
	})
}

func isEmpty(m protoreflect.Message) bool {
	empty := true
	m.Range(func(protoreflect.FieldDescriptor, protoreflect.Value) bool {
		empty = false
		return false
	})
	return empty
}

// hasInitFunc reports whether a generated protobuf file still has the
// function that registers its types: file_<path>_init in protoc-gen-go
// v1.20 and later, init with proto.RegisterFile or RegisterType before
// that. Generators write it last but one, so a file cut off between two
// declarations usually lacks it.
func hasInitFunc(f *ast.File) bool {
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv != nil {
			continue
		}
		if strings.HasPrefix(fd.Name.Name, "file_") && strings.HasSuffix(fd.Name.Name, "_init") {
			return true
		}
		if fd.Name.Name == "init" && fd.Body != nil {
			found := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if se, ok := n.(*ast.SelectorExpr); ok && (se.Sel.Name == "RegisterFile" || se.Sel.Name == "RegisterType") {
					found = true
				}
				return !found
			})
			if found {
				return true
			}
		}
	}
	return false
}

// protoDeclRE finds a top-level declaration in a .proto file.
var protoDeclRE = regexp.MustCompile(`(?m)^\s*(message|enum|service|extend)\s+\w`)

// checkProtoSource refuses a .proto file that is empty or looks cut off.
func checkProtoSource(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return fmt.Errorf("%s is empty", rel(path))
	}
	if !protoDeclRE.Match(b) {
		return fmt.Errorf("%s has no message, enum, service or extend, so it may be cut off or not a .proto file", rel(path))
	}
	return nil
}

// goModule is a module path and the directory of its go.mod.
type goModule struct {
	path, dir string
}

// file maps a .proto name that starts with the module path to a file in
// the module, if it exists.
func (m goModule) file(name string) (string, bool) {
	if !strings.HasPrefix(name, m.path+"/") {
		return "", false
	}
	p := filepath.Join(m.dir, filepath.FromSlash(strings.TrimPrefix(name, m.path+"/")))
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p, true
	}
	return "", false
}

var moduleRE = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)"?`)

// findModules reads every go.mod under the roots (outside vendor and
// testdata) and the nearest one above each root.
func findModules(roots []string) []goModule {
	var out []goModule
	seen := map[string]bool{}
	add := func(gomod string) {
		dir := filepath.Dir(gomod)
		if seen[dir] {
			return
		}
		seen[dir] = true
		b, err := os.ReadFile(gomod)
		if err != nil {
			return
		}
		if m := moduleRE.FindSubmatch(b); m != nil {
			out = append(out, goModule{path: string(m[1]), dir: dir})
		}
	}
	for _, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err != nil || !st.IsDir() {
			abs = filepath.Dir(abs)
		}
		for d := abs; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
				add(filepath.Join(d, "go.mod"))
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
		filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if path != abs && (name == "vendor" || name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() == "go.mod" {
				add(path)
			}
			return nil
		})
	}
	return out
}

var (
	managedRE = regexp.MustCompile(`(?m)^managed:\s*$`)
	enabledRE = regexp.MustCompile(`(?m)^\s+enabled:\s*true\s*$`)
)

// bufManaged reports whether a buf.gen.yaml (or buf.gen.*.yaml) in the
// directory of path or above it turns on managed mode.
func bufManaged(path string) bool {
	for d := filepath.Dir(path); ; d = filepath.Dir(d) {
		matches, _ := filepath.Glob(filepath.Join(d, "buf.gen*.yaml"))
		for _, m := range matches {
			b, err := os.ReadFile(m)
			if err == nil && managedRE.Match(b) && enabledRE.Match(b) {
				return true
			}
		}
		if filepath.Dir(d) == d {
			return false
		}
	}
}
