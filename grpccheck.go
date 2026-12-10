package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// serviceDesc is what a grpc.ServiceDesc literal in generated code says
// about one service.
type serviceDesc struct {
	Name     string
	Metadata string // the .proto file name
	Methods  map[string]string
	Order    []string
}

// Method kinds, as in a .proto file.
const (
	unary        = "unary"
	serverStream = "server streaming"
	clientStream = "client streaming"
	bidiStream   = "bidirectional streaming"
)

// serviceDescs finds every grpc.ServiceDesc literal in a parsed file.
func serviceDescs(f *ast.File) ([]serviceDesc, error) {
	var out []serviceDesc
	var err error
	ast.Inspect(f, func(n ast.Node) bool {
		cl, ok := n.(*ast.CompositeLit)
		if !ok || !isSelector(cl.Type, "ServiceDesc") {
			return true
		}
		sd := serviceDesc{Methods: map[string]string{}}
		for _, el := range cl.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, _ := kv.Key.(*ast.Ident)
			if key == nil {
				continue
			}
			switch key.Name {
			case "ServiceName":
				sd.Name = stringLit(kv.Value)
			case "Metadata":
				sd.Metadata = stringLit(kv.Value)
			case "Methods", "Streams":
				list, ok := kv.Value.(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, m := range list.Elts {
					name, kind := methodEntry(m, key.Name == "Streams")
					if name == "" {
						err = fmt.Errorf("can't read a method of %s", sd.Name)
						continue
					}
					sd.Methods[name] = kind
					sd.Order = append(sd.Order, name)
				}
			}
		}
		if sd.Name == "" {
			err = fmt.Errorf("a grpc.ServiceDesc has no ServiceName")
			return false
		}
		out = append(out, sd)
		return false
	})
	return out, err
}

func methodEntry(e ast.Expr, stream bool) (string, string) {
	cl, ok := e.(*ast.CompositeLit)
	if !ok {
		return "", ""
	}
	name := ""
	server, client := false, false
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, _ := kv.Key.(*ast.Ident)
		if key == nil {
			continue
		}
		switch key.Name {
		case "MethodName", "StreamName":
			name = stringLit(kv.Value)
		case "ServerStreams":
			server = isTrue(kv.Value)
		case "ClientStreams":
			client = isTrue(kv.Value)
		}
	}
	if !stream {
		return name, unary
	}
	return name, streamKind(client, server)
}

func streamKind(client, server bool) string {
	switch {
	case client && server:
		return bidiStream
	case client:
		return clientStream
	case server:
		return serverStream
	}
	return unary
}

func isSelector(e ast.Expr, name string) bool {
	if se, ok := e.(*ast.SelectorExpr); ok {
		return se.Sel.Name == name
	}
	return false
}

func stringLit(e ast.Expr) string {
	if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
		s, err := strconv.Unquote(bl.Value)
		if err == nil {
			return s
		}
	}
	return ""
}

func isTrue(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "true"
}

