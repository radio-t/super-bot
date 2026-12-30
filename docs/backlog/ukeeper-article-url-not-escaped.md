---
worth: yes
where: app/bot/openai/ukeeper.go:Get
added: 2026-12-30
---
# article URL goes to uKeeper without escaping

`UKeeperClient.Get` puts the article link into the query string as is. For `https://example.com/read?a=1&b=2` the
`b=2` part becomes a parameter of the uKeeper request, so uKeeper gets a shortened address and the summary is of the
wrong page or fails.

Build the query with `url.Values`. Links taken from Remark comments come from an HTML `href`, where `&` can be
written as `&amp;`, so decode them before encoding. Surfaced reviewing PR #179.
