module github.com/radio-t/super-bot

go 1.26.0

// keep listeners on plain TCP: Go enables Multipath TCP on Linux listen sockets by default since 1.24,
// and the demonstrated CVE-2026-98432 exploit goes through MPTCP; GODEBUG=multipathtcp=2 at run time restores it
godebug multipathtcp=0

require (
	github.com/go-pkgz/lcw/v2 v2.1.5
	github.com/go-pkgz/lgr v0.14.2
	github.com/go-pkgz/notify v1.7.0
	github.com/go-pkgz/repeater v1.2.0
	github.com/go-pkgz/requester v0.5.2
	github.com/go-pkgz/syncs v1.4.0
	github.com/go-telegram-bot-api/telegram-bot-api/v5 v5.5.1
	github.com/jessevdk/go-flags v1.6.1
	github.com/sandwich-go/gpt3-encoder v0.0.0-20230203030618-cd99729dd0dd
	github.com/sashabaranov/go-openai v1.44.0
	github.com/stretchr/testify v1.12.1
	golang.org/x/text v0.45.0
	golang.org/x/time v0.16.0
)

require (
	github.com/aymerick/douceur v0.2.0 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dlclark/regexp2 v1.12.0 // indirect
	github.com/go-pkgz/email v0.9.1 // indirect
	github.com/go-pkgz/repeater/v2 v2.3.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/gorilla/css v1.0.1 // indirect
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/hashicorp/golang-lru/v2 v2.0.7 // indirect
	github.com/microcosm-cc/bluemonday v1.0.27 // indirect
	github.com/redis/go-redis/v9 v9.23.0 // indirect; held back, v9.24.1 adds 10 MB to the binary
	github.com/samber/lo v1.53.0 // indirect
	github.com/slack-go/slack v0.36.0 // indirect
	github.com/stretchr/objx v0.9.0 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)
