<p align="center">
  <img src="docs/public/logo.svg" alt="discord.go" width="180">
</p>

<h1 align="center">discord.go</h1>

<p align="center">
  A typed Go library for building Discord applications.<br>
  Low-level Discord API foundation and high-level bot facade.
</p>

<p align="center">
  <a href="https://github.com/discord-go/discord.go/actions/workflows/ci.yml"><img src="https://github.com/discord-go/discord.go/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://pkg.go.dev/github.com/discord-go/discord.go"><img src="https://pkg.go.dev/badge/github.com/discord-go/discord.go.svg" alt="Go Reference"></a>
  <a href="https://goreportcard.com/report/github.com/discord-go/discord.go"><img src="https://goreportcard.com/badge/github.com/discord-go/discord.go" alt="Go Report Card"></a>
  <img src="https://img.shields.io/badge/Discord%20API-v10-5865f2.svg" alt="Discord API v10">
  <img src="https://img.shields.io/badge/Go-1.22+-00add8.svg" alt="Go Version">
  <a href="https://github.com/discord-go/discord.go/releases/tag/v0.20.1-skill"><img src="https://img.shields.io/badge/version-v0.20.1--skill-blue.svg" alt="v0.20.1-skill"></a>
  <img src="https://img.shields.io/badge/license-Apache--2.0-blue.svg" alt="License">
</p>

---

## Why choose discord.go?

- **Two-layer architecture.** A typed low-level protocol/REST foundation and a
  high-level `bot` facade with commands, middleware, collectors, and lifecycle
  management. Use the facade for application code, drop to the low-level API
  for protocol work.
- **Gateway v10 with sharding.** Dispatch, heartbeat, reconnect, resume,
  zlib-stream compression, multi-shard support with concurrency buckets, and
  automatic shard count detection. `ShardManager.SetShardIDs` supports explicit
  process ownership; coordination and recovery remain deployment concerns.
- **Voice with DAVE.** WebSocket, UDP, RTP, AES-256-GCM transport encryption,
  Opus frame handling, DAVE/MLS end-to-end encryption, and a paced Opus
  `voiceplayer` with pause/resume controls.
- **Components V2.** Full support for Discord's Components V2 message model
  including containers, media galleries, separators, and section components.
- **Typed throughout.** Every REST resource, gateway event, and interaction
  type has a typed Go model. Nullable fields use pointers where omission
  differs from `null`.
- **Production-oriented.** Rate limiting with bucket hashing, invalid-request
  tracking to prevent Cloudflare bans, audit-log reasons, multipart uploads,
  and context-aware cancellation on all REST calls.

## Installation

```bash
go get github.com/discord-go/discord.go/bot@v0.20.1-skill
```

Requires Go 1.22 or newer. The library targets Discord API v10. CI tests
Go 1.27.x on Linux, Windows and macOS. See the [release notes](CHANGELOG.md)
and [upgrade guide](docs/migration.md#upgrading-to-v0201-skill).

## Quick Start

```go
package main

import (
    "log"
    "os"

    "github.com/discord-go/discord.go/bot"
    "github.com/discord-go/discord.go/intents"
)

func main() {
    token := os.Getenv("DISCORD_TOKEN")
    if token == "" {
        log.Fatal("DISCORD_TOKEN is required")
    }

    router := bot.NewRouter()
    router.Command("ping", "Check bot status", func(ctx *bot.InteractionContext) {
        if err := ctx.Reply("Pong!"); err != nil {
            log.Printf("reply: %v", err)
        }
    })

    client := bot.New(token,
        bot.WithIntents(intents.Guilds),
        bot.WithRouter(router),
    )
    if err := client.Run(); err != nil {
        log.Fatal(err)
    }
}
```

## Documentation

The complete documentation site is at
[discord-go.github.io/discord.go](https://discord-go.github.io/discord.go/).

Start with the [high-level guides](docs/high-level/) for application code or
the [low-level guides](docs/low-level/) for protocol and REST work. Runnable
examples are organized under [docs/examples/](docs/examples/).

Upgrading from an earlier version? The [migration guide](docs/migration.md)
has the concept map and the breaking changes for each release.

API reference is available on
[pkg.go.dev](https://pkg.go.dev/github.com/discord-go/discord.go), and release
notes on the [releases page](https://github.com/discord-go/discord.go/releases).

See the [FAQ](docs/faq.md) and [Troubleshooting](docs/examples/troubleshooting.md)
pages for common questions and solutions.

## Development

```bash
# CI fails if any tracked Go file is unformatted
test -z "$(gofmt -l $(git ls-files '*.go'))"

go test ./...
go test -race ./...
go vet ./...
```

Nested example modules can be tested independently from their directories.
See [`CONTRIBUTING.md`](CONTRIBUTING.md) before opening a pull request.

## Security

Never commit bot tokens, OAuth client secrets, webhook tokens, database
credentials, or generated coverage and build artifacts. Report security issues
privately via [GitHub's security advisory system](SECURITY.md) rather than
opening a public issue. See the [security policy](SECURITY.md) for details.

## License

This project is licensed under the [Apache License 2.0](LICENSE).
