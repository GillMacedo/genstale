# 4. Ignore differences that don't come from the .proto

Status: accepted, 2026-12-10

Real pipelines change the descriptor between the `.proto` and the plugin: buf's managed mode sets Java, C#, PHP and other options and can override `go_package`; Kubernetes' go-to-protobuf adds gogoproto options and commits a `.proto` without them; gogo's vanity plugins set gogoproto options. Reporting these made every file in those repositories stale, while regenerating with the project's own pipeline changes nothing. genstale clears them on both sides: other languages' file options always, `go_package` when a `buf.gen*.yaml` with managed mode is above the `.proto` or the generated file, and gogoproto options when the `.proto` doesn't import `gogo.proto`. Each rule came from a false report on a real repository and has a test.