// checkGRPC compares the services in a _grpc.pb.go file (or an old
// protoc-gen-go file made with plugins=grpc) with the .proto file.
func (c *protoChecker) checkGRPC(g *genFile, f *ast.File, res *fileResult) {
	if f == nil {
		var err error
		f, err = parser.ParseFile(token.NewFileSet(), g.Path, g.Src, 0)
		if err != nil {
			res.unchecked(fmt.Sprintf("can't parse it as Go (cut off or edited?): %v", firstLines(err.Error(), 1)))
			return
		}
	}
	descs, err := serviceDescs(f)
	if err != nil {
		res.unchecked(err.Error())
		return
	}
	if len(descs) == 0 {
		if g.Kind == kindGRPC {
			res.unchecked("it has no grpc.ServiceDesc")
		}
		return
	}
	for _, sd := range descs {
		name := sd.Metadata
		if name == "" {
			name = protoSourceLine(g.Header)
		}
		if name == "" {
			res.unchecked(fmt.Sprintf("service %s doesn't say which .proto file it came from", sd.Name))
			return
		}
		src := c.compile(name, g)
		if src.err != nil {
			res.unchecked(src.err.Error())
			return
		}
		res.Source = rel(src.path)
		base := filepath.Base(src.path)
		svc := findService(src.fd, sd.Name)
		if svc == nil {
			res.stale(fmt.Sprintf("service %s: in the generated code, not in %s", sd.Name, base))
			continue
		}
		var order []string
		for _, m := range svc.Method {
			kind := streamKind(m.GetClientStreaming(), m.GetServerStreaming())
			got, ok := sd.Methods[m.GetName()]
			switch {
			case !ok:
				res.stale(fmt.Sprintf("rpc %s.%s (%s): in %s, not in the generated code", svc.GetName(), m.GetName(), kind, base))
			case got != kind:
				res.stale(fmt.Sprintf("rpc %s.%s: %s in %s, %s in the generated code", svc.GetName(), m.GetName(), kind, base, got))
			}
			if ok {
				order = append(order, m.GetName())
			}
		}
		for _, n := range sd.Order {
			if findMethod(svc, n) == nil {
				res.stale(fmt.Sprintf("rpc %s.%s: in the generated code, not in %s", svc.GetName(), n, base))
			}
		}
		var genOrder []string
		full := fullMethodOrder(f, sd.Name)
		if len(full) != len(sd.Order) {
			full = nil
		}
		for _, n := range sd.Order {
			if findMethod(svc, n) != nil {
				genOrder = append(genOrder, n)
			}
		}
		if full != nil {
			// protoc-gen-go-grpc v1.3 and later list every method in .proto
			// order in its FullMethodName constants.
			var o []string
			for _, n := range full {
				if findMethod(svc, n) != nil {
					o = append(o, n)
				}
			}
			if strings.Join(o, ",") != strings.Join(order, ",") {
				res.stale(fmt.Sprintf("service %s: rpcs are in a different order in %s than in the generated code", svc.GetName(), base))
			}
		} else if unaryOrder(order, sd) != unaryOrder(genOrder, sd) {
			res.stale(fmt.Sprintf("service %s: rpcs are in a different order in %s than in the generated code", svc.GetName(), base))
		}
	}
}

// unaryOrder compares order within the generated Methods and Streams lists,
// which keep the .proto order separately.
func unaryOrder(names []string, sd serviceDesc) string {
	var u, s []string
	for _, n := range names {
		if sd.Methods[n] == unary {
			u = append(u, n)
		} else {
			s = append(s, n)
		}
	}
	return strings.Join(u, ",") + "|" + strings.Join(s, ",")
}

func protoSourceLine(header string) string {
	for _, line := range strings.Split(header, "\n") {
		t := strings.TrimSpace(strings.TrimPrefix(line, "//"))
		if strings.HasPrefix(t, "source: ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "source: "))
		}
	}
	return ""
}

func findService(fd *descriptorpb.FileDescriptorProto, full string) *descriptorpb.ServiceDescriptorProto {
	for _, s := range fd.Service {
		n := s.GetName()
		if fd.GetPackage() != "" {
			n = fd.GetPackage() + "." + n
		}
		if n == full {
			return s
		}
	}
	return nil
}

func findMethod(s *descriptorpb.ServiceDescriptorProto, name string) *descriptorpb.MethodDescriptorProto {
	for _, m := range s.Method {
		if m.GetName() == name {
			return m
		}
	}
	return nil
}

// fullMethodOrder returns the method names of service svc (a full name such
// as "shop.v1.Orders") from string constants of the form
// "/shop.v1.Orders/GetOrder", in the order they are declared.
func fullMethodOrder(f *ast.File, svc string) []string {
	prefix := "/" + svc + "/"
	var out []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if i >= len(vs.Values) || !strings.HasSuffix(id.Name, "_FullMethodName") {
					continue
				}
				if v := stringLit(vs.Values[i]); strings.HasPrefix(v, prefix) {
					out = append(out, strings.TrimPrefix(v, prefix))
				}
			}
		}
	}
	return out
}
