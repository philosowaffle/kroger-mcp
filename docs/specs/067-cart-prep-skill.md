# Spec: Generic cart-prep skill

**Issue:** #67
**Status:** Complete

## Problem

With Skills over MCP, kroger-mcp can ship guidance on using its tools well, so any
client that connects gets it. The repository is public, so the skill must be generic:
useful to anyone running kroger-mcp, with nothing about a particular shopper.

## Acceptance Criteria

- [x] A `kroger-cart-prep` skill is served and loadable (`TestListSkills`).
- [x] It states the API limits and the cart-only end state
      (`TestCartPrepSkill_StatesLimits`).
- [x] A test fails if a skill file contains personal markers: emails, phone numbers,
      personal paths, street addresses, links, or anything in a denylist kept outside
      the repo in `KROGER_MCP_SKILL_DENYLIST` (`TestSkills_NoPersonalMarkers`,
      `TestSkills_MarkerCheckCatches`).
- [x] The README mentions the skill and that personal workflows belong in the user's own
      client-side skills.

## Notes

- A denylist hit reports the file and line only, never the marker, because this
  repository's CI logs are public.
- The denylist runs in CI once the `checks` job passes the secret to `go test` as
  `KROGER_MCP_SKILL_DENYLIST`; until then CI checks the generic markers only. That's a
  workflow change, left to the maintainer.
- The privacy test lives in `internal/server`, not `skills/`, because `skills/` embeds
  every file in it.
- Examples use made-up generic items ("2% milk, 1 gallon").
