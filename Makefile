.PHONY: test lint demo oracle

RUN = go run .

test:
	test -z "$$(gofmt -l *.go tests)"
	go vet ./...
	go test -race -count=1 ./...

# The repository root is the plugin, so the plugin has the Go source and
# the vendored dependencies it builds from. Not --strict: the warnings are
# that the contributors' CLAUDE.md at the root isn't loaded as plugin
# context, which is intended, and that there is no icon.
lint:
	claude plugin validate .

# Regenerates the examples with the pinned protoc, protoc-gen-go,
# protoc-gen-go-grpc, stringer and controller-gen after each of 43 edits,
# and checks genstale against them (needs network access).
oracle:
	sh scripts/oracle.sh

# shop and grpc-go v1.66.0 are stale, so -fail exits 1 there. healthy and
# the current grpc-go code must stay quiet under -fail.
demo:
	$(RUN) examples/shop
	sh scripts/run.sh -fail examples/shop > /dev/null || test $$? -eq 1
	$(RUN) -fail examples/healthy
	$(RUN) -fail -I examples/grpc-health/proto examples/grpc-health/grpc-go-current
	sh scripts/run.sh -fail -I examples/grpc-health/proto examples/grpc-health/grpc-go-v1.66.0 > /dev/null || test $$? -eq 1
