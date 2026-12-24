---
worth: later
where: app/events/telegram.go:applyBan
added: 2026-12-24
---
# a failed warning cancels the activity restriction

`applyBan` posts the warning first and returns when the send fails, so the restriction is never requested.
`Terminator.check` has already recorded the ban, so the same limiter does not retry while the limit is active.
The bot stops answering, but the user is not restricted.

It needs a Telegram send failure at that exact moment, so it is rare. Fix: log the failed warning and still
request the restriction.
