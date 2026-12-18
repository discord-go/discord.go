# Installation

## Overview

Install the published bot package in your application's Go module. Use a
local checkout when testing changes to the library itself.

## Architecture

The root `go.mod` declares module path `github.com/discord-go/discord.go` and Go version `1.22.0`. A consumer module imports packages such as `github.com/discord-go/discord.go/bot` and resolves them through a release or a local `replace` directive. Go records selected dependency versions in `go.mod` and checksums in `go.sum`.

## Prerequisites

- Go `1.22.0` or a compatible newer Go toolchain.
- Git if installing from a checkout.
- A bot token and installed test application for running the result.
- Network access to download module dependencies on the first build.

## Quick Start

In an empty directory, create a module and install the published release.

```bash
go mod init example.com/my-bot
go get github.com/discord-go/discord.go/bot@v0.20.1-skill
```

Save the program below as `main.go`, set `DISCORD_TOKEN` in your environment
and run `go run .`.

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
	router.Command("version", "Report the bot version", func(ctx *bot.InteractionContext) {
		if err := ctx.Reply("This bot uses discord.go."); err != nil {
			log.Printf("reply: %v", err)
		}
	})
	b := bot.New(token, bot.WithIntents(intents.Guilds), bot.WithRouter(router))
	if err := b.Run(); err != nil {
		log.Fatal(err)
	}
}
```

## Testing a local checkout

Inside the repository, `go.work` selects the local modules. Run
`go run ./docs/examples/code/ping` from the repository root to try the sample.

To test changes from a separate application, start with the module above
and replace all four modules with their checkout paths. Remove these local
overrides before deploying.

```bash
go mod edit -replace github.com/discord-go/discord.go=/path/to/discord.go
go mod edit -replace github.com/discord-go/discord.go/dave-go=/path/to/discord.go/dave-go
go mod edit -replace github.com/discord-go/discord.go/dave-go/godave=/path/to/discord.go/dave-go/godave
go mod edit -replace github.com/discord-go/discord.go/dave-go/mls-go=/path/to/discord.go/dave-go/mls-go
go mod tidy
go test ./...
```

## Common Patterns

- Run `go test ./...` after installing or upgrading.
- Keep application code in its own module or under `examples/` rather than editing library packages for a bot feature.
- Use `go run .` for the current application package.
- Use `go list -m all` to inspect selected module versions.
- Keep `go.mod` and `go.sum` under source control, but never commit secrets.

## Best Practices

- Pin intentional dependency upgrades through normal Go module commands.
- Use a reproducible Go toolchain in CI.
- Prefer the public package APIs over reaching into `internal/` packages.
- Run `gofmt` and `go vet ./...` before review.
- Keep local `replace` directives out of deployable application modules unless the deployment intentionally builds from that checkout.

## Common Mistakes

### Incorrect

```go
import "github.com/discordjs/discord.js"
```

### Correct

```go
import "github.com/discord-go/discord.go/bot"
```

### Incorrect

```bash
go run main.go
```

### Correct

```bash
go run .
```

Running the package with `go run .` includes all Go files in the package and catches module/import problems earlier.

## API Walkthrough

- `go mod init` creates the application module.
- `go mod edit -replace` points `discord.go` imports at a local checkout.
- `go get` adds the module requirement.
- `bot`, `intents`, and `interactions` are public packages used by normal applications.
- `go run .` builds and executes the complete main package.
- `go test ./...` compiles packages and runs their tests without connecting to Discord.

## Examples

- [Basic Client](../setup/basic-client.md) is the smallest source-backed bot.
- [Project Setup](../commands/project-setup.md) shows a maintainable application layout.
- [`go.mod`](../../../go.mod) documents this checkout's module and toolchain.

## Related Pages

- [App Setup](app-setup.md)
- [Adding Your App](adding-your-app.md)
- [Linter](linter.md)
- [Commands](../commands/index.md)
