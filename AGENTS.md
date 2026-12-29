# Leopanel — agent notes

Lightweight self-hosted navigation panel: Go single binary + SQLite +
embedded Vue 3 frontend. Read this before editing.

## Interface rules

- Dense use of space, but information is shown completely: nothing
  truncated, clipped, half-height, or hidden inside a card. Hover
  tooltips overflow the card and show the full text.
- Mobile parity is part of every change, not a follow-up. Check desktop
  and mobile widths, every widget size/density the change touches
  (widget sizes are 1x1 / 2x1 / 2x2 / 4x2 — there is no 1x2), post-click
  states, and empty/null data before calling it done. Desktop rules must
  not leak into mobile layouts.
- Text stays readable over light and dark wallpapers.
- Controls show their true state (a select-all box reflects reality);
  creation flows offer what editing flows offer.
- Configuration is graphical, never hand-written JSON. Actions take
  effect on click where the platform allows it.
- Expand/collapse, loading, and navigation preserve the user's place:
  reserve final layout (skeletons, fixed heights), keep scroll and page
  state, never reload from zero.
- Same data agrees on every surface, from one source; stale data is
  labelled stale. Long operations show an honest intermediate state
  (submitted → confirming → settled), retrying only on real failure.
- Card addresses are just 局域网 plus 其他 rows the user can add/remove;
  the system auto-classifies and labels each address by value. Same-device
  container cards reference tickable IP labels defined once in Settings
  instead of repeating IPs per card.
- Usage figures use only 万 / 亿 / 千亿 as units.

## Architecture rules

- Single account, no guest mode. Reminders are in-panel only.
- A new capability is not done until its MCP surface matches: check MCP
  parity, read-only-token limits, and write-only credentials (secrets are
  never echoed back) in the same round.
- Custom CSS is allowed; custom JS is not. No third-party-JS micro-app
  framework.
- Credentials and tokens are stored hashed/encrypted as the existing code
  does; never log or return secret values.
- Preserve code the maintainer wrote; pull latest before editing and keep
  existing logic intact unless the task changes it.

## Delivery

- A passing build is not evidence the interface works. Say plainly when
  checking was geometric/static rather than a real-device look, and list
  what to verify on phone and desktop.
- When one instance of a bug class is found (clipped card, null-data
  white screen, unreadable text), sweep every surface sharing it in the
  same round instead of fixing only the reported spot.
