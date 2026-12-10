// Package tests runs the genstale binary on the examples and on broken
// copies of them.
package tests

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "genstale-test")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "genstale")
	if os.PathSeparator == '\\' {
		binary += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", binary, ".")
	cmd.Dir = ".."
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		panic("building genstale: " + err.Error())
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// run runs genstale in dir and returns its output and exit code.
func run(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), code
}

func examples(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs("../examples")
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// copyDir copies an example to a temporary directory.
func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestShopIsStale(t *testing.T) {
	dir := filepath.Join(examples(t), "shop")
	out, code := run(t, dir)
	if code != 0 {
		t.Fatalf("exit %d without -fail, want 0\n%s", code, out)
	}
	for _, want := range []string{
		"4 stale.",
		"field Order.coupon_code = 5: in orders.proto, not in the generated code",
		"field LineItem.quantity: type is int64 in orders.proto, int32 in the",
		"rpc Orders.WatchOrder: in orders.proto, not in the generated code",
		"rpc Orders.WatchOrder (server streaming): in orders.proto, not in the",
		`constant StatusRefunded = 3 is not in the generated code, so`,
		`Status(3).String() returns "Status(3)"`,
		"OrderSpec.DeepCopyInto doesn't copy field GiftWrap (*GiftWrap)",
		"OrderSpec.DeepCopyInto doesn't copy field Labels (map[string]string)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
	if _, code := run(t, dir, "-fail"); code != 1 {
		t.Errorf("exit %d with -fail, want 1", code)
	}
}

func TestHealthyStaysQuiet(t *testing.T) {
	dir := filepath.Join(examples(t), "healthy")
	for _, args := range [][]string{nil, {"-fail"}} {
		out, code := run(t, dir, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, want 0\n%s", args, code, out)
		}
		if !strings.Contains(out, "All match their sources.") || strings.Contains(out, "STALE") || strings.Contains(out, "UNCHECKED") {
			t.Errorf("%v: healthy example not quiet:\n%s", args, out)
		}
	}
}

func TestRealGRPCHealth(t *testing.T) {
	dir := filepath.Join(examples(t), "grpc-health")
	out, code := run(t, dir, "-fail", "-I", "proto", "grpc-go-current")
	if code != 0 || !strings.Contains(out, "All match their sources.") {
		t.Errorf("current grpc-go health code: exit %d\n%s", code, out)
	}
	out, code = run(t, dir, "-fail", "-I", "proto", "grpc-go-v1.66.0")
	if code != 1 {
		t.Errorf("grpc-go v1.66.0 health code: exit %d, want 1\n%s", code, out)
	}
	for _, want := range []string{
		"message HealthListRequest: in health.proto, not in the generated code",
		"rpc Health.List: in health.proto, not in the generated code",
		"rpc Health.List (unary): in health.proto, not in the generated code",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q\n%s", want, out)
		}
	}
}

func TestJSON(t *testing.T) {
	out, code := run(t, filepath.Join(examples(t), "shop"), "-json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	var r struct {
		Files []struct {
			Path, Status string
			Findings     []string
		}
		Stale   int
		Trusted bool
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if r.Stale != 4 || !r.Trusted || len(r.Files) != 4 {
		t.Errorf("got %+v", r)
	}
}

func TestMarkdown(t *testing.T) {
	dir := filepath.Join(examples(t), "shop")
	out, code := run(t, dir, "-format", "markdown")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	for _, want := range []string{
		"## genstale: 4 stale, 0 up to date, 0 unchecked",
		"### `api/v1alpha1/zz_generated.deepcopy.go` (stale)",
		"- OrderSpec.DeepCopyInto doesn't copy field GiftWrap (*GiftWrap)",
		"Regenerate it with controller-gen.",
		"### `order/status_string.go` (stale)",
		"- type Status: constant StatusRefunded = 3 is not in the generated code",
		"Regenerate it with stringer",
		"### `proto/shop/v1/orders.pb.go` (stale)",
		"- field Order.coupon_code = 5: in orders.proto, not in the generated code",
		"Regenerate it (it was made with protoc-gen-go",
		"### `proto/shop/v1/orders_grpc.pb.go` (stale)",
		"- rpc Orders.WatchOrder (server streaming): in orders.proto, not in the",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown lacks %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "STALE") || strings.Contains(out, "UNCHECKED") {
		t.Errorf("markdown still uses the text markers:\n%s", out)
	}
	// The other two formats must be unchanged.
	if txt, _ := run(t, dir); !strings.Contains(txt, "STALE") {
		t.Errorf("text output lost the STALE marker:\n%s", txt)
	}
	if js, _ := run(t, dir, "-json"); !strings.Contains(js, `"stale": 4`) {
		t.Errorf("json output changed:\n%s", js)
	}
}

// A cut-off generated file is unchecked, and markdown shows it as such.
func TestMarkdownUnchecked(t *testing.T) {
	dir := copyDir(t, filepath.Join(examples(t), "shop"))
	broken := filepath.Join(dir, "api/v1alpha1/zz_generated.deepcopy.go")
	b, err := os.ReadFile(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, b[:len(b)/2], 0o644); err != nil {
		t.Fatal(err)
	}
	out, code := run(t, dir, "-format", "markdown")
	// An unchecked file makes the result untrusted, which exits 3 even
	// without -fail, but the markdown is still printed.
	if code != 3 {
		t.Fatalf("exit %d, want 3 (untrusted)\n%s", code, out)
	}
	for _, want := range []string{
		"## genstale: 3 stale, 0 up to date, 1 unchecked",
		"### `api/v1alpha1/zz_generated.deepcopy.go` (unchecked)",
		"it doesn't end with a newline",
		"### `order/status_string.go` (stale)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown lacks %q\n%s", want, out)
		}
	}
}

