# The targets every t10 sub project has (the workspace's proposals/dev-loop.md).
# CI runs make ci. make test needs nothing running; the tests that call docker
# compose and kubectl skip where those are missing, and fail in CI.

GO_FILES = $(shell git ls-files '*.go')

.PHONY: build lint test ci doc

build:
	go build ./...

# gofmt from the toolchain go.mod pins, which go switches to.
lint:
	go vet ./...
	@out=$$("$$(go env GOROOT)/bin/gofmt" -l $(GO_FILES)); [ -z "$$out" ] || { echo "gofmt -w these:"; echo "$$out"; exit 1; }

test:
	go test ./...

# docs/modules.md, from the catalog; make test fails when it's out of date.
doc:
	go run ./cmd/t10-deploy modules --doc > docs/modules.md

ci: lint build test
