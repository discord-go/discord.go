# Release verification

Before publishing a GitHub release, push any required nested DAVE, MLS and
GoDave module tags. Next push the parent `v...` tag. Tag pushes trigger both
the full **CI** workflow matrix and the **Release consumer check** workflow.
Wait for both to pass before publishing the GitHub release. The tag must be
publicly fetchable for the check to work.

The **Release consumer check** workflow uses Go 1.22 and runs
`scripts/verify-release.sh VERSION` in a fresh temporary module with
`GOWORK=off`. It imports the bot, voice and
voiceplayer packages and checks MLS, Redis limiter, and REST symbols without
local replacements. It downloads from the Git
repository directly to avoid cached negative proxy results after a new tag.
Use the exact published tag for the check.

A successful build confirms that the chosen package imports resolve and compile.
Check the full CI matrix, live voice interoperability and public module
proxy availability separately. See the
[nested module release procedure](https://github.com/discord-go/discord.go/blob/main/dave-go/PORTING.md#maintaining-and-releasing-the-port).

## Release documentation and templates

Before tagging, update the changelog, README badge, installation commands,
affected guides and the `Version` constant in `http/doc.go`. The constant
omits the leading `v`. Include migration steps for observable changes such
as redacted error fields.

Once the parent tag is available, update the three [standalone templates](examples/templates/index.md)
in a follow-up commit. In each template directory, run
`GOWORK=off go get github.com/discord-go/discord.go@VERSION` with the new
tag, then `GOWORK=off go mod tidy` and `GOWORK=off go test ./...`. This
checks the published modules without local workspace substitutions.
