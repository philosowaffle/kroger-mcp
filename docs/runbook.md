# Runbook

## Prerequisites

- Go 1.26+
- Docker + Docker Compose
- Task (`go-task`): https://taskfile.dev/installation/
- A Kroger developer app: https://developer.kroger.com (see the README Quickstart)

## Local Setup

1. Clone the repo.
2. Create `.env` (gitignored) with at least `KROGER_CLIENT_ID` and
   `KROGER_CLIENT_SECRET`. See the Configuration table in `README.md`.
3. `task test` to confirm everything passes.
4. `task run` to start on `127.0.0.1:8080`, with state in `./data/`.
5. `claude mcp add --transport http kroger http://localhost:8080`

MCP auth is off unless `KROGER_MCP_OIDC_ISSUER` is set, so the server fails closed:
without auth it only listens on loopback. Setting `KROGER_MCP_ADDR` to a non-loopback
address (e.g. `:8080`) makes it refuse to start unless auth is on or
`KROGER_MCP_ALLOW_UNAUTHENTICATED=true`. See `docs/authentication.md` → Running without auth.

For the Docker path, `task docker:up` pulls and starts the published image
(compose reads `.env`). State is kept in the `kroger-data` volume. The sample
compose file publishes the port on `127.0.0.1` only and sets
`KROGER_MCP_ALLOW_UNAUTHENTICATED=true`, because inside the container the server
has to listen on `:8080`. Remove that variable once MCP auth is configured. To run
local source in Docker, uncomment `build: .` in `docker-compose.yml` and run
`docker compose up -d --build`.

## Common Tasks

See `Taskfile.yml`. Key ones:

```bash
task build         # compile to bin/kroger-mcp
task run           # go run . with .env loaded
task test          # unit + in-memory end-to-end tests
task test:integration  # live tests against the Kroger certification API
task lint          # golangci-lint (config in .golangci.yml)
task ci            # what PR Checks runs: fmt check, vet, lint, build, test
task docker:build  # build image
task docker:up     # docker compose up -d (published image)
task docker:down   # docker compose down
```

## Integration Tests

`integration/` holds tests that call a live Kroger API, gated behind the
`integration` build tag so `go test ./...` never runs them. By default they hit
the certification environment (`https://api-ce.kroger.com/v1`). They cover
locations, chains, departments and products through the client, and every
read-only tool end to end through a real MCP session.

The cart and identity APIs aren't covered: certification has no shopper
accounts, and production would mean writing to a real cart.

Run them locally with certification credentials in `.env`:

```bash
KROGER_CLIENT_ID=...       # a certification app, not your production one
KROGER_CLIENT_SECRET=...
# optional: KROGER_TEST_ZIP=45202  (zip to search near)
task test:integration
```

Without credentials the tests skip.

In CI, the `integration` job in `pr-checks.yml` runs them on every PR, once
the `checks` job (format, vet, lint, build, unit tests, Docker build) has passed. It
needs two repository secrets: `KROGER_CERT_CLIENT_ID` and
`KROGER_CERT_CLIENT_SECRET`. A repository variable `KROGER_TEST_ZIP` overrides
the default zip. If the secrets are missing (as on PRs from forks), the job
passes with a warning instead of failing. The `checks` job vets the
integration code either way, so it can't silently stop compiling.

## Releasing

Releases are automatic. When a PR merges to `main` and PR Checks passes on the
merged commit, the Release workflow reads the Conventional Commit titles since the
last `vX.Y.Z` tag and picks the version:

- a breaking change (`feat!:`, or `BREAKING CHANGE:` in a body) bumps major
- `feat` bumps minor
- `fix` or `perf` bumps patch
- anything else (`docs`, `chore`, `ci`, `test`, `refactor`) cuts no release

So the PR title's type decides the release. Every merge also publishes a `main`
image (`ghcr.io/philosowaffle/kroger-mcp:main`), release or not.

A release tags the merged commit, pushes the image (`X.Y.Z`, `X.Y`, `latest`) for
amd64 and arm64, creates the GitHub release with binaries and a `SHA256SUMS` file,
and then commits `CHANGELOG.md` to `main` in a separate job. If several PRs merge in
quick succession, only the newest commit's run releases, covering them all.

To release by hand (say, to cut a release from a `chore` merge), go to **Actions →
Release → Run workflow** with branch `main` and enter the version (`vX.Y.Z`).
Pushing a `vX.Y.Z` tag from a terminal also works.

Binaries are static (`CGO_ENABLED=0`) and built with `-trimpath`. The image ships an
SBOM and max-mode build provenance. Once the repo is public, the workflow also adds
GitHub build-provenance attestations for every binary and the image. They're skipped
while it's private, because attestations need a public repo or GitHub Enterprise Cloud.
To verify a download:

