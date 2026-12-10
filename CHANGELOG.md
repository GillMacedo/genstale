# Changelog

All notable changes are documented here, in [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. This project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-10
### Added
- Finds generated Go files by the `Code generated ... DO NOT EDIT.` line, in directories or as single files
- `.pb.go` (protoc-gen-go, all descriptor formats, and protoc-gen-gogo): compares the embedded descriptor with the `.proto` compiled by protocompile, and reports messages, fields, enums, services, options, imports and order that differ
- `_grpc.pb.go`: reports rpcs added, removed, reordered or with a different streaming kind
- stringer output: reports constants missing from the generated code, with what `String()` prints for them, and changed names, values and order
- controller-gen and deepcopy-gen output: reports pointer, slice, map and interface fields `DeepCopyInto` doesn't copy
- Finds `.proto` files and imports through `-I`, the scanned directories, Go module paths, vendored and dependency `.pb.go` files, and the well-known types
- Ignores differences that don't change Go code: options for other languages, buf managed mode, gogoproto options
- `-fail`, `-json`, `-I`, `-skip`, `-tags`; exit code 3 for results that can't be trusted
- `scripts/oracle.sh`, which checks genstale against the real generators
- Claude Code plugin with the `checking-generated-code` skill