// Every way an input can be broken. None may give a clean result or exit 0
// or 1: the input can't be trusted, so genstale must exit 3.
var breakers = map[string]func(b []byte) []byte{
	"empty":   func([]byte) []byte { return nil },
	"garbage": garbage,
	"cut in half": func(b []byte) []byte {
		return b[:len(b)/2]
	},
	"cut at a line": func(b []byte) []byte {
		lines := bytes.SplitAfter(b, []byte("\n"))
		return bytes.Join(lines[:len(lines)/2], nil)
	},
}

func garbage([]byte) []byte {
	r := rand.New(rand.NewSource(1))
	b := make([]byte, 2048)
	r.Read(b)
	return b
}

// What a failed generator, build or run leaves when its output is saved in
// place of the file.
var failedOutput = map[string]string{
	".pb.go":       "protoc-gen-go: program not found or is not executable\nPlease specify a program using absolute path or make sure the program is available in your PATH system variable\n--go_out: protoc-gen-go: Plugin failed with status code 1.\n",
	"_grpc.pb.go":  "--go-grpc_out: protoc-gen-go-grpc: Plugin failed with status code 1.\n",
	".proto":       "Failure: shop/v1/orders.proto:12:3: field shop.v1.Order.items: unknown type LineItem\n",
	"_string.go":   "stringer: no values defined for type Status\n",
	"deepcopy.go":  "Error: not all generators ran successfully\nrun `controller-gen object paths=./api/... -w` to see all available markers, or `controller-gen object paths=./api/... -h` for usage\n",
	"status.go":    "# example.com/shop/order\norder/status.go:13:2: syntax error: unexpected newline, expected type\n",
	"types.go":     "# example.com/shop/api/v1alpha1\napi/v1alpha1/types.go:9:2: undefined: GiftWrap\n",
	"orders.proto": "",
}

func TestBrokenInputsAreRefused(t *testing.T) {
	inputs := []string{
		"proto/shop/v1/orders.pb.go",
		"proto/shop/v1/orders_grpc.pb.go",
		"proto/shop/v1/orders.proto",
		"order/status_string.go",
		"order/status.go",
		"api/v1alpha1/zz_generated.deepcopy.go",
		"api/v1alpha1/types.go",
	}
	for _, example := range []string{"healthy", "shop"} {
		for _, input := range inputs {
			cases := map[string]func([]byte) []byte{}
			for name, f := range breakers {
				cases[name] = f
			}
			for suffix, text := range failedOutput {
				if strings.HasSuffix(input, suffix) && text != "" {
					text := text
					cases["failed run output"] = func([]byte) []byte { return []byte(text) }
				}
			}
			for name, breakIt := range cases {
				t.Run(example+"/"+input+"/"+name, func(t *testing.T) {
					dir := copyDir(t, filepath.Join(examples(t), example))
					path := filepath.Join(dir, input)
					b, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, breakIt(b), 0o644); err != nil {
						t.Fatal(err)
					}
					for _, args := range [][]string{nil, {"-fail"}, {"-json"}} {
						out, code := run(t, dir, args...)
						if code != 3 {
							t.Errorf("%v: exit %d, want 3\n%s", args, code, out)
						}
						if strings.Contains(out, "All match") {
							t.Errorf("%v: clean result from a broken input\n%s", args, out)
						}
						if args == nil && !strings.Contains(out, "UNCHECKED") {
							t.Errorf("%v: no UNCHECKED line\n%s", args, out)
						}
					}
				})
			}
		}
	}
}

func TestNothingToCheck(t *testing.T) {
	empty := t.TempDir()
	out, code := run(t, empty, "-fail")
	if code != 3 || !strings.Contains(out, "no generated Go files found") {
		t.Errorf("empty dir: exit %d\n%s", code, out)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "x.go"), []byte("// Code generated by mockgen. DO NOT EDIT.\n\npackage x\n"), 0o644)
	out, code = run(t, other, "-fail")
	if code != 3 || !strings.Contains(out, "1 mockgen") || !strings.Contains(out, "nothing was checked") {
		t.Errorf("only other generators: exit %d\n%s", code, out)
	}
	hand := t.TempDir()
	os.WriteFile(filepath.Join(hand, "x.go"), []byte("package x\n"), 0o644)
	if out, code := run(t, hand); code != 3 {
		t.Errorf("only hand-written code: exit %d\n%s", code, out)
	}
}

