---
name: checking-generated-code
description: Checks committed Go generated code against its sources without running the generators. Use when the user asks whether .pb.go or _grpc.pb.go files match their .proto files, whether someone forgot to regenerate after editing a .proto, why a field or rpc from the .proto is missing in Go, why a stringer String() method prints "Type(5)" for a new constant, whether zz_generated.deepcopy.go is up to date after adding fields to a Kubernetes API or CRD type, or wants a review of a pull request that changes .proto files, constants with a stringer go:generate line, or kubebuilder or Kubernetes API types; also for adding a CI step that fails when generated code is stale.
---

# Checking Go generated code against its sources

Generated files are committed, so when someone edits a `.proto`, adds a constant or adds a field to an API type and forgets to run the generator, nothing fails. A `.pb.go` without a new field drops it on the wire, a stringer `String()` prints `Status(3)` for a new constant, and a `DeepCopyInto` that misses a new slice, map or pointer field makes copies share it with the original. genstale reads what each generator left in its output (the descriptor in a `.pb.go`, the method list in a `_grpc.pb.go`, stringer's constant list, the fields each `DeepCopyInto` copies) and compares it with the sources. It doesn't need protoc, plugins, stringer or controller-gen installed.

## Run the tool

From the module or repository root:

    sh "${CLAUDE_PLUGIN_ROOT}/scripts/run.sh" .

Give directories (searched recursively, skipping `vendor` and `testdata`) or single generated files. When the `.proto` files live outside the scanned directories, or are named from an import root the tool can't find (`pass its import root with -I`), add `-I DIR` for each import root, the same directories given to `protoc -I` or listed in `buf.yaml`. Use `-tags` when the stringer or deepcopy package needs build tags, `-skip GLOB` for generated files whose sources are in another repository, and `-json` for structured output.

`run.sh` builds genstale from the plugin's Go source with Go 1.22 or newer. It runs `go list` to type-check packages with stringer or deepcopy output, so those packages' dependencies must be downloaded; it never downloads anything itself.

Exit codes: 0 done, 1 with `-fail` when a file is stale, 2 bad usage, 3 the result can't be trusted. With exit 3, show the user each `UNCHECKED` reason (a `.proto` that isn't found or doesn't compile, a missing import, an empty, cut-off or unreadable file, a package that doesn't compile, a stringer flag genstale doesn't know) and say the result is incomplete. Never report "all up to date" from an exit 3 run.

## Read the result

- `STALE` lists, per generated file, what differs: fields, messages, enums, enum values, oneofs, options, rpcs and their streaming kind for protobuf and gRPC; constants missing from stringer output, with what `String()` prints for them now; fields a `DeepCopyInto` doesn't copy. The last line says how the file was made (generator versions from its header, or the stringer command line).
- `All match their sources.` means every checked file agrees with its source on what genstale compares.
- "Not checked, no check for these generators" lists other generated files (mockgen, sqlc and others). They are outside what genstale checks and don't make the result untrusted.

## Then

1. Tell the user which files to regenerate and with which command and version, taken from the header line (`protoc-gen-go v1.36.6`, `stringer -type=Status`). Look for the project's own way first: a `Makefile` target, `buf generate`, `go generate ./...`, or `make generate` / `make manifests` in kubebuilder projects.
2. For a stringer finding, the user-visible effect is the `String()` output quoted in the finding (logs, metrics labels, JSON).
3. For a deepcopy finding, the effect is that `DeepCopy()` results share the listed field with the original, so a controller that changes a copy changes the cached object too.
4. To add a CI check, use `genstale -fail` from the repository root (with the same `-I` flags) and treat exit 3 as a failure too.

## Don't

- Don't regenerate or edit files unless the user asks.
- Don't say generated code is current because genstale found nothing. It doesn't compare comments, the generator version, or plugins it has no check for, and a `_grpc.pb.go` check covers method names, order and streaming only.
