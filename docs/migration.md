# Migration Guide

Coming from discordgo or discord.js? This page maps the concepts you already
know to discord.go's names and structure.

## Concept Map

| discordgo | discord.js | discord.go |
|---|---|---|
| `discordgo.Session` | `Client` | `bot.Bot` (via `bot.New`) |
| `session.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate))` | `client.on(Events.MessageCreate, ...)` | `bot.OnMessageCreate(func(ctx *bot.MessageContext))` |
| `s.InteractionCreate` handler | `client.on(Events.InteractionCreate, ...)` | `bot.Router` + `router.Command("ping", ...)` |
| `s.ChannelMessageSend(channelID, content)` | `channel.send(...)` | `ctx.Reply(content)` or `bot.Rest.SendMessage(channelID, ...)` |
| `s.GuildMember(guildID, userID)` | `guild.members.fetch(id)` | `bot.FetchMember(ctx, guildID, userID)` |
| `discordgo.MessageEmbed{...}` | `EmbedBuilder` | `messages.NewEmbedBuilder()` |
| `i.Member.Permissions` | `interaction.memberPermissions` | `ctx.MemberPermissions()` on `*bot.InteractionContext` |
| `discordgo.Intents` constants | `GatewayIntentBits` | `intents.Guilds`, `intents.MessageContent`, ... |
| `discordgo.New(...)` + `OpenGateway` | `client.login(...)` | `bot.New(token, ...opts)` then `bot.Run()` |

## The Biggest Differences

### One bot object, typed contexts

discordgo hands you the raw session and event struct in every handler. Here,
`bot.Bot` composes the gateway, REST client, cache, and router, and each event
arrives as a typed context (`*bot.MessageContext`, `*bot.InteractionContext`,
`*bot.ReadyContext`, ...) with helper methods. The raw event struct is still
there: `MessageContext` embeds `*events.MessageCreate`, and every context has
`Decode(v any)` for fields the library does not model yet.

### Router-first command handling

Instead of one giant `InteractionCreate` switch, register commands on a router:

```go
router := bot.NewRouter()
router.Command("ping", "Check bot status", func(ctx *bot.InteractionContext) {
    _ = ctx.Reply("Pong!")
})
client := bot.New(token, bot.WithIntents(intents.Guilds), bot.WithRouter(router))
```

Subcommands are declared with builder helpers (`router.Subcommand(...)`,
`router.SubcommandGroup(...)`); inside the handler, `ctx.Subcommand()`,
`ctx.SubcommandGroup()`, and `ctx.SubcommandOptions()` resolve the nesting for
you, including subcommands inside groups.

### Permissions are computed, not just read

On interactions, `ctx.MemberPermissions()` reads the field Discord sends with
the payload. On gateway messages, Discord does not send permissions, so
`MessageContext.MemberPermissions()` computes effective channel permissions
from the cached guild roles and channel overwrites. Enable the `Guilds`
intent (guild/channel/role data) and `GuildMembers` (member roles) for it to
resolve; without them it returns zero ("unknown", not "no permissions").

### Rate limits are built in

The REST client waits on rate-limit headers and retries 429s automatically.
`rest.New` bounds the retry loop with `rest.DefaultMaxRetries` (5) and returns
`*rest.RateLimitError` when exhausted; set `rest.Client.MaxRetries` to choose a
different budget (zero on a directly constructed client keeps the historical
unbounded behavior). Inspect budget with `rest.Client.BucketState(route)`.

## Common Gotchas

- **Intent sets: merge by default, replace explicitly.** `bot.WithIntents(...)`
  adds to the default set, so `intents.MessageContent` is never dropped by
  accident. `bot.WithIntentsExclusive(...)` replaces the defaults and logs
  every dropped privileged intent.
- **Guild/channel IDs on event models are values, not pointers.**
  `Channel.GuildID`, `Message.GuildID`, `Interaction.GuildID`/`ChannelID`,
  and `VoiceState.GuildID`/`ChannelID` are plain `snowflake.ID` values;
  check `IsZero()` instead of comparing against `nil`. (REST request/params
  structs keep pointers where "omit the field" and "send zero" are
  different.)
- **Members are cached from gateway events** (`GUILD_CREATE` with the
  GuildMembers intent, plus `GUILD_MEMBER_ADD`/`UPDATE`/`REMOVE`). REST member
  fetches also populate the cache. Permission helpers read this cache.
- **Interaction responses are one-shot.** After `Reply` or `Defer`, use the
  followup/edit methods (`EditReply`, `Followup`), never a second `Reply`.
- **Option values are exact.** Snowflake options decode as strings, so IDs
  above 2^53 keep full precision; `ctx.OptionSnowflake("target")` returns a
  `snowflake.ID` directly.

## Upgrading to v0.14.0

### WithIntents merges into the defaults

