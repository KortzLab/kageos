# Development image: the toolchain that `make check` expects, at pinned versions.
FROM node:26.15.0-trixie-slim AS node

FROM golang:1.27.5-trixie

COPY --from=node /usr/local/bin/node /usr/local/bin/
COPY --from=node /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
	&& ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
ENV NPM_CONFIG_UPDATE_NOTIFIER=false

ARG TARGETARCH
ARG GOLANGCI_LINT_VERSION=2.16.0
RUN set -eu; \
	case "$TARGETARCH" in \
		amd64) sum=9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758 ;; \
		arm64) sum=528fd13315d32c624407cbd1f8e0193cbb469c3911ff5c998fbc5a40091e1066 ;; \
		*) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
	esac; \
	name="golangci-lint-${GOLANGCI_LINT_VERSION}-linux-${TARGETARCH}"; \
	curl -fsSLo /tmp/lint.tar.gz "https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}/${name}.tar.gz"; \
	echo "$sum  /tmp/lint.tar.gz" | sha256sum -c -; \
	tar -xzf /tmp/lint.tar.gz -C /usr/local/bin --strip-components=1 "${name}/golangci-lint"; \
	rm /tmp/lint.tar.gz

ARG STATICCHECK_VERSION=2026.2.2
RUN go install "honnef.co/go/tools/cmd/staticcheck@${STATICCHECK_VERSION}" \
	&& go clean -modcache -cache

# The repository is bind-mounted and owned by the host user.
RUN git config --system --add safe.directory /src

WORKDIR /src
CMD ["make", "check"]
