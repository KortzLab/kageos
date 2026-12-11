GOARCH ?= $(shell go env GOARCH)

.PHONY: build check vet staticcheck lint test clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -o bin/ ./cmd/...

check: vet staticcheck lint test build

vet:
	go vet ./...

staticcheck:
	staticcheck ./...

lint:
	golangci-lint run

test:
	CGO_ENABLED=1 go test -race ./...

clean:
	rm -rf bin
