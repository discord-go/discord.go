# Changelog

All notable changes to discord.go are documented here. The format follows
Keep a Changelog, and versions use the repository's `vX.Y.Z-<codename>` tags.

## [v0.20.1-skill] - 2026-12-18

[v0.20.1-skill]: https://github.com/discord-go/discord.go/compare/v0.20.0-skill...v0.20.1-skill

### Added

- Add `ButtonBuilder.SetEmoji` for button emoji and `ButtonBuilder.SetSKUID`
  for premium buttons.
- Test Go 1.27.x on Linux, Windows and macOS. Dependency pull requests now
  run `govulncheck`, `npm audit` and a documentation build.

### Security

- Redact webhook and interaction tokens in `rest.RateLimitError.Bucket`
  and the URL field of REST request and transport errors. Use the original
  route without its query string for `Client.BucketState` lookups.
- Update `golang.org/x/crypto` to v0.33.0, `golang.org/x/sys` to v0.30.0
  and `golang.org/x/net` to v0.35.0.
- Update the documentation toolchain to Vue 3.5.47 and Vite 6.4.6.
  The development server now listens on loopback by default.

### Changed

- Encode multipart uploads once per request and reuse the body after HTTP
  429 responses. This cuts allocated bytes roughly in half in the local
  benchmark for a 1 MiB upload with one retry.

### Fixed

- Wait for Redis Cluster to report the slot owner's replica before starting
  the failover test.

### Compatibility

- Go 1.22 remains the minimum. This release uses `dave-go v0.2.7`,
  `dave-go/mls-go v0.2.5` and `dave-go/godave v0.2.1`.

## [v0.20.0-skill] - 2026-12-15

[v0.20.0-skill]: https://github.com/discord-go/discord.go/compare/v0.19.4-fuzz...v0.20.0-skill

### Added

- Add missing REST endpoints and models:
  - Application lookup, partial update, and attachment upload (`GetApplication`,
    `UpdateApplication`, `UploadApplicationAttachment`, `UpdateApplicationParams`,
    `ApplicationDescription`).
  - Current user application entitlements (`GetCurrentUserApplicationEntitlements`,
    `CurrentUserApplicationEntitlementsParams`).
  - Group DM recipient management (`AddGroupDMRecipient`, `RemoveGroupDMRecipient`).
  - Guild join requests (`ListGuildJoinRequests`, `ModifyGuildJoinRequest`,
    `guilds.JoinRequest`, `guilds.JoinRequestListResponse`).
  - Guild new-member welcome (`GetGuildNewMemberWelcome`, `guilds.NewMemberWelcome`).
  - Channel thread search (`SearchThreads`, `ThreadSearchParams`, `ThreadSearchResponse`).
  - Scheduled event exceptions, user counts, and exception users
    (`CreateScheduledEventException`, `ModifyScheduledEventException`,
    `DeleteScheduledEventException`, `GetScheduledEventUserCounts`,
    `ListScheduledEventExceptionUsers`, `guilds.GuildScheduledEventException`,
    `guilds.ScheduledEventUser`).
- Add `oauth2.Client.PublicKeys` (`GET /oauth2/keys`) and
  `oauth2.Client.UserInfo` (`GET /oauth2/userinfo`), with `OAuth2Key`,
  `OAuth2GetKeys`, and `OAuth2GetOpenIDConnectUserInfoResponse`, and extend
  `scripts/api_coverage` to scan `oauth2` routes.
- Add scheduled fuzz-smoke CI workflow (`.github/workflows/fuzz-smoke.yml`) and
  Go coverage reporting in CI.

### Changed

- Unify HTTP and REST retry handling: `rest.New` now defaults `MaxRetries` to
  `DefaultMaxRetries` (`5`) and `MaxFileSize` to `DefaultMaxFileSize`;
  `http.DefaultRetrier` no longer retries HTTP 429 responses or non-idempotent
  methods by default (opt in via `Idempotency-Key`/`X-Idempotency-Key` or
  `http.Client.RetryNonIdempotent`).
