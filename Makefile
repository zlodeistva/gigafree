BINARY := gigaproxy
PKG := ./...

.PHONY: all build test vet fmt run clean

all: fmt vet test build

build:
	go build -trimpath -o $(BINARY) ./cmd/gigafree

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

run:
	go run ./cmd/gigafree

clean:
	rm -f $(BINARY)
