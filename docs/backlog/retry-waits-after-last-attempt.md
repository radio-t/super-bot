---
worth: later
where: app/main.go:makeOpenAIHttpClient
added: 2026-12-30
---
# OpenAI retry waits after the last failed attempt

The fixed-delay strategy of `go-pkgz/repeater` sleeps after every attempt, the last one included. The sleep starts
together with the attempt, so two OpenAI requests that fail at once return after 10 seconds instead of 5, and the
Telegram listener is blocked for the extra 5. An attempt that takes 5 seconds or longer costs nothing extra.

Fix with a strategy that waits only between attempts, and expect 5 seconds in the lasting-error cases of
`TestMakeOpenAIHttpClient_Retries`. Before sharing one `repeater/v2` instance here, check that its `Do` is safe for
concurrent use: the summarizer uses this client from several goroutines. Surfaced reviewing PR #179.