- Update `docs/api-coverage.md` to reflect `227/250` statically matched OpenAPI
  operations.

### Fixed

- Update gateway `Session` state on `READY` in the gateway read loop so sharded
  and standalone clients resume instead of re-identifying; honor
  `session_start_limit` and `ErrInvalidSessionResumable` in `IdentifyTracker`
  and reconnect loops.
- Unify voice teardown and gate sends on session state to eliminate the voice
  reconnect/DAVE teardown race, fix `rtpsize` RTP padding stripping, and prevent
  `voiceplayer.Stop` from hanging on a blocked source `Close`.
- Release the `dave-go` session mutex during `retrySend` backoff sleeps and
  guard against superseded retries (`dave-go v0.2.6`).
- Decode CAPTCHA error details on multipart REST errors, send `File.ContentType`,
  keep `FileFromBytes`/`FileFromPath` reusable, and enforce `MaxFileSize` while
  streaming.
- Respect `ctx` in `bot.Every`, dispatch collector filters asynchronously without
  blocking the gateway read loop, fix `KeyedMutex` unlock ordering, fix
  `FileCoordinator` stale-lock claiming, and release `ShardManager.Start` lock
  across network I/O.

### Compatibility

- Go 1.22 remains the minimum. This release uses `dave-go v0.2.6`,
  `dave-go/mls-go v0.2.4`, and `dave-go/godave v0.2.1`.

## [v0.19.4-fuzz] - 2026-12-02

[v0.19.4-fuzz]: https://github.com/discord-go/discord.go/compare/v0.19.3-fuzz...v0.19.4-fuzz

### Fixed

- Make DAVE `WaitShutdown` wait for recovery and commit watchdogs to finish,
  and avoid starting another recovery after a session has closed.
- Correct a timing-sensitive watchdog shutdown test on Windows.

### Compatibility

- Go 1.22 remains the minimum. This release uses `dave-go v0.2.5`,
  `dave-go/mls-go v0.2.4`, and `dave-go/godave v0.2.1`.

## [v0.19.3-fuzz] - 2026-12-02

[v0.19.3-fuzz]: https://github.com/discord-go/discord.go/compare/v0.19.2-fuzz...v0.19.3-fuzz

### Fixed

- Keep active REST cooldowns when a route is associated with a new bucket,
  including when out-of-order responses or concurrent updates change its ID.
- Recheck global cooldowns after token waits, including waits without a route.
- Decode and round-trip full-width application `flags_new` values on 32-bit
  systems. `FlagsNewValue` and `SetFlagsNew` preserve the legacy `int` field.
- Continue receiving voice audio after an idle UDP read timeout, and bound a
  voice handshake without a caller-supplied deadline to 30 seconds.
- Buffer a small window of recorder packets to handle reordering, conceal
  short missing gaps, and correct recent gap counts when late packets arrive.

### Changed

- Run isolated Redis integration tests over loopback TCP so they can also run
  on systems where Unix sockets are unavailable.
- Test the Go core modules on Windows and macOS with both Go 1.22 and Go 1.26.
- Add `MemoryStore.PruneExpired` for reclaiming expired bucket states, and
  test Redis cooldowns across controlled and automatic replicated failover.

### Compatibility and verification

- Go 1.22 remains the minimum. The release uses `dave-go v0.2.4`,
  `dave-go/mls-go v0.2.4`, and `dave-go/godave v0.2.1`.
- Live synthetic voice playback and recording were exercised with two bots.
  Packet gaps and an intermittent DAVE handshake stall remain under
  investigation; loss concealment does not recover missing packets. See
  `docs/examples/templates/voice-test-results.md`.
- Redis failover checks require replicated state; lost writes, network
  partitions, and cross-host deployments remain unverified.

## [v0.19.2-fuzz] - 2026-11-28

[v0.19.2-fuzz]: https://github.com/discord-go/discord.go/compare/v0.19.1-fuzz...v0.19.2-fuzz

### Fixed

- Complete MLS file-backed saves and deletes on Windows. The store flushes
  files before replacement and can reopen the updated group state.

### Security

