# 2. Compare with what the generator left, don't regenerate

Status: accepted, 2026-12-10

Regenerating and diffing is exact but needs every generator at the project's versions, and its answer is a diff. Generated Go code records what it was made from: protoc-gen-go embeds the whole file descriptor, protoc-gen-go-grpc a method list, stringer a list of constants and values, controller-gen one copy statement per reference field. genstale compares those with the sources, which needs only Go and gives reasons in terms of the source. It can't see what the output doesn't record, such as comments or the generator version; those gaps are listed in the README and pinned by the oracle test.
