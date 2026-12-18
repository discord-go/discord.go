# Contributing

## Overview

Contributions should improve the public Discord API, the high-level bot API,
documentation, examples, or test coverage without weakening existing behavior.

## Before You Start

1. Search existing packages, REST resources, and issues before adding a new abstraction.
2. Read the relevant Discord Developer Documentation page.
3. Check whether the feature belongs in a low-level package or the `bot` facade.
4. Avoid committing secrets, generated coverage files, binaries, or dependency caches.

## Implementation Rules

- Add low-level protocol and REST capabilities before high-level wrappers.
- Use typed request and response models.
- Preserve nullable fields with pointers where omission differs from `null`,
  and use double-pointer fields (`**T`) on `PATCH` parameter structs where
  omission, `null`, and a zero/non-nil value must all be distinguished.
- Add contract tests for HTTP method, path, query, body, headers, and decoding.
- Use contexts for all network and collector operations.
- Keep public names consistent with the existing package architecture.
- Update the relevant Markdown guide and runnable example.
- Document each package once, in `doc.go` when an overview needs its own file.
  Keep package overviews accurate and concise; use tested Go examples for usage
  and link to protocol references rather than duplicating specifications.

## Verification

CI runs Linux tests, race checks and vet on Go 1.22.0 through 1.27.x.
Windows and macOS test the core modules and auditbot on Go 1.22.0, 1.26.x
and 1.27.x with cgo disabled. `GOTOOLCHAIN=local` keeps each job on its
selected version.

Run the following before submitting a pull request.

```bash
test -z "$(gofmt -l $(git ls-files '*.go'))"

GOTOOLCHAIN=local go test ./...
GOTOOLCHAIN=local go test -race ./...
GOTOOLCHAIN=local go vet ./...
```

Install `redis-server` and `redis-cli` when testing `ratelimit/redislimiter`;
otherwise the Redis integration tests skip. When changing bitfields or
low-level codecs, also check a 32-bit build (`CGO_ENABLED=0 GOARCH=386 go test ./...`).

Run `go test ./...` and `go vet ./...` in each nested module that you change:

```bash
for module in dave-go dave-go/mls-go dave-go/godave; do
  (cd "$module" && GOTOOLCHAIN=local go test ./... && GOTOOLCHAIN=local go vet ./...)
done
```

If a nested example or template module changes (`auditbot`, `musicbot`,
`recorderbot` under `docs/examples/templates/`), run its tests from that module
directory too.

When adding or changing REST or OAuth2 endpoints, run the coverage inventory
regression tests and check the scanner report against Discord's OpenAPI spec:

```bash
go test ./scripts/api_coverage/...
go run ./scripts/api_coverage --spec path/to/openapi.json
```

## Pull Requests

Changes to Go module files, workspace files or npm manifests trigger
[dependency checks](.github/workflows/dependencies.yml). They run
`govulncheck` across all seven workspace modules, run `npm audit` with a
high severity threshold and build the documentation. To preview the docs
locally, run `npm ci --ignore-scripts` and `npm run docs:dev`. The server
listens on loopback by default.

Keep pull requests focused. Explain the Discord API source, wire-level changes,
compatibility considerations, and tests. Do not combine unrelated formatting
or generated-artifact changes with a feature.
