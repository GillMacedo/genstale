// Command genstale finds committed Go generated code that no longer matches
// its source, without running the generators: .pb.go and _grpc.pb.go files
// against their .proto files, stringer output against the constants, and
// controller-gen or deepcopy-gen DeepCopyInto methods against the struct
// fields.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// Exit codes.
const (
	exitOK        = 0
	exitStale     = 1 // with -fail
	exitUsage     = 2
	exitUntrusted = 3
)

const version = "0.1.0"

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		// A crash must never look like a clean run or a usage error.
		if p := recover(); p != nil {
			fmt.Fprintf(stderr, "genstale: internal error, no result: %v\n", p)
			code = exitUntrusted
		}
	}()
	fs := flag.NewFlagSet("genstale", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var includes, skips multiFlag
	fail := fs.Bool("fail", false, "exit 1 when a generated file is stale")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	format := fs.String("format", "text", "output format: text, json or markdown")
	tags := fs.String("tags", "", "build tags for loading Go packages (comma-separated)")
	showVersion := fs.Bool("version", false, "print the version and exit")
	fs.Var(&includes, "I", "a .proto import root (repeatable); checked before searching the scanned directories")
	fs.Var(&skips, "skip", "skip generated files whose path or base name matches this glob (repeatable)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: genstale [-fail] [-json] [-format text|json|markdown] [-I dir]... [-skip glob]... [-tags list] [path ...]")
		fmt.Fprintln(stderr, "\nChecks committed Go generated code against its sources without running the generators.")
		fmt.Fprintln(stderr, "Paths are directories (searched recursively) or generated files; the default is \".\".")
		fmt.Fprintln(stderr, "\nExit codes: 0 done, 1 stale files found with -fail, 2 bad usage, 3 the result can't be trusted.")
		fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return exitOK
		}
		return exitUsage
	}
	if *showVersion {
		fmt.Fprintln(stdout, "genstale", version)
		return exitOK
	}
	outFormat := *format
	if *asJSON {
		outFormat = "json"
	}
	switch outFormat {
	case "text", "json", "markdown":
	default:
		fmt.Fprintf(stderr, "genstale: bad -format %q (want text, json or markdown)\n", *format)
		return exitUsage
	}
	paths := fs.Args()
	if len(paths) == 0 {
		paths = []string{"."}
	}
	for _, s := range skips {
		if _, err := filepath.Match(s, ""); err != nil {
			fmt.Fprintf(stderr, "genstale: bad -skip pattern %q: %v\n", s, err)
			return exitUsage
		}
	}
	var absIncludes []string
	for _, inc := range includes {
		st, err := os.Stat(inc)
		if err != nil || !st.IsDir() {
			fmt.Fprintf(stderr, "genstale: -I %s is not a directory\n", inc)
			return exitUsage
		}
		abs, _ := filepath.Abs(inc)
		absIncludes = append(absIncludes, abs)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			fmt.Fprintf(stderr, "genstale: %v\n", err)
			return exitUsage
		}
	}

	r, err := check(paths, absIncludes, skips, *tags)
	if err != nil {
		fmt.Fprintf(stderr, "genstale: %v\n", err)
		return exitUntrusted
	}
	switch outFormat {
	case "json":
		if err := writeJSON(stdout, r); err != nil {
			fmt.Fprintf(stderr, "genstale: %v\n", err)
			return exitUntrusted
		}
	case "markdown":
		writeMarkdown(stdout, r)
	default:
		writeText(stdout, r)
	}
	switch {
	case !r.Trusted:
		return exitUntrusted
	case *fail && r.Stale > 0:
		return exitStale
	}
	return exitOK
}

func skipped(path string, skips []string) bool {
	slash := filepath.ToSlash(path)
	for _, s := range skips {
		if ok, _ := filepath.Match(s, slash); ok {
			return true
		}
		if ok, _ := filepath.Match(s, filepath.Base(path)); ok {
			return true
		}
		if strings.HasPrefix(slash, strings.TrimSuffix(s, "/")+"/") {
			return true
		}
	}
	return false
}

func check(paths, includes, skips []string, tags string) (*report, error) {
	files, err := findFiles(paths)
	if err != nil {
		return nil, err
	}
	protos, err := findProtos(append(append([]string{}, paths...), includes...))
	if err != nil {
		return nil, err
	}
	pc := &protoChecker{
		includes:  includes,
		protos:    protos,
		generated: map[string]*descriptorpb.FileDescriptorProto{},
		cache:     map[string]compiled{},
		modules:   findModules(paths),
		goDeps:    map[string]bool{},
	}
	r := &report{Other: map[string]int{}}

	// Read every embedded descriptor first, so imports can come from them.
	type protoFile struct {
		fd  *descriptorpb.FileDescriptorProto
		err error
	}
	descs := map[*genFile]protoFile{}
	for _, g := range files {
		if g.Kind == kindProto || g.Kind == kindGogo {
			fd, _, err := embeddedDescriptor(g)
			descs[g] = protoFile{fd, err}
			if err == nil {
				pc.generated[fd.GetName()] = fd
			}
		}
	}

	// Descriptors in vendored .pb.go files can satisfy imports such as
	// google/rpc/status.proto. They are not checked themselves.
	for _, g := range vendoredProtoFiles(paths) {
		if fd, _, err := embeddedDescriptor(g); err == nil {
			if _, ok := pc.generated[fd.GetName()]; !ok {
				pc.generated[fd.GetName()] = fd
			}
		}
	}

	pkgs := &pkgCache{tags: tags, m: map[string]pkgEntry{}}
	for _, g := range files {
		if skipped(g.Path, skips) {
			r.Skipped = append(r.Skipped, g.Path)
			continue
		}
		if g.Kind == "" {
			r.Other[g.Generator]++
			continue
		}
		res := &fileResult{Path: g.Path, Generator: g.Generator, Versions: headerVersions(g.Header)}
		if g.Kind != kindUnreadable && !strings.HasSuffix(string(g.Src), "\n") {
			res.unchecked("it doesn't end with a newline, so it may be cut off (generators always end files with one)")
			r.Files = append(r.Files, res)
			continue
		}
		switch g.Kind {
		case kindUnreadable:
			res.Generator = "unreadable"
			res.unchecked("it isn't Go source: there is no package clause. It may be empty, cut off, or a generator's error output saved in its place")
		case kindProto, kindGogo:
			d := descs[g]
			if d.err != nil {
				res.unchecked(d.err.Error())
				break
			}
			pc.checkProto(g, d.fd, res)
			if res.Status != statusUnchecked && strings.Contains(string(g.Src), "ServiceDesc{") {
				pc.checkGRPC(g, nil, res)
			}
		case kindGRPC:
			pc.checkGRPC(g, nil, res)
		case kindStringer:
			checkStringer(g, pkgs, res)
		case kindDeepCopy:
			checkDeepCopy(g, pkgs, res)
		}
		if res.Status == "" {
			res.Status = statusFresh
		}
		r.Files = append(r.Files, res)
	}
	r.finish()
	return r, nil
}
