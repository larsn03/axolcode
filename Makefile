# AxolCode — build helpers
BINARY := axol
VERSION ?= 0.18.0
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION) -X github.com/larsn03/axolcode/internal/tui.Version=$(VERSION) -X main.commit=$(COMMIT)

.PHONY: build install test vet clean dist

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/axol

install: build
	install -Dm755 bin/$(BINARY) $(HOME)/.local/bin/$(BINARY)
	@echo "installed $(HOME)/.local/bin/$(BINARY) — ensure it is on PATH"

test:
	go test ./...

vet:
	go vet ./...

dist:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/axolcode-linux-amd64 ./cmd/axol

clean:
	rm -rf bin dist