- Update Gorilla WebSocket to the revision that fixes [GO-2026-6278].
- Cap interaction webhook request bodies at 1 MiB and reject stale or invalid
  timestamps before reading the body. Check freshness again during signature
  verification.
- Restrict the music bot's `!play` command to YouTube URLs and searches.
  Operators can select local media through `VOICE_TEST_MEDIA_INPUT`.
- Update documentation build dependencies within their supported versions.

[GO-2026-6278]: https://pkg.go.dev/vuln/GO-2026-6278

### Changed

- Decompress each gateway zlib payload with a bounded 32 KiB history. Handle
  sync-flush markers split across chunks. A Windows benchmark of 128 payloads
  measured 19 ms before the change and 0.48 ms after it.
- Add native Windows and macOS CI jobs for the Go core modules and audit bot.
  Document the native Opus requirements for the voice templates.

### Compatibility and verification

- Go 1.22 remains the minimum. This release uses `dave-go v0.2.4`,
  `dave-go/mls-go v0.2.4`, and `dave-go/godave v0.2.1`.
- At the release tag, standalone templates use the prior parent release,
  `v0.19.1-fuzz`. The in-repository workspace uses the current checkout.
- Windows core tests passed on Go 1.22 and 1.26, including a root race run on
  Go 1.26. Local FFmpeg playback and WAV recorder tests passed. Core packages
  cross-compiled for Apple Silicon and Intel macOS.

## [v0.19.1-fuzz] - 2026-11-27

[v0.19.1-fuzz]: https://github.com/discord-go/discord.go/compare/v0.19.0-fuzz...v0.19.1-fuzz

### Changed

- Update the standalone example modules to use `discord.go v0.19.0-fuzz` and
  its published DAVE and MLS dependencies.
- Update the library version string. Library behavior and dependencies are
  otherwise unchanged from `v0.19.0-fuzz`.

## [v0.19.0-fuzz] - 2026-11-27

[v0.19.0-fuzz]: https://github.com/discord-go/discord.go/compare/v0.18.1-walk...v0.19.0-fuzz

### Security

- Reject MLS ratchet-tree leaf counts that exceed the available input before
  allocating nodes, and reject unsupported or inconsistent Welcome inputs.
- Reject overflowing DAVE variable-length integers, incomplete frame ranges,
  and ranges whose bounds overflow an integer.

### Fixed

- Decode string-form permissions in the current user's guild list and
  string-form `flags_new` in application responses. Numeric forms accepted by
  earlier versions remain supported.
- Decode string application webhook event types into
  `Application.EventWebhookTypeNames`, while retaining the legacy numeric
  `EventWebhooksTypes` field for compatibility.

### Added

- Add guild widget settings and public widget image, guild-specific voice
  regions, incident-action controls with nullable update fields, and computed
  guild and channel permissions for members and roles.

### Changed

- Reduce lock contention for concurrent cache reads and generic gateway event
  lookups. Preserve expiration cleanup and one-shot event behavior.
- Avoid a response-buffer allocation for HTTP transports' `http.NoBody`
  responses, including multipart requests.
- Avoid temporary allocations when identifying the major resource in a REST
  route for the built-in and Redis-backed rate limiters.
- Reduce allocations when decoding snowflake ID lists containing Discord's
  usual string-form IDs; mixed numeric inputs remain supported.
- Bound the default REST limiter's lock storage with a fixed set of shared
  locks. Route mappings and in-memory bucket states are still retained.
- Add a Redis outage and recovery regression test and document the limits of
  recovery when a response's rate-limit update fails.
- Exercise Redis coordination against an isolated three-node local cluster.
- Add 32-bit Go 1.22 CI coverage for the root and nested modules.

### Compatibility and verification

- Go 1.22 remains the minimum. This release requires `dave-go v0.2.4`,
  `dave-go/mls-go v0.2.3`, and `dave-go/godave v0.2.1`.
- Standalone example modules in the release tag use the previous published
  parent version with the updated DAVE and MLS modules. Upgrade their parent
  requirement to `v0.19.0-fuzz` after publication.