```sh
sha256sum -c SHA256SUMS --ignore-missing
gh attestation verify kroger-mcp-linux-amd64 --repo philosowaffle/kroger-mcp
gh attestation verify oci://ghcr.io/philosowaffle/kroger-mcp:vX.Y.Z --repo philosowaffle/kroger-mcp
```

Release builds stamp the tag and commit into the binary (`-ldflags -X`), so
`kroger-mcp -version` and the MCP `serverInfo.version` report e.g. `v0.1.0`;
`main` images report `main`. `task build` uses `git describe`, and a plain
`go build` reports `dev`.

A manual run fails early, before anything is published, if the version isn't
`vX.Y.Z`, the tag already exists, or it wasn't started from `main`.

The first push creates the GHCR package as **private**. Either make it public
(the package page → Package settings → Change visibility) or
`docker login ghcr.io` on the host with a PAT that has `read:packages`.

If `main` is protected, the changelog job's push fails. The release and image
are unaffected. On the `main` ruleset (Settings → Rules → Rulesets), add the
**GitHub Actions** app to the bypass list so that push still lands, or drop
that job.

## CI and dependency updates

- Every action in `.github/workflows/` is pinned to a commit SHA with a
  `# vX.Y.Z` comment. Dependabot (`.github/dependabot.yml`) opens weekly grouped
  PRs for actions, Go modules and Docker base images, and updates the SHA and
  the comment together. Don't hand-edit a pin back to a tag.
- Workflows install the newest Go 1.26 patch (`go-version: "1.26.x"`,
  `check-latest: true`) rather than the `go` line in `go.mod`, which is only the
  minimum. That way CI, govulncheck and release binaries pick up stdlib security fixes.
- golangci-lint is pinned in `pr-checks.yml`. To bump it, change the `version:`
  there and the version you run locally in the same PR.
- The **Security** workflow runs `govulncheck` on PRs, on `main` and weekly, and
  CodeQL on PRs and `main`. CodeQL is skipped while the repo is private, because
  uploading code-scanning results there needs GitHub Advanced Security.

## Telemetry

Traces and metrics are off until `OTEL_EXPORTER_OTLP_ENDPOINT` is set (see
`.env.example`); the other standard `OTEL_*` variables apply. To look at them
locally, run a collector with a UI, such as Jaeger, which takes OTLP over HTTP on
port 4318:

```sh
docker run --rm -p 16686:16686 -p 4318:4318 jaegertracing/jaeger
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://localhost:4318/v1/traces task run
```

Each MCP call is a span (`tools/call <tool>`) under its HTTP request, with
`mcp.response.size` (bytes) and `mcp.response.tokens_estimate` (bytes / 4). Metrics
go to a collector that takes them: `mcp.server.response.size` and
`mcp.server.operation.duration`, histograms by method and tool. Only the MCP endpoint
is traced; the Kroger OAuth callback is not. Without a collector,
`KROGER_MCP_LOG_LEVEL=debug` logs each call's size and duration.

## Elicitation

`kroger_login` asks the shopper through multi round-trip requests (SEP-2322, via
`internal/elicit`): when an account is already linked it first asks to replace it,
then presents the sign-in link with URL elicitation. Each question comes back as a
`tools/call` result with `"resultType": "input_required"`, `inputRequests` and a signed
`requestState`; the client asks the shopper and calls the tool again with
`inputResponses` and the same `requestState`. Nothing is kept between the calls. The
state expires after 10 minutes and holds only for the same tool and arguments.
`KROGER_MCP_ELICIT_KEY` signs it (random per process when unset; see `.env.example`).
A client that can't be asked gets the URL, and the replace warning, in the result as
before.

To see the question a running server sends (2026-07-28 protocol, `_meta` per request):

```sh
H=(-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream'
   -H 'Mcp-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: kroger_login')
META='"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{"elicitation":{"form":{},"url":{}}}}'
curl -s "${H[@]}" http://127.0.0.1:8080/ \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"kroger_login","arguments":{},'"$META"'}}'
```

Each call to `kroger_login` that hands out a link mints a single-use, 15-minute state
for the callback, so a check like this leaves one unused state behind; it expires on
its own.

### Checking elicitation reaches the client through a gateway

A gateway in front of the server must pass both halves through unchanged:

1. Call `kroger_login` through the gateway with a client that declares elicitation.
   The result must keep `resultType`, `inputRequests` and `requestState`. A gateway
   that rebuilds results often drops them, and the client then sees an empty result.
