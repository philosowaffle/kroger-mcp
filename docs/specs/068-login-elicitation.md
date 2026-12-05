# Spec: kroger_login via URL-mode elicitation with re-link confirmation

**Issue:** #68
**Status:** Complete

## Problem

`kroger_login` returned a single-use URL in its result and, when an account was
already linked, a warning in the result text. Claude had to pass the URL on and the
shopper had no direct say before a new link was handed out. Elicitation lets the
client present the link itself and lets the server ask before replacing a link.

## Acceptance Criteria

- [x] Re-link asks for confirmation naming the linked profile; decline (or cancel)
  leaves the current link alone
  (`TestKrogerLogin_Elicitation/re-link_declined_keeps_the_current_link`,
  `.../re-link_canceled_keeps_the_current_link`)
- [x] The login link is presented through URL-mode elicitation, not in the result
  (`.../first_link_via_URL_elicitation`, `.../re-link_confirmed,_then_link_opened`,
  `.../first_link,_link_declined`, `.../re-link,_link_declined`)
- [x] Fallback unchanged for clients without elicitation: URL and replace warning in
  the result (`.../no_elicitation:_URL_and_warning_as_before`,
  `TestKrogerLogin_WarnsWhenReplacingLink`)
- [x] Partial support: a form-only client confirms, then gets the URL in the result;
  a URL-only client gets the replace notice in the link's message
  (`.../form_only:_confirm,_then_URL_in_result`, `.../URL_only:_replace_notice_in_the_link`)

## Notes

- Brings in the template's `internal/elicit` (synced to go-mcp-template `b4241bb`:
  `internal/elicit`, `docs/process.md`, `.github/template-manifest`,
  `.github/template-sync.md`, `.template-version`, and `KROGER_MCP_ELICIT_KEY` in
  `.env.example`). `server.New()` creates the gate once and passes it to the account
  tools.
- Two questions can share one tool call (confirm, then link), but the gate binds its
  signed state to a single question. So each retry first checks whether it answers
  the link; a link is only ever asked after the confirmation passed or wasn't needed,
  so a verified link answer settles the call. Otherwise the call works through the
  confirmation, mints the URL and asks for the link.
- The URL is minted only when it's about to be handed out, so a declined re-link
  leaves no pending sign-in state behind.
- `kroger_login` output gains `status`: `url` (URL in the result), `opened` (the
  shopper chose to open the link) or `declined`. `opened` only means the page was
  opened; `kroger_auth_status` confirms the link.
