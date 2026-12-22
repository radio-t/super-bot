---
worth: yes
where: app/bot/duckduckgo.go:OnMessage
added: 2026-12-22
---
# ddg! requests send an unused Mashape token to DuckDuckGo

`Duck.OnMessage` sets `X-Mashape-Key` from `MASHAPE_TOKEN` on every request, but the request goes straight to
api.duckduckgo.com, not through Mashape (now Kong). DuckDuckGo ignores the header, so the only effect is that a
credential issued by another service goes to it with every `ddg!` or `??` message. Whether the token is still
valid is unknown.

Fix: remove the header, the `mashapeKey` field and `NewDuck` parameter, the `--mashape` option with its redaction in
`app/main.go`, and the `MASHAPE_TOKEN` line in README. An unused variable left in the deployment's compose file
is harmless; drop it there separately. Found reviewing #174.
