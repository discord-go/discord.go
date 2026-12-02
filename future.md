# Future work

These are priorities for future development, not completed features.

## REST coordination and distributed rate limits

- Continue testing concurrent requests, out-of-order responses, and changing
  server limits. Discord [exempts interaction endpoints from the bot global
  limit](https://docs.discord.com/developers/topics/rate-limits#global-rate-limit),
  but a bypass must still coordinate route and unauthenticated IP limits,
  including for custom and distributed limiters.
- Review the default global token bucket's burst behavior against production
  traffic; it does not enforce a strict rolling 50-request window.
- Test the opt-in Redis limiter with lost writes, network partitions, different
  clients, and multi-host deployments. Local tests cover a temporary outage,
  controlled replica promotion, and automatic cluster failover after verifying
  replication. `ratelimit.Store` alone does not provide atomic reservations or
  cross-process global coordination.
- Bound route mapping and bucket state growth without discarding active
  cooldowns or in-flight reservations. `MemoryStore.PruneExpired` can reclaim
  expired bucket states, but route mappings are still retained.

## Voice and MLS

- Investigate live voice packet gaps and intermittent DAVE handshake stalls,
  and compare networks and voice regions. Repeat sustained listener and
  recorder rejoin tests; see `docs/examples/templates/voice-test-results.md`.
- Continue MLS protocol and security review, including interoperability and
  commit validation. The fixes and remaining review areas are described in
  `dave-go/PORTING.md`.

## Discord API coverage

Review API changes and the coverage inventory, and add useful endpoints,
models, and tests. `Application.FlagsNewValue` exposes the full bitfield on
32-bit builds; `FlagsNew` remains platform-sized for source compatibility.

## Benchmarks

Use repeatable equivalent workloads, including complete model decoding and
representative bot traffic. Record hardware, Go version, allocations, and
multiple runs; separate CPU and request overhead from live network latency and
Discord rate limits. Exploratory comparisons are kept locally under the
ignored `benchmarks/` directory and are not part of the release.
