# genstale

Claude Code skill and Go CLI that finds committed Go generated code that no longer matches its source, without running the generators: `.pb.go` and `_grpc.pb.go` files against their `.proto` files, `stringer` output against the constants, and controller-gen or deepcopy-gen `DeepCopyInto` methods against the struct fields.

## Architecture
The repository root is both the Go module and the Claude Code plugin (`.claude-plugin/`, `skills/checking-generated-code/SKILL.md`, `scripts/run.sh`). `scan.go` finds generated files by Go's `Code generated ... DO NOT EDIT.` line and sorts them by generator. `protocheck.go` reads the descriptor embedded in a `.pb.go`, finds and compiles the `.proto` with protocompile, and normalizes both; `protodiff.go` compares them field by field. `grpccheck.go` reads `grpc.ServiceDesc` literals. `load.go` type-checks a package from source with export data from `go list`; `stringercheck.go` and `deepcopycheck.go` use it. `report.go` prints text and JSON, `main.go` has flags and exit codes. See `docs/architecture.md`.

## Commands
- `make test`: gofmt, vet, unit tests and integration tests in `tests/` (with `-race`), including the README's commands
- `make oracle`: regenerates the examples after 43 edits with the pinned generators and checks genstale against them (needs network)
- `make lint`: plugin and marketplace validation
- `make demo`: run on the examples

## Conventions
- Dependencies: `github.com/bufbuild/protocompile` and `google.golang.org/protobuf`, vendored. Go 1.22 must keep building it (`go.mod` says `go 1.22`; CI checks).
- The generators decide. A new check, or a change to what counts as stale, needs edits in `tests/oracle_test.go` that regenerate with the real tool, and `make oracle` passing. Known gaps are listed there with the outcome genstale gives.
- Unknown is never clean: an empty, garbage or cut-off file, a generator's error output, a missing `.proto` or import, a package that doesn't compile, or an unknown generator flag makes the file UNCHECKED, and any UNCHECKED file makes the exit code 3. Every new input needs tests for empty, garbage, cut-off and error-output versions in `tests/integration_test.go`.
- When a difference doesn't change the Go code (options for other languages, buf managed mode, gogoproto options the `.proto` doesn't set), ignore it on both sides and say so in the README.
- `examples/healthy` and `examples/grpc-health/grpc-go-current` must stay quiet. README output is checked by `tests/readme_test.go`; regenerate it from real runs.
- Exit codes are part of the interface: 0, 1 with `-fail`, 2 usage, 3 untrusted.

## Do and don't
- Do say in a finding what differs in terms of the source (`field Order.coupon_code = 5`), not descriptor paths.
- Don't claim a finding in a real project without confirming it by reading or regenerating the files.

## Definition of done
`make test`, `make oracle` and `make lint` pass, and `ROADMAP.md`, `CHANGELOG.md` and docs are updated when relevant.
