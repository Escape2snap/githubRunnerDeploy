BINARY := ghrd
VERSION ?= dev
GO ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build test vet build-linux clean

all: build

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/ghrd

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

build-linux:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/ghrd-linux-amd64 ./cmd/ghrd

clean:
	rm -f $(BINARY) ghrd.exe
	rm -rf dist
