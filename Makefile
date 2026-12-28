BIN  := okf-mcp
DIST := dist
VERSION ?= $(shell git describe --always --dirty --broken)
LDFLAGS := -X github.com/pflege-de-labs/okf-mcp/internal/cli.Version=$(VERSION)

# Pinned so generated files do not embed the builder's home directory.
GEN := env -u XDG_CACHE_HOME -u XDG_CONFIG_HOME HOME=/home/user

.PHONY: build test man completions clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/$(BIN) ./cmd/okf-mcp

test:
	go test -race ./...

man: build
	$(GEN) $(DIST)/$(BIN) man > $(DIST)/$(BIN).1

completions: build
	$(GEN) $(DIST)/$(BIN) completion bash > $(DIST)/$(BIN).bash
	$(GEN) $(DIST)/$(BIN) completion zsh > $(DIST)/_$(BIN)
	$(GEN) $(DIST)/$(BIN) completion fish > $(DIST)/$(BIN).fish

clean:
	rm -rf $(DIST)