- Fuzz tests and regression tests cover malformed MLS and DAVE inputs. Tests
  also exercise a local Redis Cluster and 32-bit Go. Two bots exchanged
  synthetic encrypted voice before and after the receiving bot rejoined;
  longer recording continuity remains under investigation.

## [v0.18.1-walk] - 2026-11-25

[v0.18.1-walk]: https://github.com/discord-go/discord.go/compare/v0.18.0-walk...v0.18.1-walk

### Security

- Generate fresh random MLS initial epoch secrets. Previously, those secrets
  could be reconstructed from the public group context. Existing saved group
  state retains its old secrets; create a new group with the fixed version.
- Ignore repeated received proposal references and signed local echoes, and
  retain local references across state restore. Further MLS review remains.

### Added

- Add an opt-in Redis-backed distributed REST limiter with atomic shared route
  and global reservations. See `docs/low-level/ratelimit/distributed.md` for
  configuration and operational limits.
- Add guild template operations, guild integration deletion, and sticker-pack
  lookup. Fix decoding optional sticker-pack asset IDs.

### Changed

- Coordinate default REST requests when a route is first seen or its bucket
  resets, including cancellation and transport failures.
- Add local limiter benchmarks that separate coordination overhead from the
  default global request budget. Expand coverage and regression checks.
- Run the distributed limiter's Redis integration checks in CI.
- Record a live two-bot DAVE rejoin test, including the observed packet gaps.
  Voice-test recording can be restricted to the music bot, and the runner
  resolves its speaker ID instead of relying on a fixed account.

### Compatibility and verification

- Go 1.22 remains the minimum. The release uses `dave-go v0.2.3`,
  `dave-go/mls-go v0.2.2`, and `dave-go/godave v0.2.1`.
- Standalone example modules pin the previously published parent version with
  the fixed DAVE and MLS dependencies; repository workspace builds use this
  checkout. Upgrade the parent requirement to `v0.18.1-walk` after publication.
- The live listener and recorder rejoin checks passed with the local DAVE and
  MLS changes. Recording continuity did not pass: the test observed packet
  gaps that still need investigation. See `docs/examples/templates/voice-test-results.md`.

## [v0.18.0-walk] - 2026-11-22

[v0.18.0-walk]: https://github.com/discord-go/discord.go/compare/v0.17.1-left...v0.18.0-walk

### Fixed