// A .proto that genstale can't find, or that imports a file it can't find,
// leaves the result incomplete.
func TestMissingSources(t *testing.T) {
	dir := copyDir(t, filepath.Join(examples(t), "healthy"))
	os.Remove(filepath.Join(dir, "proto/shop/v1/orders.proto"))
	out, code := run(t, dir, "-fail")
	if code != 3 || !strings.Contains(out, "isn't under the scanned directories") {
		t.Errorf("missing .proto: exit %d\n%s", code, out)
	}

	dir = copyDir(t, filepath.Join(examples(t), "healthy"))
	p := filepath.Join(dir, "proto/shop/v1/orders.proto")
	b, _ := os.ReadFile(p)
	b = bytes.Replace(b, []byte("package shop.v1;"), []byte("package shop.v1;\n\nimport \"shop/v1/missing.proto\";"), 1)
	os.WriteFile(p, b, 0o644)
	out, code = run(t, dir, "-fail")
	if code != 3 || !strings.Contains(out, "missing.proto") {
		t.Errorf("missing import: exit %d\n%s", code, out)
	}

	// The grpc-health example needs -I; without it nothing can be checked.
	out, code = run(t, filepath.Join(examples(t), "grpc-health"), "-fail", "grpc-go-current")
	if code != 3 || !strings.Contains(out, "isn't under the scanned directories") {
		t.Errorf("no -I: exit %d\n%s", code, out)
	}
}

// A generated file the package no longer compiles with gets no result:
// the same errors come from a cut-off source file. The compile error is
// quoted.
func TestGeneratedCodeThatNoLongerCompiles(t *testing.T) {
	dir := copyDir(t, filepath.Join(examples(t), "healthy"))
	p := filepath.Join(dir, "order/status.go")
	b, _ := os.ReadFile(p)
	b = bytes.Replace(b, []byte("\tStatusShipped\n"), nil, 1)
	os.WriteFile(p, b, 0o644)
	for _, args := range [][]string{nil, {"-fail"}} {
		out, code := run(t, dir, args...)
		if code != 3 || !strings.Contains(out, "doesn't compile with this generated file") || !strings.Contains(out, "StatusShipped") {
			t.Errorf("%v: exit %d\n%s", args, code, out)
		}
	}
}

func TestSkip(t *testing.T) {
	dir := filepath.Join(examples(t), "shop")
	out, code := run(t, dir, "-fail", "-skip", "*.pb.go", "-skip", "order/*", "-skip", "api")
	if code != 3 || !strings.Contains(out, "Skipped with -skip") {
		t.Errorf("everything skipped: exit %d\n%s", code, out)
	}
	out, code = run(t, dir, "-fail", "-skip", "*.pb.go", "-skip", "api")
	if code != 1 || strings.Contains(out, "orders.pb.go  (") || !strings.Contains(out, "status_string.go") {
		t.Errorf("skip: exit %d\n%s", code, out)
	}
}

func TestUsage(t *testing.T) {
	dir := examples(t)
	for _, args := range [][]string{
		{"-nosuchflag"},
		{"no/such/dir"},
		{"-I", "no/such/dir", "shop"},
		{"-skip", "[", "shop"},
	} {
		if out, code := run(t, dir, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2\n%s", args, code, out)
		}
	}
	if out, code := run(t, dir, "-version"); code != 0 || !strings.Contains(out, "0.1.0") {
		t.Errorf("-version: exit %d\n%s", code, out)
	}
	// A hand-written file named explicitly is a usage problem, not a result.
	if out, code := run(t, dir, "shop/order/status.go"); code != 3 || !strings.Contains(out, "no \"Code generated") {
		t.Errorf("hand-written file: exit %d\n%s", code, out)
	}
}

// buf's managed mode sets go_package while generating, so a go_package in
// the .proto that differs from the generated code is not a finding there.
func TestBufManagedMode(t *testing.T) {
	dir := copyDir(t, filepath.Join(examples(t), "healthy"))
	p := filepath.Join(dir, "proto/shop/v1/orders.proto")
	b, _ := os.ReadFile(p)
	b = bytes.Replace(b, []byte("shop/v1;shopv1"), []byte("shop/v1;orders"), 1)
	os.WriteFile(p, b, 0o644)
	out, code := run(t, dir, "-fail", "proto")
	if code != 1 || !strings.Contains(out, "options.go_package") {
		t.Errorf("without buf.gen.yaml: exit %d\n%s", code, out)
	}
	os.WriteFile(filepath.Join(dir, "buf.gen.yaml"), []byte("version: v2\nmanaged:\n  enabled: true\nplugins:\n  - local: protoc-gen-go\n    out: proto\n"), 0o644)
	out, code = run(t, dir, "-fail", "proto")
	if code != 0 || !strings.Contains(out, "All match") {
		t.Errorf("with managed mode: exit %d\n%s", code, out)
	}
}
