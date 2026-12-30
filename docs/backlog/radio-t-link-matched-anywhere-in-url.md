---
worth: later
where: app/bot/openai/summary.go:GetSummariesByMessage
added: 2026-12-30
---
# any link containing radio-t.com is taken for our own page

`GetSummariesByMessage` looks for `radio-t.com` anywhere in the link, so an article such as
`https://example.com/story?ref=radio-t.com` is treated as a Radio-T page, does not match the prep page format and
gets no summary. `getLink` in `app/bot/openai/remark.go` has the same check and drops such links from comments.

Compare the parsed hostname with `radio-t.com` and its subdomains in both places. Surfaced reviewing PR #179.