`bot.WithIntents` used to replace the default intent set
(`Guilds | GuildMessages | MessageContent`), so a call that omitted
`MessageContent` silently emptied message content. It now unions the given
intents with `bot.DefaultIntents()`, and multiple calls union with each other.
To replace the defaults entirely, for example to opt out of `MessageContent`,
use `bot.WithIntentsExclusive`; it logs a warning for every privileged intent
(`GuildMembers`, `GuildPresences`, `MessageContent`) the replacement drops. A
non-zero `bot.Config.Intents` keeps its exact-set meaning and gains the same
warning.

Bots that already passed the full default set explicitly see no change. Bots
that relied on `WithIntents` to narrow the defaults must switch to
`WithIntentsExclusive`.

### Option accessors renamed to Option*

`InteractionContext` option readers are named after what they read:
`OptionString`, `OptionInt`, `OptionFloat`, `OptionBool`, `OptionSnowflake`,
`OptionUser`, `OptionRole`, `OptionChannel`, and `Option` for the raw option.
The previous names remain as deprecated aliases, so existing code compiles
unchanged:

| Deprecated alias | Replacement |
|---|---|
| `GetStringOption`, `GetString` | `OptionString` |
| `GetIntOption`, `GetInt` | `OptionInt` |
| `GetFloatOption`, `GetFloat` | `OptionFloat` |
| `GetBoolOption`, `GetBool` | `OptionBool` |
| `GetSnowflake` | `OptionSnowflake` |
| `GetUserID` | `OptionUser` |
| `GetRoleID` | `OptionRole` |
| `GetChannelID` | `OptionChannel` |
| `GetOption` | `Option` |

## Upgrading to v0.14.1

`snowflake.ID` now marshals as a JSON **string**, matching the Discord wire
format. Previously any ID inside a JSON request body serialized as a number,
which Discord rejected with `50035 Invalid Form Body`; the first visible case
was `allowed_mentions.users`, where mention-whitelisted messages such as
reminder pings never delivered. Request payloads built from
`AllowedMentions.Users`/`Roles`, `StickerIDs`, and any other `snowflake.ID`
body field are now sent correctly.

If you marshal library structs into your own JSON storage and parse the ID
fields back as numbers, switch to `snowflake.Parse` or the `,string` tag;
stored numeric IDs continue to decode through existing `,string`-tagged
fields.

## Upgrading to v0.14.2

Command trees with subcommand groups now pass the router's validator.
Previously `validateCommandOptions` recursed into a group's children with
`inSubcommand = true`, so the subcommands a group must contain were rejected
with "cannot nest subcommand group inside subcommand" — registering any tree
that used groups (for example `/app incidents list`) failed before a single
request reached Discord. The documented rules are unchanged; the enforcement
now matches them.

`rest.APIError.Error()` now renders Discord's field-level error details.
`APIError.Errors` was already decoded from the response body but was dropped
from the rendered message, so a `50035 Invalid Form Body` logged only the
top-level text. Error strings now carry a JSON suffix naming the offending
field, for example
`discord api error: 50035 (http 400): Invalid Form Body: {"0":{"options":...}}`.
If your tests assert exact `APIError.Error()` output, allow for the suffix
(it is absent when Discord returns no `errors` object).

## Upgrading to v0.15.0

### Request attachments use AttachmentParams

Discord documents attachment metadata separately for requests and responses.
Request payloads now use `messages.AttachmentParams` — the attachment request
structure with `id`, `filename`, `title`, `description`, `duration_secs`,
`waveform`, and `is_spoiler` — instead of the response-only
`messages.Attachment`, which carried `url`, `proxy_url`, `size`, and
`content_type`. Three fields changed type, so they are compile-time breaks:

| Field | Before | After |
|---|---|---|
| `rest.EditMessageParams.Attachments` | `*[]messages.Attachment` | `*[]messages.AttachmentParams` |
| `rest.ExecuteWebhookParams.Attachments` | `[]messages.Attachment` | `[]messages.AttachmentParams` |
| `interactions.InteractionCallbackData.Attachments` | `[]messages.Attachment` | `[]messages.AttachmentParams` |

`rest.AttachmentMetadata` returns `[]messages.AttachmentParams` (it builds one
descriptor per uploaded file, from the file index and name), and
`ExecuteWebhookParamsBuilder.AddAttachment` takes a
`messages.AttachmentParams`. Decoding responses is unchanged —
`messages.Message.Attachments` is still `[]messages.Attachment` — and
`messages.AttachmentSend` still describes new multipart uploads in
`messages.MessageSend`. References to existing files keep working with a
partial descriptor such as `messages.AttachmentParams{ID: id}`; only the
`filename` field was carried over from the old literals.

### Channel.Flags is a bitfield

`channels.Channel.Flags` is now `*channels.ChannelFlags` rather than `*int`,
with named constants `ChannelFlagPinned` (1 << 1),
`ChannelFlagRequireTag` (1 << 4), `ChannelFlagHideMediaDownloadOptions`
(1 << 15), `ChannelFlagObfuscated` (1 << 17), and `ChannelFlagIsSpoilerChannel`
(1 << 21). `ChannelFlags.Has` and `Channel.IsObfuscated` replace manual
shift arithmetic, and the wire values are unchanged, so persisted flags decode
as before. Obfuscated channels — a channel Discord redacts when the bot lacks
`VIEW_CHANNEL`, effective November 16, 2026 — are detected with
`IsObfuscated()` rather than by the `___hidden___` name.

