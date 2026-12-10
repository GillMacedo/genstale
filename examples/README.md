# Examples

- `shop/`: a made-up Go module with a `.proto` (protoc-gen-go and protoc-gen-go-grpc), a stringer type and a kubebuilder-style API package (controller-gen). Its generated files were made before the sources were edited, so genstale reports all four stale.
- `healthy/`: the same module after running protoc 29.3, protoc-gen-go v1.36.6, protoc-gen-go-grpc v1.5.1, stringer v0.30.0 and controller-gen v0.16.5 again. genstale must stay quiet, and `make oracle` checks that these files are exactly what the generators produce.
- `grpc-health/`: real files, Apache-2.0 (`LICENSE-grpc`). `proto/grpc/health/v1/health.proto` is from grpc/grpc-proto at `a0515b7`; `grpc-go-v1.66.0/` has the health service code from grpc-go v1.66.0, generated before grpc-proto added the `List` rpc; `grpc-go-current/` has the same files from grpc-go at `20fda5e`, which match. Use `-I examples/grpc-health/proto`.
- `testdata/cut/`: the healthy `orders.proto` and the first 6000 bytes of its `orders.pb.go`, to show exit 3 on a file cut off partway.

Each example directory has its own `go.mod`, so the examples aren't part of genstale's module.
