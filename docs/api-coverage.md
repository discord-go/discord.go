# Discord API Coverage Inventory

The scheduled **API coverage inventory** workflow downloads Discord's standard
OpenAPI file and compares its REST method/path pairs with requests detected in
this repository's `rest` and `oauth2` packages. The `oauth2` scanner converts
full Discord API URLs and package-level URL constants into API-relative paths;
non-API URLs such as the OAuth2 authorization page are not treated as REST
operations. Run the same report locally with:

```sh
go run ./scripts/api_coverage
```

For an offline fixture or a saved specification, pass
`--spec path/to/openapi.json`. The report also shows exact-name matches between
OpenAPI schemas and exported Go structs. That name comparison is only a review
hint: it does not establish field parity, account for intentional aliases, or
verify routes built dynamically, Gateway events, or semantic behavior.

Discord describes its OpenAPI specification as a public preview that may change
without notice and may contain inaccuracies. Use the
[Discord developer documentation](https://discord.com/developers/docs) as the
authority when the specification conflicts with it. This inventory is a way to
find review candidates, not a completeness guarantee.

## Current inventory

The inventory currently identifies **227 exact matches out of 250** operations
in Discord's preview specification, and 232 statically detected REST operations.
These are scanner matches, not a percentage of implemented functionality.
The review backlog below explains known detection limitations and candidate
endpoints. Run the inventory for the latest results.

## Review backlog

The remaining 23 unmatched operations fall into these categories.

### Detection limitations

- **Pin path alias:** the REST helpers use
  `/channels/{}/messages/pins` and `/channels/{}/messages/pins/{}`, while the
  preview specification lists `/channels/{}/pins` and `/channels/{}/pins/{}`.
  Compare against the current Discord documentation before changing either
  side; this is an alias, not a missing endpoint.
- **Dynamic routes:** routes assembled through helpers outside the recognized
  set, or through values that are not statically resolvable, are reported as
  missing. Add a scanner test when a real route is found this way.

### Genuine missing endpoints

None at the last inventory run against the preview specification; all
general-bot endpoints previously tracked here (scheduled-event exceptions, user
counts, and exception users; guild join requests; new-member welcome; thread
search; application lookup, update, and attachment upload; group-DM recipient
add/remove; and current-user application entitlements) have helpers in `rest`.

### Out of scope

- Lobby operations (`/lobbies/...`) and partner-SDK operations
  (`/partner-sdk/...`) are partner-only APIs. Confirm authentication and
  product scope before adding them to a general bot library.

### Model matching

Exact-name schema comparison misses renamed and shared types. Compare selected
fields and nullability manually before asserting parity. The current report
matches 11 of 542 schemas by exact name; that number is not a model-coverage
metric.

## Regression checks

`scripts/api_coverage/main_test.go` protects the scanner patterns that keep the
inventory honest:

- `TestRestOperationsFindsRepresentativeRoutes` runs the scanner over the real
  `rest` package and asserts representative routes, including the poll-answer
  route, invite deletion, webhook token access, interaction callbacks, widget
  settings, incident actions, and computed permission lookups.
- `TestOAuth2OperationsFindsRepresentativeRoutes` runs the scanner over the real
  `oauth2` package and asserts the authorization-info, application,
  authorization-token, and token-revocation routes.
- `TestOAuth2OperationsFindsURLConstantsAndAbsoluteURLs` covers URL constants
  and full API URLs, and checks that non-API authorization URLs are ignored.
- `TestRestOperationsFindsLocalItoaRoute` covers `rest.itoa`.
- `TestRestOperationsFindsStringParameterRoute` covers raw string parameters.
- `TestRestOperationsFindsNoAuthRoute` covers `RequestNoAuth`.
- `TestRestOperationsFindsEscapedReaction` covers `url.PathEscape` and query
  helpers.

The scheduled job fails if the inventory command fails. The report depends on
Discord's preview specification and network availability; a failed download is
not evidence of a change in API coverage. A drop in the exact-match count
without a corresponding source change is a scanner regression and should be
investigated before the report is accepted.
