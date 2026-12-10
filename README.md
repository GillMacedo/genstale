# genstale: find Go generated code that no longer matches its source

[![CI](https://github.com/GillMacedo/genstale/actions/workflows/ci.yml/badge.svg)](https://github.com/GillMacedo/genstale/actions/workflows/ci.yml) [![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**A Claude Code skill and Go CLI for Go teams that commit generated code. It finds `.pb.go` and `_grpc.pb.go` files that don't match their `.proto` files, `stringer` output that is missing constants, and controller-gen or deepcopy-gen `DeepCopyInto` methods that miss fields, without running protoc, buf, stringer or controller-gen.**

Someone edits a `.proto`, adds a constant or adds a field to a Kubernetes API type, and forgets to regenerate. Nothing fails, because the old generated code still compiles:

- A `.pb.go` without the new field drops it when a message is decoded and encoded again, and a client never sees a new rpc.
- A `String()` method from `stringer` prints `Status(3)` for a new constant, in logs, metrics labels and JSON.
- A `DeepCopyInto` from controller-gen starts with `*out = *in`, so a new slice, map or pointer field is shared between an object and its copy. A controller that changes the copy changes the cached original.

The usual guard is a CI job that runs every generator at the exact versions the project uses and checks `git diff`. That needs protoc, every plugin and the right versions in CI, and it fails with a diff, not a reason. genstale reads what each generator left in its output (the file descriptor embedded in a `.pb.go`, the method list in a `_grpc.pb.go`, stringer's list of constants, the fields each `DeepCopyInto` copies) and compares it with the current sources. It says what differs, in terms of the `.proto` or the Go types, and which generator version made the file.

## What you can ask Claude

- "Did anyone forget to regenerate the protobuf code in this PR?"
- "Why does `Status.String()` print `Status(4)` for the new state?"
- "I added fields to the CRD types. Is `zz_generated.deepcopy.go` up to date?"
- "Add a CI step that fails when generated Go code is out of date, without installing protoc."
- "The client doesn't see the new `coupon_code` field. Was the Go code regenerated?"

## Install

As a Claude Code plugin:

    claude plugin marketplace add GillMacedo/genstale
    claude plugin install genstale@genstale-marketplace

Or as a CLI with Go 1.22 or newer:

    go run github.com/GillMacedo/genstale@v0.1.0 -fail .

From a clone, use `go run .`, or `sh scripts/run.sh` from any folder. Its dependencies (protocompile and the protobuf runtime) are vendored, so neither needs the network.

## Example

`examples/shop` is a made-up module. Its generated files were made with protoc 29.3, protoc-gen-go v1.36.6, protoc-gen-go-grpc v1.5.1, stringer v0.30.0 and controller-gen v0.16.5; then the sources were edited the way a pull request would: a field added and another changed in `orders.proto`, a server-streaming rpc added, a `StatusRefunded` constant added, and a map and a pointer field added to `OrderSpec`.

    $ go run . examples/shop
    genstale: 4 generated files found: 1 stringer, 1 controller-gen, 1 protoc-gen-go, 1 protoc-gen-go-grpc.
    4 stale.

    STALE      examples/shop/api/v1alpha1/zz_generated.deepcopy.go  (from package v1alpha1 in examples/shop/api/v1alpha1)
      OrderSpec.DeepCopyInto doesn't copy field GiftWrap (*GiftWrap), so a copy
        shares it with the original
      OrderSpec.DeepCopyInto doesn't copy field Labels (map[string]string), so a
        copy shares it with the original
      Regenerate it with controller-gen.

    STALE      examples/shop/order/status_string.go  (from package order in examples/shop/order)
      type Status: constant StatusRefunded = 3 is not in the generated code, so
        Status(3).String() returns "Status(3)"
      Regenerate it with stringer -type=Status -trimprefix=Status.

    STALE      examples/shop/proto/shop/v1/orders.pb.go  (from examples/shop/proto/shop/v1/orders.proto)
      field Order.coupon_code = 5: in orders.proto, not in the generated code
      field LineItem.quantity: type is int64 in orders.proto, int32 in the
        generated code
      rpc Orders.WatchOrder: in orders.proto, not in the generated code
      Regenerate it (it was made with protoc-gen-go v1.36.6, protoc v5.29.3).

    STALE      examples/shop/proto/shop/v1/orders_grpc.pb.go  (from examples/shop/proto/shop/v1/orders.proto)
      rpc Orders.WatchOrder (server streaming): in orders.proto, not in the
        generated code
      Regenerate it (it was made with protoc-gen-go-grpc v1.5.1, protoc v5.29.3).

### Up-to-date code stays quiet

`examples/healthy` is the same module after running every generator again. `go run` turns every failing exit code into 1, so this uses `run.sh` to show the real one:

    $ sh scripts/run.sh -fail examples/healthy; echo "exit $?"
    genstale: 4 generated files found: 1 stringer, 1 controller-gen, 1 protoc-gen-go, 1 protoc-gen-go-grpc.
    All match their sources.
    exit 0

### Real code: grpc-go's health service

`examples/grpc-health` has `grpc/health/v1/health.proto` from grpc/grpc-proto (commit `a0515b7`, November 2026) and the generated health code from grpc-go v1.66.0 and from grpc-go's main branch (commit `20fda5e`, December 2026), all Apache-2.0 (license in the folder). grpc-proto later added a `List` rpc to the health service, so v1.66.0's code is behind the current `.proto`, and the current code matches it. The `.proto` is under an import root, given with `-I` as for `protoc`:

    $ go run . -I examples/grpc-health/proto examples/grpc-health/grpc-go-v1.66.0
    genstale: 2 generated files found: 1 protoc-gen-go, 1 protoc-gen-go-grpc.
    2 stale.

    STALE      examples/grpc-health/grpc-go-v1.66.0/health.pb.go  (from examples/grpc-health/proto/grpc/health/v1/health.proto)
      message HealthListRequest: in health.proto, not in the generated code
      message HealthListResponse: in health.proto, not in the generated code
      rpc Health.List: in health.proto, not in the generated code
      Regenerate it (it was made with protoc-gen-go v1.34.1, protoc v5.27.1).

    STALE      examples/grpc-health/grpc-go-v1.66.0/health_grpc.pb.go  (from examples/grpc-health/proto/grpc/health/v1/health.proto)
      rpc Health.List (unary): in health.proto, not in the generated code
      Regenerate it (it was made with protoc-gen-go-grpc v1.5.1, protoc v5.27.1).

    $ go run . -I examples/grpc-health/proto examples/grpc-health/grpc-go-current
    genstale: 2 generated files found: 1 protoc-gen-go, 1 protoc-gen-go-grpc.
    All match their sources.

### Input it can't trust

A generated file cut off partway gives no result and exit 3, with or without `-fail`:

    $ sh scripts/run.sh -fail examples/testdata/cut; echo "exit $?"
    genstale: 1 generated file found: 1 protoc-gen-go.
    1 could not be checked.

    UNCHECKED  examples/testdata/cut/proto/shop/v1/orders.pb.go
      it doesn't end with a newline, so it may be cut off (generators always end
        files with one)

    genstale: 1 of 1 generated files couldn't be checked, so this result is incomplete.
    exit 3

## Usage

    genstale [-fail] [-json] [-format text|json|markdown] [-I dir]... [-skip glob]... [-tags list] [path ...]

- Paths are directories, searched recursively (skipping `vendor`, `testdata`, `node_modules` and names starting with `.` or `_`), or generated files. The default is the current directory.
- A generated file is one with Go's `// Code generated ... DO NOT EDIT.` line before its package clause. genstale checks files from protoc-gen-go (all versions, including golang/protobuf's), protoc-gen-gogo, protoc-gen-go-grpc, `golang.org/x/tools/cmd/stringer`, controller-gen and deepcopy-gen. Other generated files are counted and listed as not checked.
- `.proto` files are found by the name recorded in the generated code: in the `-I` directories first, then under the scanned directories (the one next to the generated file wins over others, and a copy in `vendor` loses), then inside the Go module whose path starts the name. Imports come from the same places, then from the descriptors in other `.pb.go` files, including vendored ones and those of the Go packages the generated code imports (through `go list`, with `GOPROXY=off`), then from protobuf's well-known types.
- stringer and deepcopy packages are type-checked with `go list -export`, so their dependencies must be downloaded. `-tags` passes build tags.
- `-skip glob` leaves out generated files whose path or base name matches, or that are under a directory with that name. Use it for code generated from sources in another repository.
- `-fail` exits 1 when a file is stale. `-json` prints every file with its status, findings and the reason it couldn't be checked.
- `-format markdown` prints the same result as a PR comment: a `## genstale:` summary and one `### path (stale)` or `### path (unchecked)` heading per file with its findings or reason and a regenerate hint. The default text output and `-json` are unchanged.
- Exit code 2 means bad usage. **Exit code 3 means the result can't be trusted**, with or without `-fail`: no generated files, none from a generator genstale checks, or any file it should check but couldn't. Reasons include an empty, unreadable or cut-off generated file, a `.proto` that isn't found, is empty or doesn't compile, a missing import, a package that doesn't compile, and a stringer flag it doesn't know. It prints a result for the other files, and an `UNCHECKED` line with the reason for each of these.

## What it compares

| Generated file | Compared with | Reported |
|---|---|---|
| `.pb.go` (protoc-gen-go, protoc-gen-gogo) | the descriptor compiled from the `.proto` with protocompile | messages, fields (number, type, label, `json_name`, oneof, default), enums and values, services and rpcs, options including custom ones, reserved ranges, imports, package and `go_package`, and order |
| `_grpc.pb.go` | the services in the `.proto` | rpcs added or removed, streaming kind, order, and services missing |
| stringer output | the package's constants, picked with stringer's own rule | constants missing from the generated code (with what `String()` prints for them now), constants removed, values, `-linecomment` and `-trimprefix` names, declaration order |
| `zz_generated.deepcopy.go` | the struct types, type-checked | fields holding a pointer, slice, map, interface, channel or function, directly or inside a struct, that `DeepCopyInto` never touches |

Not compared, so a file can be stale in these ways and still pass:

- **Comments.** protoc-gen-go copies `.proto` comments into the Go code, but not into the descriptor genstale reads.
- **Generator versions.** A file made with an older protoc-gen-go is not stale if its `.proto` hasn't changed. The header versions are shown on stale files.
- **gRPC method types.** A `_grpc.pb.go` check covers rpc names, order and streaming kind; a changed request or response type shows up in the `.pb.go` check of the same `.proto`.
- **Options for other languages** (`java_package`, `csharp_namespace` and the like) are ignored, because buf's managed mode sets them while generating and they don't change Go code. With managed mode on (a `buf.gen.yaml` with `managed: enabled: true` above the `.proto` or the generated file), `go_package` is ignored too. gogoproto options are ignored when the `.proto` doesn't import `gogo.proto`, as with Kubernetes' go-to-protobuf and gogo's vanity plugins.
- **Struct fields copied by value.** controller-gen writes `out.X = in.X` for a struct field without pointers, slices or maps. `*out = *in` already does that, so genstale doesn't report it missing.
- **A source cut off exactly between two declarations** looks like a deliberate deletion and is reported as stale. A generated file cut anywhere, a `.proto` cut inside a declaration, and a Go file whose cut breaks the build give exit 3.

## FAQ

**How do I check that protobuf generated code is up to date in CI?** Run `genstale -fail` from the repository root, with the `-I` flags you give `protoc` if the `.proto` files aren't under it, and fail the job on any non-zero exit. It doesn't need protoc or plugins.

**Why does a new field not reach the client?** If the `.pb.go` wasn't regenerated, the Go struct doesn't have the field, so the Go side drops it. genstale reports `field X: in a.proto, not in the generated code`.

**Why does `String()` print `MyType(5)`?** The constant was added after `stringer` ran. stringer's compile-time check only fails when an existing constant changes value, so a new one goes unnoticed.

**Is `zz_generated.deepcopy.go` up to date after I added a field?** If the field is a pointer, slice or map (or a struct holding one) and `DeepCopyInto` doesn't copy it, genstale names it. Run `make generate` (kubebuilder) or `controller-gen object` again.

**Does it work with buf?** Yes. It reads `.proto` files, not `buf.yaml`, so give the module roots with `-I` when the `.proto` names don't match the directory layout. Dependencies from the Buf Schema Registry are found when the Go code generated for them is in `vendor` or the module cache.

**Is it an MCP server?** No. It's a skill with Go source and a CLI, so Go is all it needs.

## Tested on

- **The real generators, as the oracle.** `make oracle` (`scripts/oracle.sh`) installs protoc 29.3 (SHA-256 checked), protoc-gen-go v1.36.6, protoc-gen-go-grpc v1.5.1, stringer v0.30.0 and controller-gen v0.16.5. It checks that `examples/healthy` is exactly what they produce, then makes 43 single edits to its sources (fields added, removed, renamed, renumbered, retyped, made repeated or optional, `json_name`, deprecated, messages, nested messages, enums, oneofs, maps, imports, reserved ranges, order, package and `go_package`, whitespace; rpcs added, removed, reordered and made streaming, a renamed service; constants added, aliased, reordered, renamed and changed; slice, map and pointer fields added to types). For each it regenerates and compares: genstale reports stale exactly when the generated file changes, except for the gaps listed above, which are tested to stay gaps. All pass on Linux arm64.
- **Real repositories, 2026-12-10**, shallow clones of their default branches: containerd, etcd, temporal, dapr, kratos, jaeger, cluster-api, cert-manager, argo-cd, buildkit, vault, nomad, gatekeeper, kueue, prometheus, tempo, tailscale, grpc-go (with grpc-proto given as `-I`), cilium and consul, plus Go 1.27.4's own source tree and k8s.io/api v0.31.2 (with k8s.io/apimachinery as `-I`). genstale found 735 generated files it checks. 613 matched their sources, among them containerd 61 of 61, buildkit 25 of 25, cluster-api 40 of 40, k8s.io/api 116 of 116 and grpc-go 48 of 50. Regenerating the 31 stringer files in Go's tree that matched gave identical files. One was stale: in go-kratos/kratos (commit `56cfd65`), `cmd/protoc-gen-go-errors/errors/errors.pb.go` still has `go_package` `.../kratos/v2/errors` while its `.proto` and the module say v3, and its header shows protoc-gen-go v1.26.0 where that directory's `buf.gen.yaml` pins v1.33.0. The other 121 couldn't be checked and say why: mostly `.proto` files that live in another repository, imports from Kubernetes or googleapis that aren't vendored, stringer's newer `-bitset` flag, and gogo files without an embedded descriptor. Earlier false reports found this way are fixed and tested: buf managed mode setting `go_package` and Java options (consul), option messages encoded in a different field order (argo-cd), and gogoproto options added by go-to-protobuf (k8s.io/api) or gogo's vanity plugins (argo-cd).
- **Bad input exits 3:** each of the seven files `examples/shop` and `examples/healthy` read (`.proto`, `.pb.go`, `_grpc.pb.go`, the constants file, stringer output, the types file and deepcopy output), with the others real, replaced by an empty file, binary garbage, its first half, its first half of lines, and saved error output of protoc, buf, stringer, controller-gen or `go build`, with and without `-fail` and with `-json`; plus an empty directory, a directory with only other generators, a missing `.proto`, a missing import and a package that no longer compiles.
- The unit and integration tests pass with Go 1.27.4 (with `-race`) and Go 1.22.12 on Linux arm64.

Not tested: Windows and macOS, protoc-gen-go versions before v1.20 against a real protoc (only their descriptor format is unit-tested), protobuf editions, deepcopy-gen through the oracle (only on k8s.io/api and cert-manager), a fresh Claude session using the skill, and `go run ...@v0.1.0`, which needs the published tag.

## Contributing

Contributions are welcome, from people and from people working with AI agents. See [CONTRIBUTING.md](CONTRIBUTING.md). Good first issues are [listed here](https://github.com/GillMacedo/genstale/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).

### How pull requests work

1. **Open a PR.** Fork the repo, work on a branch, and keep it to one change. Write a title that says what changes for users, because it becomes the changelog line: `feat:` goes under Added and `fix:` under Fixed.
2. **Automatic check.** Code changes need tests, and `make test` must pass. Changes over 30 lines need a linked open issue (`Closes #<number>`), and a PR can have at most 800 changed lines. If something is missing, a comment tells you what to fix.
3. **Review.** Claude reviews each PR automatically. Code PRs also get a security review and are tested in a sandbox. The review then merges the PR or asks for changes, and a small problem may become a follow-up issue instead. A PR with no new commit 14 days after a change request is closed, and you can reopen it. PRs that change CI, agent settings, npm or Python dependencies, vendored code or build files can't be merged this way, and a comment says so. The same goes for anything the security review doesn't clear.
4. **Release.** A merge that changes what users install becomes a new version within about two hours, with a GitHub Release and, if the project has one, its npm package. Docs and CI changes wait for the next release.

## AI disclosure

This project was largely generated with Claude Code and reviewed by its maintainer.

## About me

I'm Giulliano Macedo, and I build developer tools at GoTech Solutions. Follow along or get in touch:

- GitHub: [GillMacedo](https://github.com/GillMacedo)
- LinkedIn: [giulliano](https://www.linkedin.com/in/giulliano/)
- X: [@giumacedo](https://x.com/giumacedo)

If `genstale` saved you some prompts, a star helps others find it.

---

Built by [Giulliano Macedo](https://github.com/GillMacedo), GoTech Solutions · [LinkedIn](https://www.linkedin.com/in/giulliano/) · [X](https://x.com/giumacedo)
