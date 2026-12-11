# Contributing to KageOS

Thanks for helping. This file covers the development setup, the checks a change must
pass, and how commits are written.

## Development setup

KageOS runs on Linux only. You can develop on Linux, macOS or Windows; the Linux-only
checks run in a development container.

You need:

- Go 1.27.5
- Node.js 26 LTS
- Git
- Docker with Compose

On Windows, keep line endings as they are in the repository:

```sh
git config core.autocrlf false
```

`.gitattributes` stores every text file with LF endings, which shell scripts and the
container depend on.

## Checks

Run every check in the development container before you open a pull request:

```sh
docker compose -f compose.dev.yaml run --rm check
```

This builds the image from `dev/Dockerfile` the first time and runs `make check` against
your working tree. Go modules, build caches and npm packages are kept in named volumes,
so later runs are fast. The container's `web/node_modules` is a separate volume, so it
never mixes with the packages installed on your host.

`make check` runs, in order:

| Target | What it does |
|---|---|
| `make web-check` | `npm ci`, then type check, ESLint, Vitest and the production build of `web/` |
| `make vet` | `go vet ./...` |
| `make staticcheck` | `staticcheck ./...` |
| `make lint` | `golangci-lint run`, configured in `.golangci.yml` |
| `make test` | `go test -race ./...` |
| `make go-build` | static Linux binaries `kaged` and `kage` in `bin/` |

`make build` builds the frontend and then both binaries.

CI runs the same container on every pull request. The container runs as root, which
some tests need: the terminal tests start shells as other users and skip themselves
outside the container.

`kaged` embeds the frontend from `web/dist`, so Go commands fail until it has been built
once. Outside the container, build it, then check that Go code compiles for Linux:

```sh
npm --prefix web ci
npm --prefix web run build
GOOS=linux go vet ./...
GOOS=linux go build ./...
```

Linux-specific code lives in files ending in `_linux.go`. Do not add stub
implementations for other operating systems.

## End-to-end tests

Playwright drives a real browser through first-run setup, the terminal, sign-out and
sign-in, against the production build that `kaged` serves, with its real TLS and content
security policy. It needs the binary that the checks build, so run them first:

```sh
docker compose -f compose.dev.yaml run --rm check
docker compose -f compose.dev.yaml run --rm e2e
```

The tests start their own `kaged` with an empty data directory and read the one-time
setup link from its log. On failure, a trace is kept in `web/test-results/`; open it with
`npx playwright show-trace`.

## Running the daemon

```sh
docker compose -f compose.dev.yaml up kaged
```

This builds the frontend and `kaged` in the container and serves them at
<https://localhost:7443> with a self-signed certificate. The port is published on
127.0.0.1 only. The database and certificate live in the `kaged-data` volume, so they
survive restarts.

## Frontend

The frontend lives in `web/` and uses React, TypeScript and Vite. With the `kaged`
container running, start the Vite dev server on your host:

```sh
cd web
npm ci
npm run dev
```

Vite serves the app with hot reload and forwards `/api` requests and WebSocket
connections to `kaged` on port 7443.

Styles use the design tokens in `web/src/styles/tokens.css` and a CSS module per
component. Do not add colours, fonts or shadows that are not tokens.

## Tests

- Go: table-driven tests next to the code they cover, run with the race detector.
- Frontend: Vitest, in `*.test.ts` or `*.test.tsx` files next to the code.
- End to end: Playwright, in `web/e2e/*.e2e.ts`, for the paths a user cannot do without.

Test behaviour that a user or another module depends on. A bug fix comes with a test
that fails without the fix.

## Commits

Commits follow [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<scope>): <summary>

<why the change was made and what trade-off was chosen>
```

- Types: `feat`, `fix`, `perf`, `refactor`, `docs`, `test`, `build`, `ci`, `chore`.
- Scopes are module names, for example `auth`, `terminal`, `files`, `desktop`, `web`,
  `installer`, `cli`, `deps`.
- The summary is imperative, lower case, at most 72 characters and has no trailing
  period: `fix(files): keep upload progress after reconnect`.
- Wrap the body at 72 columns. Explain why, not which files changed.
- One logical change per commit. Every commit builds and passes the checks.

## Pull requests

Work on a short-lived branch such as `feat/terminal-reattach` or `fix/upload-resume`.
Fill in the pull request template: what changed and why, how you tested it, and
screenshots for UI changes. Pull requests are squash- or rebase-merged.

## Security

Never report a vulnerability in a public issue or pull request. See
[SECURITY.md](SECURITY.md).
