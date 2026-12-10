package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The oracle checks genstale against the real generators. Each edit is
// applied to a copy of examples/healthy, whose generated files then come
// from the sources before the edit. The test regenerates the same files from
// the edited sources with protoc, protoc-gen-go, protoc-gen-go-grpc,
// stringer and controller-gen, and compares:
//
//   - regenerating changes a file  -> genstale must report it stale
//   - regenerating changes nothing -> genstale must report it up to date
//
// Known gaps are listed with the outcome genstale gives, so the README's
// list of what isn't detected is tested too. Run it with `make oracle`,
// which installs the pinned generators first.

type edit struct {
	name string
	file string // relative to the example
	old  string
	new  string
	// want overrides the rule above for a documented gap or for an edit
	// that breaks the build: "fresh", "stale" or "unchecked".
	want string
	// gen is the generated file the edit concerns.
	gen string
}

const (
	protoFile = "proto/shop/v1/orders.proto"
	pbGo      = "proto/shop/v1/orders.pb.go"
	grpcGo    = "proto/shop/v1/orders_grpc.pb.go"
	statusGo  = "order/status.go"
	stringGo  = "order/status_string.go"
	typesGo   = "api/v1alpha1/types.go"
	deepGo    = "api/v1alpha1/zz_generated.deepcopy.go"
)

