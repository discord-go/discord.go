# Building Your First Bot

## Overview

This tutorial walks through creating a Discord bot from scratch using discord.go.
By the end, you will have a running bot with slash commands.

## Prerequisites

- Go 1.22 or newer.
- A Discord application with a bot token (see [App Setup](setup/app-setup)).

## Step 1: Create a Project

```bash
mkdir mybot && cd mybot
go mod init mybot
go get github.com/discord-go/discord.go/bot@v0.20.1-skill
```

## Step 2: Write the Main File

Create `main.go`:

```go
package main

import (
    "log"
    "os"

    "github.com/discord-go/discord.go/bot"
    "github.com/discord-go/discord.go/intents"
    "github.com/discord-go/discord.go/snowflake"
)

func main() {
    token := os.Getenv("DISCORD_TOKEN")
    if token == "" {
        log.Fatal("DISCORD_TOKEN is required")
    }
    guildID, err := snowflake.Parse(os.Getenv("GUILD_ID"))
    if err != nil || guildID == 0 {
        log.Fatal("GUILD_ID must be a valid test guild ID")
    }

    router := bot.NewRouter()

    // Register a slash command
    router.Command("ping", "Check bot status", func(ctx *bot.InteractionContext) {
        if err := ctx.Reply("Pong!"); err != nil {
            log.Printf("reply: %v", err)
        }
    })

    // Register a second command
    router.Command("hello", "Say hello", func(ctx *bot.InteractionContext) {
        if err := ctx.Reply("Hello, world!"); err != nil {
            log.Printf("reply: %v", err)
        }
    })

    client := bot.New(token,
        bot.WithIntents(intents.Guilds),
        bot.WithRouter(router),
        bot.WithGuildCommandSync(guildID),
    )

    client.OnReady(func(ctx *bot.ReadyContext) {
        log.Printf("logged in as %s", ctx.User.Username)
    })

    if err := client.Run(); err != nil {
        log.Fatal(err)
    }
}
```

## Step 3: Run the Bot

Set `DISCORD_TOKEN` and `GUILD_ID` in your environment. Use the numeric ID
of the test server where you installed the bot.

```bash
go run .
```

You should see:

```
logged in as MyBot
registered 2 slash commands: /hello, /ping
```

## Step 4: Add Options

Import `github.com/discord-go/discord.go/interactions` and register this
command before `bot.New`. Pass each option as an additional argument to
`router.Command`.

```go
router.Command("greet", "Greet someone", func(ctx *bot.InteractionContext) {
    name := ctx.OptionString("name")
    if name == "" {
        name = "friend"
    }
    ctx.Reply("Hello, " + name + "!")
}, interactions.ApplicationCommandOption{
    Type:        interactions.ApplicationCommandOptionTypeString,
    Name:        "name",
    Description: "Who to greet",
    Required:    false,
})
```

> **Note:** The `AddStringOption`, `AddUserOption`, and other `Add*Option`
> methods exist only on `interactions.SlashCommandBuilder` (the low-level
> builder for direct REST registration). They are **not** available on the
> `*bot.Command` returned by `router.Command`. For the high-level router,
> pass options as variadic arguments.

## Step 5: Add a Button

Import `github.com/discord-go/discord.go/components` alongside
`interactions`. Add these routes before `bot.New`.

```go
router.Command("click", "Click the button", func(ctx *bot.InteractionContext) {
    button := components.NewButtonBuilder().
        SetCustomID("click_me").
        SetLabel("Click!").
        SetEmoji(map[string]any{"name": "👋"}).
        SetStyle(components.ButtonStylePrimary).
        Build()
    row := components.NewActionRowBuilder().AddComponents(button).Build()
    if err := ctx.ReplyComplex(&interactions.InteractionCallbackData{
        Content: "Click me!",
        Components: []components.Component{row},
    }); err != nil {
        log.Printf("button response: %v", err)
    }
})

// Handle the button click
router.Button("click_me", func(ctx *bot.InteractionContext) {
    ctx.Reply("You clicked the button!")
})
```

## Step 6: Add Error Handling

```go
client.OnError(func(err error) {
    log.Printf("bot error: %v", err)
})
```

## Step 7: Add Graceful Shutdown

`client.Run()` already handles SIGINT and SIGTERM. If your service has a
shutdown channel named `shutdownChan`, import `context` and replace the
`client.Run()` block with the following code.

```go
ctx, cancel := context.WithCancel(context.Background())
defer cancel()
go func() {
    select {
    case <-shutdownChan:
        cancel()
    case <-ctx.Done():
    }
}()
if err := client.RunContext(ctx); err != nil {
    log.Fatal(err)
}
```

## Next Steps

- Read the [middleware guide](../high-level/middleware-guide) for permission checks
  and cooldowns.
- Read the [components V2 guide](../high-level/components-v2-guide) for modern
  message layouts.
- Read the [error handling guide](../high-level/error-handling) for error
  classification and retry.
- Read the [security guide](../high-level/security) for token handling and
  interaction verification.