2. Answer the question. The retried call must reach the server with `inputResponses`
   and `requestState` intact; with debug logging the server logs the second
   `tools/call`. If the tool asks again every time, the gateway is dropping or
   rewriting `requestState`.
3. A client that doesn't declare elicitation, or speaks an older protocol, must get
   the URL in the result with no question. If the gateway rewrites the client's
   capabilities, every client looks like this.

If a step fails, linking still works: the client gets the URL in the result.

## Runtime State

`$KROGER_MCP_DATA_DIR/state.json` (`/data/state.json` in the container) holds the
linked shopper's access and refresh tokens and the preferred store. It is
written with mode 0600. Back it up if you don't want to relink; delete it to
unlink.

## Skills

The server publishes the skills in `skills/` over MCP (`io.modelcontextprotocol/skills`):
`skills/list` and `skills/get` for the catalog, and `resources/read` on
`skill://<name>/<path>` for each file. `skills/` holds none yet, so the extension isn't
advertised until the first one lands. Once it does, to see what a running server serves:

```sh
H=(-H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream')
curl -s "${H[@]}" http://127.0.0.1:8080/ -d '{"jsonrpc":"2.0","id":1,"method":"skills/list"}'
curl -s "${H[@]}" http://127.0.0.1:8080/ \
  -d '{"jsonrpc":"2.0","id":2,"method":"resources/read","params":{"uri":"skill://<name>/SKILL.md"}}'
```

Add `-H "Authorization: Bearer $TOKEN"` when auth is on.

### Checking skills reach the client through a gateway

An MCP gateway or proxy in front of the server (ContextForge here) may not forward
extension methods or `skill://` resources yet. Before relying on skills there, check
through the gateway's endpoint, the way the client connects:

1. `initialize`: the response's `capabilities.extensions` must include
   `io.modelcontextprotocol/skills`, next to `capabilities.resources`. If the gateway
   rebuilds capabilities, the extension is often what goes missing.
2. `skills/list` (send the gateway's `Mcp-Session-Id` header if `initialize` returned
   one): it must return the same skills, URIs, digests and sizes as the server does
   directly. A "method not found" error means the gateway doesn't forward it.
3. `resources/read` on one `skill://` URI: the content must come back unchanged. A
   gateway that namespaces or rewrites resource URIs breaks the skill's manifest.

If any step fails, connect the client to the server directly for skills, or keep the
guidance in tool descriptions until the gateway forwards them.

## Troubleshooting

**Server exits with `refusing to listen on ":8080" without auth`**
`KROGER_MCP_ADDR` isn't a loopback address and MCP auth is off. Set
`KROGER_MCP_OIDC_ISSUER` (and `KROGER_MCP_OIDC_RESOURCE`) to require OAuth, listen
on `127.0.0.1:8080`, or set `KROGER_MCP_ALLOW_UNAUTHENTICATED=true` if the network
is trusted.

**Tools say the Kroger API quota is used up (429)**
Kroger enforces per-app daily quotas. Reads retry once when Kroger asks for a short
wait; cart adds never retry. Otherwise wait for the quota to reset.

**`add_to_cart` says the account isn't linked**
Ask Claude to run `kroger_login` and open the URL. Kroger refresh tokens last
about six months. When a refresh is rejected, the server clears the link and
asks you to link again.

**Callback page says "Link expired"**
Login URLs are single-use and expire after 15 minutes. They also don't survive
a server restart, because pending states live in memory. Ask for a new one.

**Kroger shows a redirect_uri error on the login page**
`KROGER_REDIRECT_URI` must match a redirect URI on the Kroger developer app
character for character, including scheme, host, port and path.

**Callback page says something went wrong exchanging the code**
Check the logs (`docker logs kroger-mcp`) for the Kroger error. The usual cause
is a wrong client secret.

**`permission denied` writing state in Docker**
The container runs as uid 65532. Named volumes inherit the right ownership. For
a bind mount, `chown 65532:65532` the host directory.

**Product results have no price or stock**
No store was in scope. Set one with `set_preferred_location` or
`KROGER_LOCATION_ID`, or pass `location_id`.

**Claude gets 401 from the MCP endpoint (auth on)**
The server logs the exact rejection at WARN. Common causes: the token `aud`
doesn't contain `KROGER_MCP_OIDC_RESOURCE`, the provider issued an opaque token
instead of a JWT, or the issuer doesn't match. Set `KROGER_MCP_LOG_LEVEL=trace`
for per-request logs.

**Location search returns nothing with a chain filter**
`chain` has to match Kroger's chain name exactly. Ask Claude to run
`list_chains` and use a name from there.
