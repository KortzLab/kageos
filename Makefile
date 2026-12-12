GOARCH ?= $(shell go env GOARCH)

.PHONY: build go-build check vet staticcheck lint test web-deps web-build web-check clean

build: web-build go-build

go-build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) go build -trimpath -o bin/ ./cmd/...

check: web-check vet staticcheck lint test go-build

vet:
	go vet ./...

staticcheck:
	staticcheck ./...

lint:
	golangci-lint run
	shellcheck scripts/*.sh

test:
	CGO_ENABLED=1 go test -race ./...

# kaged embeds web/dist, so every Go target needs a frontend build.
vet staticcheck lint test go-build: web/dist/index.html

web/dist/index.html:
	$(MAKE) web-build

web-deps:
	npm --prefix web ci --no-fund --no-audit

web-build: web-deps
	npm --prefix web run build

web-check: web-deps
	npm --prefix web run typecheck
	npm --prefix web run lint
	npm --prefix web test
	npm --prefix web run build

clean:
	rm -rf bin web/dist
