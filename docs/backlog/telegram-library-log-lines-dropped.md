---
worth: yes
where: app/main.go:setupLog
added: 2026-12-30
---
# Telegram library log lines never reach the log, even with DEBUG on

`setupLog` hands the Telegram library `lgr.ToStdLogger(lgr.Default(), "DEBUG")`. `lgr.Default()` is a separate
logger that `lgr.SetupStdLogger` does not configure, so its debug level stays off and it drops every line with the
DEBUG prefix. When `GetUpdates` keeps failing, the library's "Failed to get updates, retrying in 3 seconds..." and
the error before it are lost, and nothing in the log says why the bot went quiet. Production runs with `DEBUG=1`
and is affected too.

Not a one-line fix: those errors carry the request URL, and the bot token is part of it. Hide the token first,
for example with `lgr.AddSecrets`, then route the library through the configured logger, with a test that the line
appears and the token does not. Surfaced while reviewing PR #178.
