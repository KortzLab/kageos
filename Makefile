GOARCH ?= $(shell go env GOARCH)

.PHONY: build check vet staticcheck lint test web-deps web-check clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -o bin/ ./cmd/...

check: vet staticcheck lint test build web-check

vet:
	go vet ./...

staticcheck:
	staticcheck ./...

lint:
	golangci-lint run

test:
	CGO_ENABLED=1 go test -race ./...

web-deps:
	npm --prefix web ci --no-fund --no-audit

web-check: web-deps
	npm --prefix web run typecheck
	npm --prefix web run lint
	npm --prefix web test
	npm --prefix web run build

clean:
	rm -rf bin web/dist