- Paginator interactions now handle acknowledgement errors and timeouts more
  reliably, and clean up their collectors and controls (PR #15).
- Gateway heartbeat shutdown no longer loses a stop signal sent before the
  loop is ready, and repeated stops are safe.
- REST rate limits distinguish HTTP methods and Discord's major resources.
  Rate-limit responses update shared route or global cooldowns, including
  retry delays from response bodies. Multipart requests follow the same retry
  budget and invalid-request handling as ordinary requests.
- Waiters on an exhausted rate-limit bucket can cancel independently, and
  out-of-order responses cannot increase a known remaining count prematurely.

### Changed

- Reduced allocations for snowflake ID and ID-list JSON encoding and decoding
  while retaining the existing wire formats and error handling.
- Reviewed package documentation and corrected DAVE, MLS, rate-limit, and
  internal package descriptions. The existing package structure is unchanged.
- Documented that sharing a rate-limit store alone does not coordinate
  reservations or the global limit between processes. The default limiter
  continues to use a 50 requests/second token bucket with a burst of 50.
- Updated the DAVE, MLS, and GoDave nested module documentation and published
  corresponding module versions.
- Kept the exploratory library-comparison benchmarks local and excluded them
  from Git and CI. Their no-op limiter is for local measurements only.
- Expanded CI's Go test matrix to cover each supported version from 1.22
  through 1.26.

### Compatibility and verification

- Minimum Go version remains 1.22. The root and nested module tests were run
  with Go 1.22 through 1.26; REST and limiter changes were also race tested.
- The default limiter can still receive 429s before route limits are known and
  applies its token bucket to interaction endpoints. Separate processes need
  a distributed limiter for shared coordination.

## [v0.17.1-left] - 2026-11-19

[v0.17.1-left]: https://github.com/discord-go/discord.go/compare/v0.17.0-left...v0.17.1-left

This release removes the local `replace` directives from the published module
metadata and moves local multi-module development to a `go.work` workspace.

### Changed

- The root `go.mod` and `dave-go/go.mod` no longer contain `replace`
  directives. Local builds use `go.work`; consumers resolve the published
  `dave-go v0.2.1`, `dave-go/godave v0.2.0`, and `dave-go/mls-go v0.2.0`
  modules.
- `dave-go` is now `v0.2.1`; its only change is the cleaned `go.mod`/`go.sum`.
- The template `go.mod` files keep their local replaces because they are
  standalone example modules, not published modules.

### Fixed

- The VitePress documentation build no longer reports dead links for the
  template directories; the template index links to the GitHub directories.

## [v0.17.0-left] - 2026-11-19

[v0.17.0-left]: https://github.com/discord-go/discord.go/compare/v0.16.1-wid...v0.17.0-left

This release fixes the DAVE leave/rejoin silence, adds repeatable live voice
scenarios, introduces multi-process shard supervision, and turns the API
coverage inventory into a classified backlog.

### Fixed

- **DAVE rejoin silence.** Add-only MLS commits now omit the `UpdatePath`,
  matching libdave/mlspp's `force_path=false`. The op 28 commit+welcome payload
  drops from roughly 2.2 KB to 1.5 KB, so Discord's voice gateway accepts the
  transition and a listener who leaves and rejoins can decrypt playback again.
  Remove, Update, and empty commits still include the path.
- **DAVE transition handling.** `OnDaveExecuteTransition` now receives the
  transition ID instead of the protocol version. Retained receive epochs are
  pruned during decrypt, and a pending local commit is distinguished from a
  peer epoch before rollback.
- **Recorder WAV output.** The recorder writes a valid `fmt ` chunk, so saved
  recordings open in standard audio tools.

### Added

- **Live voice scenarios.** `run-voice-bots.sh` selects `baseline`,
  `membership`, `reconnect`, `long`, or `failure` with
  `VOICE_TEST_SCENARIO` and verifies non-silent WAVs with FFmpeg. See
  `docs/examples/templates/voice-test-plan.md`.
- **Multi-process sharding.** The optional `shardsupervisor` package adds
  health checks, restart limits, `FileCoordinator` shard claims, and
  cross-process Identify spacing. The runnable example and sharding guide
  document the deployment boundaries.
- **Beginner examples.** Added complete welcome-message and private-ticket
  examples, plus the shard-supervisor example. CI compiles the runnable
  examples and tests the nested template modules.
- **Clean-consumer release check.** `scripts/verify-release.sh` and the Release
  consumer check workflow fetch a tagged version into a fresh Go 1.22 module
  without local replacements and compile the bot, voice, and voiceplayer
  imports.
- **Voice playback guidance.** `voiceplayer` has a compile-checked `Source`
  example; the musicbot template provides the FFmpeg/local-file adapter and
  per-guild queue without adding CGO dependencies to the core package.
- **API coverage backlog.** The scanner now handles local `itoa`, string
  parameters, and no-auth/multipart request helpers. The inventory matches
  191/250 specification operations, and `docs/api-coverage.md` classifies the
  remaining gaps and lists regression tests.
- **DAVE maintenance record.** `dave-go/PORTING.md` records the upstream
  baseline, security review log, and the nested module tag procedure.

### Changed

- Nested DAVE modules are now `dave-go/v0.2.0`, `dave-go/godave/v0.2.0`, and
  `dave-go/mls-go/v0.2.0`.
- The musicbot template accepts local media files directly, in addition to
  yt-dlp URLs and searches.
- The library version constant and README badge now report `v0.17.0-left`.

### Breaking

- Custom `godave.Session` implementations must update
  `OnDaveExecuteTransition` to accept a transition ID (`uint16`) instead of a
  protocol version.

### Compatibility

- Minimum Go version: 1.22.
- Discord API v10.
