---
worth: later
where: app/events/telegram.go:Do
added: 2026-12-24
---
# an active activity limit also blocks spam moderation

When `botActivityBan` returns true, `Do` continues to the next update before it handles the ban and the
deletion a bot asked for. While the overall limit is active, a message flagged by the spam filter stays in the
group and its sender is not banned. If the spam message itself triggers the limit, the sender gets only the
short restriction of that limit.

It needs the spam filter enabled, and the production compose file does not enable it. Fix before turning the
filter on: run the requested spam ban and deletion even when a limit suppresses ordinary bot replies. That
changes which action wins, so it was kept out of the fix that surfaced it.