var edits = []edit{
	// protoc-gen-go
	{name: "add field", file: protoFile, old: "  string coupon_code = 5;\n", new: "  string coupon_code = 5;\n  string note = 6;\n", gen: pbGo},
	{name: "remove field", file: protoFile, old: "  string coupon_code = 5;\n", new: "", gen: pbGo},
	{name: "rename field", file: protoFile, old: "string customer_id = 2;", new: "string buyer_id = 2;", gen: pbGo},
	{name: "renumber field", file: protoFile, old: "string customer_id = 2;", new: "string customer_id = 7;", gen: pbGo},
	{name: "change type", file: protoFile, old: "int64 total_cents = 4;", new: "uint64 total_cents = 4;", gen: pbGo},
	{name: "make repeated", file: protoFile, old: "string coupon_code = 5;", new: "repeated string coupon_code = 5;", gen: pbGo},
	{name: "make optional", file: protoFile, old: "string coupon_code = 5;", new: "optional string coupon_code = 5;", gen: pbGo},
	{name: "json_name", file: protoFile, old: "string coupon_code = 5;", new: "string coupon_code = 5 [json_name = \"coupon\"];", gen: pbGo},
	{name: "deprecated field", file: protoFile, old: "string coupon_code = 5;", new: "string coupon_code = 5 [deprecated = true];", gen: pbGo},
	{name: "add message", file: protoFile, old: "message GetOrderRequest {", new: "message Refund {\n  string order_id = 1;\n}\n\nmessage GetOrderRequest {", gen: pbGo},
	{name: "nested message", file: protoFile, old: "  int64 quantity = 2;\n", new: "  int64 quantity = 2;\n  message Option {\n    string key = 1;\n  }\n  repeated Option options = 3;\n", gen: pbGo},
	{name: "enum", file: protoFile, old: "message GetOrderRequest {", new: "enum Channel {\n  CHANNEL_UNSPECIFIED = 0;\n  CHANNEL_WEB = 1;\n}\n\nmessage GetOrderRequest {", gen: pbGo},
	{name: "oneof", file: protoFile, old: "  string coupon_code = 5;\n", new: "  oneof payment {\n    string card_token = 5;\n    string invoice_id = 6;\n  }\n", gen: pbGo},
	{name: "map field", file: protoFile, old: "  string coupon_code = 5;\n", new: "  string coupon_code = 5;\n  map<string, string> labels = 6;\n", gen: pbGo},
	{name: "import and use timestamp", file: protoFile, old: "option go_package", new: "import \"google/protobuf/timestamp.proto\";\n\noption go_package", gen: pbGo, want: "stale"},
	{name: "reserved", file: protoFile, old: "  string coupon_code = 5;\n", new: "  string coupon_code = 5;\n  reserved 8 to 10;\n", gen: pbGo},
	{name: "swap field order", file: protoFile, old: "  string id = 1;\n  string customer_id = 2;\n", new: "  string customer_id = 2;\n  string id = 1;\n", gen: pbGo},
	{name: "change package", file: protoFile, old: "package shop.v1;", new: "package shop.v2;", gen: pbGo},
	{name: "change go_package", file: protoFile, old: "option go_package = \"example.com/shop/proto/shop/v1;shopv1\";", new: "option go_package = \"example.com/shop/proto/shop/v1;orders\";", gen: pbGo},
	{name: "whitespace only", file: protoFile, old: "message LineItem {", new: "\n\nmessage LineItem {", gen: pbGo},
	{name: "java option only", file: protoFile, old: "option go_package", new: "option java_package = \"com.example.shop\";\noption go_package", gen: pbGo, want: "fresh"},
	// Comments are copied into the generated code but not into the
	// descriptor genstale compares.
	{name: "comment only", file: protoFile, old: "message LineItem {", new: "// LineItem is one product.\nmessage LineItem {", gen: pbGo, want: "fresh"},
	{name: "unknown type", file: protoFile, old: "repeated LineItem items = 3;", new: "repeated Item items = 3;", gen: pbGo, want: "unchecked"},

	// protoc-gen-go-grpc
	{name: "add rpc", file: protoFile, old: "  rpc WatchOrder", new: "  rpc CancelOrder(GetOrderRequest) returns (Order);\n  rpc WatchOrder", gen: grpcGo},
	{name: "remove rpc", file: protoFile, old: "  rpc WatchOrder(GetOrderRequest) returns (stream Order);\n", new: "", gen: grpcGo},
	{name: "client streaming", file: protoFile, old: "rpc WatchOrder(GetOrderRequest)", new: "rpc WatchOrder(stream GetOrderRequest)", gen: grpcGo},
	{name: "rename service", file: protoFile, old: "service Orders {", new: "service OrderService {", gen: grpcGo},
	{name: "swap rpc order", file: protoFile, old: "  rpc GetOrder(GetOrderRequest) returns (Order);\n  rpc WatchOrder(GetOrderRequest) returns (stream Order);\n", new: "  rpc WatchOrder(GetOrderRequest) returns (stream Order);\n  rpc GetOrder(GetOrderRequest) returns (Order);\n", gen: grpcGo},
	// The method's request type is in the generated Go signatures, which
	// genstale doesn't read for gRPC files (it does for the .pb.go).
	{name: "change rpc request type", file: protoFile, old: "rpc GetOrder(GetOrderRequest)", new: "rpc GetOrder(LineItem)", gen: grpcGo, want: "fresh"},

	// stringer
	{name: "add constant", file: statusGo, old: "\tStatusRefunded\n", new: "\tStatusRefunded\n\tStatusLost\n", gen: stringGo},
	{name: "add alias", file: statusGo, old: "\tStatusRefunded\n)", new: "\tStatusRefunded\n)\n\nconst StatusDefault = StatusPending\n\nconst StatusNew Status = 0\n", gen: stringGo},
	{name: "untyped constant", file: statusGo, old: "\tStatusRefunded\n)", new: "\tStatusRefunded\n)\n\nconst statusCount = 4\n", gen: stringGo},
	{name: "constant typed by expression", file: statusGo, old: "\tStatusRefunded\n)", new: "\tStatusRefunded\n)\n\nconst StatusLost = StatusRefunded + 1\n", gen: stringGo},
	{name: "reorder constants", file: statusGo, old: "\tStatusPending Status = iota\n\tStatusPaid\n\tStatusShipped\n\tStatusRefunded\n", new: "\tStatusRefunded Status = 3\n\tStatusPending  Status = 0\n\tStatusPaid     Status = 1\n\tStatusShipped  Status = 2\n", gen: stringGo},
	{name: "rename constant", file: statusGo, old: "\tStatusRefunded\n", new: "\tStatusReturned\n", gen: stringGo, want: "unchecked"},
	{name: "change value", file: statusGo, old: "StatusPending Status = iota", new: "StatusPending Status = iota + 1", gen: stringGo, want: "unchecked"},

	// controller-gen
	{name: "add slice field", file: typesGo, old: "\tNotes      string     `json:\"notes,omitempty\"`\n", new: "\tNotes      string     `json:\"notes,omitempty\"`\n\tTags []string `json:\"tags,omitempty\"`\n", gen: deepGo},
	{name: "add pointer field", file: typesGo, old: "\tNotes      string     `json:\"notes,omitempty\"`\n", new: "\tNotes      string     `json:\"notes,omitempty\"`\n\tPriority *int32 `json:\"priority,omitempty\"`\n", gen: deepGo},
	{name: "add map field to another type", file: typesGo, old: "\tQuantity int32  `json:\"quantity\"`\n", new: "\tQuantity int32  `json:\"quantity\"`\n\tAttrs map[string]string `json:\"attrs,omitempty\"`\n", gen: deepGo},
	{name: "add basic field", file: typesGo, old: "\tNotes      string     `json:\"notes,omitempty\"`\n", new: "\tNotes      string     `json:\"notes,omitempty\"`\n\tRush bool `json:\"rush,omitempty\"`\n", gen: deepGo},
	{name: "slice into struct", file: typesGo, old: "\tMessage string `json:\"message,omitempty\"`\n", new: "\tMessage string `json:\"message,omitempty\"`\n\tColors []string `json:\"colors,omitempty\"`\n", gen: deepGo},
	{name: "pointer becomes value", file: typesGo, old: "GiftWrap *GiftWrap", new: "GiftWrap GiftWrap", gen: deepGo, want: "unchecked"},
	// A new struct field with no pointers, slices or maps gets an
	// "out.X = in.X" line, which *out = *in already did.
	{name: "add plain struct field", file: typesGo, old: "\tNotes      string     `json:\"notes,omitempty\"`\n", new: "\tNotes      string     `json:\"notes,omitempty\"`\n\tShipTo Address `json:\"shipTo\"`\n", gen: deepGo, want: "fresh"},
}

