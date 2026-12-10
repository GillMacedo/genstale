# Architecture

genstale is one Go package (`main`) at the repository root, which is also the Claude Code plugin. It reads files and runs `go list`; it never runs a code generator, changes a file or uses the network.

## Flow

1. **Find** (`scan.go`). Walk the given paths and read the header of every `.go` file. A file with Go's `// Code generated ... DO NOT EDIT.` line before the package clause is generated; the text of that line says which generator made it. A `.go` file with no package clause at all is kept as unreadable, because it may be a generated file that is empty, cut off or replaced by error output. Directories named `vendor`, `testdata` and `node_modules`, and those starting with `.` or `_`, are skipped as the go command skips them.
2. **Index** (`main.go`). Read the descriptor embedded in every scanned `.pb.go`, and in `.pb.go` files under `vendor`, so imports can be resolved from them. List the `.proto` files under the scanned paths and `-I` directories, and the `go.mod` files in and above the scanned paths.
3. **Check** each file by its generator, giving it one status: fresh, stale with findings, or unchecked with a reason.
4. **Report** (`report.go`) as text or JSON. Any unchecked file, or no checkable file, makes the result untrusted and the exit code 3.

## Checks

- **protoc-gen-go and protoc-gen-gogo** (`protocheck.go`, `protodiff.go`). The generated file holds the `FileDescriptorProto` that protoc gave the plugin, as concatenated string constants (protoc-gen-go v1.36), a byte slice (older APIv2) or a gzipped byte slice (golang/protobuf v1.3 and gogo). genstale evaluates those constant expressions from the syntax tree, without compiling, and requires the init function that registers it, so a file cut between declarations is refused. The `.proto` named in the descriptor is found in `-I` directories, under the scanned paths (preferring the generated file's own directory and non-vendor copies), or in the Go module whose path starts the name. protocompile parses and links it; imports come from the same places, then from embedded descriptors (scanned, vendored, or found through `go list` from the generated file's Go imports with `GOPROXY=off`), then from the well-known types. Both descriptors are re-encoded with no extensions registered, so custom options are unknown fields on both sides, and normalized: source info dropped, default `json_name` filled in, options for other languages cleared, `go_package` cleared under buf managed mode, gogoproto options cleared when the `.proto` doesn't import `gogo.proto`. The diff walks both with protoreflect, matching named entities (messages, fields, enums, values, services, methods, oneofs) by name, and reports added, removed and changed attributes and changes of order. Custom options are compared in a canonical form, because protoc and protocompile order the fields inside an option message differently.
- **protoc-gen-go-grpc** (`grpccheck.go`). Reads every `grpc.ServiceDesc` literal (method names, stream flags, `Metadata` with the `.proto` name) and the `_FullMethodName` constants for order, and compares them with the services in the compiled `.proto`.
- **stringer** (`stringercheck.go`). Parses the command line from the header (`-type`, `-trimprefix`, `-linecomment`, `-tags`; unknown flags are refused). Type-checks the package (`load.go`), selects constants with stringer's own syntactic rule, and compares them with the `_ = x[Name-Value]` lines and the `_T_name` tables in the generated file.
- **controller-gen and deepcopy-gen** (`deepcopycheck.go`). Type-checks the package and, for each `DeepCopyInto` on a struct type, lists the fields that hold references (pointer, slice, map, interface, channel, function, or a struct or array containing one) and are never selected from the receiver in the method body.

`load.go` runs `go list -e -json -export -deps` in the package directory, parses the package's files itself, and type-checks them with the export data of its imports, keeping errors per file. Any type error, in the generated file or elsewhere, makes the file unchecked with the error quoted: genstale can't tell a stale generated file from a cut-off source.

## Testing

- `genstale_test.go`: unit tests for header parsing, descriptor formats, the diff, canonical options, stringer rules and reference detection.
- `tests/integration_test.go`: the built binary on the examples, every input broken four ways plus generator error output, exit codes, `-skip`, `-json`, buf managed mode.
- `tests/readme_test.go`: every `$ ` command in the README, with its output.
- `tests/oracle_test.go` (`make oracle`): 43 edits to the healthy example, regenerated with the pinned real generators.
