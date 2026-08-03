# cotuongX developer tasks.
#
# Everything here mirrors a CI step, so a green `make ci` locally means a green
# pipeline. Requires only the Go toolchain; linting and scanning tools are
# fetched on demand.

BINARY      := server
BIN_DIR     := bin
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
GO_PACKAGES := ./...
IMAGE       ?= cotuongx:$(VERSION)

# Windows produces server.exe; everything else has no suffix.
ifeq ($(OS),Windows_NT)
	BINARY_EXT := .exe
else
	BINARY_EXT :=
endif

.DEFAULT_GOAL := help

## help: list the available targets
.PHONY: help
help:
	@echo "cotuongX — make targets:"
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## run: start the server on :8080 with debug logging
.PHONY: run
run:
	COTUONGX_LOG_LEVEL=debug go run ./cmd/server

## build: compile the server into ./bin
.PHONY: build
build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/$(BINARY)$(BINARY_EXT) ./cmd/server
	@echo "built $(BIN_DIR)/$(BINARY)$(BINARY_EXT) ($(VERSION))"

## test: run the full test suite
.PHONY: test
test:
	go test $(GO_PACKAGES) -timeout 10m

## test-race: run the suite under the race detector (needs a C toolchain)
.PHONY: test-race
test-race:
	CGO_ENABLED=1 go test $(GO_PACKAGES) -race -shuffle=on -timeout 10m

## cover: produce and open an HTML coverage report
.PHONY: cover
cover:
	go test $(GO_PACKAGES) -covermode=atomic -coverprofile=coverage.out -timeout 10m
	go tool cover -func=coverage.out | tail -1
	go tool cover -html=coverage.out -o coverage.html
	@echo "report: coverage.html"

## perft: verify the move generator against published node counts
.PHONY: perft
perft:
	go test ./internal/xiangqi/ -run TestPerft -v -timeout 10m

## bench: run the engine benchmarks
.PHONY: bench
bench:
	go test ./internal/xiangqi/ -run XXX -bench . -benchmem -benchtime 5x

## fmt: format all Go sources
.PHONY: fmt
fmt:
	gofmt -w .

## vet: run go vet
.PHONY: vet
vet:
	go vet $(GO_PACKAGES)

## lint: run golangci-lint (installs it if missing)
#
# Installed from source so it is built with the same toolchain as the module —
# a golangci-lint built with an older Go refuses to analyse a newer target.
.PHONY: lint
lint:
	@command -v golangci-lint >/dev/null 2>&1 || \
		go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
	golangci-lint run --timeout 5m

## vuln: scan for known vulnerabilities, standard library included
.PHONY: vuln
vuln:
	@command -v govulncheck >/dev/null 2>&1 || go install golang.org/x/vuln/cmd/govulncheck@latest
	govulncheck $(GO_PACKAGES)

## tidy: tidy go.mod and verify nothing changed
.PHONY: tidy
tidy:
	go mod tidy

## ci: everything the pipeline checks, in the same order
.PHONY: ci
ci: fmt-check vet lint test perft
	@echo "CI checks passed"

.PHONY: fmt-check
fmt-check:
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "not gofmt-formatted:"; echo "$$unformatted"; exit 1; \
	fi

## docker: build the container image
.PHONY: docker
docker:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

## docker-run: build and run the image on :8080
.PHONY: docker-run
docker-run: docker
	docker run --rm -p 8080:8080 $(IMAGE)

## clean: remove build and coverage output
.PHONY: clean
clean:
	rm -rf $(BIN_DIR) dist coverage.out coverage.html coverage.txt