// Address is added to types.go for the last edit.
const addressType = "\n// Address is where an order goes.\ntype Address struct {\n\tCity string `json:\"city\"`\n}\n"

func TestOracle(t *testing.T) {
	if os.Getenv("GENSTALE_ORACLE") == "" {
		t.Skip("set GENSTALE_ORACLE=1 and put protoc, protoc-gen-go, protoc-gen-go-grpc, stringer and controller-gen on PATH (make oracle does both)")
	}
	for _, tool := range []string{"protoc", "protoc-gen-go", "protoc-gen-go-grpc", "stringer", "controller-gen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s is not on PATH", tool)
		}
	}
	base := filepath.Join(examples(t), "healthy")

	// The healthy example must be exactly what the generators make now.
	t.Run("healthy example is current", func(t *testing.T) {
		dir := copyDir(t, base)
		regenerate(t, dir)
		for _, g := range []string{pbGo, grpcGo, stringGo, deepGo} {
			if !sameFile(t, filepath.Join(base, g), filepath.Join(dir, g)) {
				t.Errorf("%s differs from a fresh run of its generator", g)
			}
		}
	})

	for _, e := range edits {
		e := e
		t.Run(e.name, func(t *testing.T) {
			dir := copyDir(t, base)
			path := filepath.Join(dir, e.file)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(b, []byte(e.old)) {
				t.Fatalf("%s doesn't contain %q", e.file, e.old)
			}
			b = bytes.Replace(b, []byte(e.old), []byte(e.new), 1)
			if strings.Contains(e.new, "ShipTo Address") {
				b = append(b, addressType...)
			}
			if strings.Contains(e.name, "timestamp") {
				b = bytes.Replace(b, []byte("  string coupon_code = 5;\n"), []byte("  string coupon_code = 5;\n  google.protobuf.Timestamp placed_at = 6;\n"), 1)
			}
			if err := os.WriteFile(path, b, 0o644); err != nil {
				t.Fatal(err)
			}

			regen := copyDir(t, dir)
			changed, regenErr := tryRegenerate(regen)
			genChanged := false
			if regenErr == nil {
				genChanged = !sameFile(t, filepath.Join(dir, e.gen), filepath.Join(regen, e.gen))
			}

			out, code := run(t, dir, "-json", e.gen)
			got := statusOf(t, out, code)
			want := e.want
			if want == "" {
				want = "fresh"
				if genChanged {
					want = "stale"
				}
			}
			if got != want {
				t.Errorf("genstale says %s, want %s (regenerating changed %s: %v; files changed: %v; generator error: %v)\n%s", got, want, e.gen, genChanged, changed, regenErr, out)
			}
			// A documented gap must really be a gap, and an edit expected to
			// break the build must really break it.
			switch {
			case e.want == "fresh" && !genChanged && e.name != "java option only":
				t.Errorf("listed as a gap, but regenerating doesn't change %s", e.gen)
			case e.want == "stale" && !genChanged:
				t.Errorf("expected a change, but regenerating doesn't change %s", e.gen)
			}
		})
	}
}

func statusOf(t *testing.T, out string, code int) string {
	t.Helper()
	switch {
	case code == 3:
		return "unchecked"
	case strings.Contains(out, `"status": "stale"`):
		return "stale"
	case strings.Contains(out, `"status": "fresh"`):
		return "fresh"
	}
	t.Fatalf("can't read genstale's answer (exit %d):\n%s", code, out)
	return ""
}

func regenerate(t *testing.T, dir string) {
	t.Helper()
	if _, err := tryRegenerate(dir); err != nil {
		t.Fatal(err)
	}
}

// tryRegenerate runs the generators the way the examples were made, and
// returns the generated files that changed.
func tryRegenerate(dir string) ([]string, error) {
	before := map[string][]byte{}
	for _, g := range []string{pbGo, grpcGo, stringGo, deepGo} {
		before[g], _ = os.ReadFile(filepath.Join(dir, g))
	}
	// stringer reads its own old output as part of the package; remove it
	// first, as a clean checkout of a fixed version would.
	os.Remove(filepath.Join(dir, stringGo))
	steps := [][]string{
		{"protoc", "-I", "proto", "--go_out=proto", "--go_opt=paths=source_relative", "--go-grpc_out=proto", "--go-grpc_opt=paths=source_relative", protoFile},
		{"controller-gen", "object", "paths=./api/..."},
	}
	for _, s := range steps {
		cmd := exec.Command(s[0], s[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, &genError{s[0], string(out)}
		}
	}
	cmd := exec.Command("stringer", "-type=Status", "-trimprefix=Status")
	cmd.Dir = filepath.Join(dir, "order")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, &genError{"stringer", string(out)}
	}
	var changed []string
	for g, b := range before {
		a, _ := os.ReadFile(filepath.Join(dir, g))
		if !bytes.Equal(a, b) {
			changed = append(changed, g)
		}
	}
	return changed, nil
}

type genError struct{ tool, out string }

func (e *genError) Error() string { return e.tool + ": " + strings.TrimSpace(e.out) }

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := os.ReadFile(b)
	if err != nil {
		return false
	}
	return bytes.Equal(x, y)
}