### Base attachment limit raised to 20 MiB

`rest.MaxAttachmentSizeNone` is now 20 MiB (was 8 MiB), matching Discord's
raised default upload limit. `rest.ValidateFilesSize` therefore accepts
payloads it previously rejected; tighten your own limits only if you relied on
the old ceiling.

### Additions that need no migration

- `ListGuildsParams.Shard` sends the `shard` query parameter that large
  sharding applications must include on `GET /users/@me/guilds`.
- Invite target users: `CreateInviteParams.TargetUserIDs` plus
  `GetInviteTargetUsers`, `AddInviteTargetUser`, `RemoveInviteTargetUser`,
  `BulkAddInviteTargetUsers`, `BulkDeleteInviteTargetUsers`,
  `UpdateInviteTargetUsers` (CSV upload), and `GetInviteTargetUsersJobStatus`.
- Gateway opcode 43: `RequestChannelInfo`/`RequestChannelInfoContext` with
  `RequestChannelInfoData`, answered by the `Channel Info` dispatch
  (`events.ChannelInfo`), with `VOICE_CHANNEL_STATUS_UPDATE` and
  `VOICE_CHANNEL_START_TIME_UPDATE` events and the matching bot handlers
  `OnChannelInfo`, `OnVoiceChannelStatusUpdate`, and
  `OnVoiceChannelStartTimeUpdate`. The values are ephemeral and are never on
  the channel object.
- Identify capabilities: `gateway.CapabilityChannelObfuscation` (1 << 15) via
  `Client.Capabilities`, `ShardManager.SetCapabilities`,
  `bot.WithGatewayCapabilities`, `bot.Config.GatewayCapabilities`, or
  `BOT_GATEWAY_CAPABILITIES`.
- Audit log actions `VOICE_CHANNEL_STATUS_UPDATE` (192) and
  `VOICE_CHANNEL_STATUS_DELETE` (193), with `OptionalAuditEntryInfo.Status`.
- `channels.Channel.AppPermissions` on interaction `resolved` channels.

## Upgrading to v0.20.0-skill

### Bounded REST retries and idempotent HTTP retries

- `rest.New` sets `Client.MaxRetries` to `rest.DefaultMaxRetries` (5).
  Exhausting the retry budget returns `*rest.RateLimitError`. A client
  constructed with a struct literal retains the unbounded zero value.
- `Client.MaxFileSize` defaults to `rest.DefaultMaxFileSize` (100 MiB per
  file). Discord may apply a lower limit to the destination.
- The REST client handles HTTP `429` responses. For other transient errors,
  `http.DefaultClient` can retry idempotent methods including `DELETE`.
  Retrying `POST` or `PATCH` requires an `Idempotency-Key` or
  `X-Idempotency-Key` header or `http.DefaultClient.RetryNonIdempotent`.
  A request with a body also needs `GetBody` for HTTP retries.

### Gateway resume and identify rate limits

- `gateway.Client` now updates `Session` on `READY` directly inside its read
  loop, so standalone `gateway.Client` and sharded `ShardManager` / `client.Client`
  instances resume on reconnect without needing `bot` facade wiring.
- Resumable `INVALID_SESSION` dispatches surface `gateway.ErrInvalidSessionResumable`,
  and identify rate limits honor `session_start_limit` reset timing instead of
  spinning immediately.

### New REST and OAuth2 additions

- Added `GetApplication`, `UpdateApplication`, `UploadApplicationAttachment`,
  `GetCurrentUserApplicationEntitlements`, `AddGroupDMRecipient`,
  `RemoveGroupDMRecipient`, `ListGuildJoinRequests`, `ModifyGuildJoinRequest`,
  `GetGuildNewMemberWelcome`, `SearchThreads`, `CreateScheduledEventException`,
  `ModifyScheduledEventException`, `DeleteScheduledEventException`,
  `GetScheduledEventUserCounts`, and `ListScheduledEventExceptionUsers`.
- Added `oauth2.Client.PublicKeys` and `oauth2.Client.UserInfo`.

## Upgrading to v0.20.1-skill

Go 1.22 remains supported. To upgrade an existing bot, run the following
commands from its module directory.

```sh
go get github.com/discord-go/discord.go/bot@v0.20.1-skill
go mod tidy
go test ./...
```

If you use `rest.RateLimitError.Bucket` to look up limiter state, keep the
original route without its query string and pass it to `Client.BucketState`.
For webhook and interaction requests the error now reports a path such as
`/webhooks/123/[redacted]`. Keep the original route private.

Multipart retries reuse the encoded upload. A reader supplied in `rest.File`
is consumed once per call. Use `rest.FileFromBytes` or `rest.FileFromPath`
to reuse a file across separate calls.

Existing button code continues to work. The [button example](examples/interactions/buttons.md)
shows how to use `SetEmoji` and `SetSKUID`.
