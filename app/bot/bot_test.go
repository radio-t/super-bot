package bot

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenHelpMsg(t *testing.T) {
	require.Equal(t, "cmd _– description_\n", GenHelpMsg([]string{"cmd"}, "description"))
}

func TestMultiBotHelp(t *testing.T) {
	b1 := &InterfaceMock{HelpFunc: func() string {
		return "b1 help"
	}}
	b2 := &InterfaceMock{HelpFunc: func() string {
		return "b2 help"
	}}

	// must return concatenated b1 and b2 without space
	// line formatting only in GenHelpMsg()
	require.Equal(t, "b1 help\nb2 help\n", MultiBot{b1, b2}.Help())
}

func TestMultiBotReactsOnHelp(t *testing.T) {
	b := &InterfaceMock{
		ReactOnFunc: func() []string {
			return []string{"help"}
		},
		HelpFunc: func() string {
			return "help"
		},
	}

	mb := MultiBot{b}
	resp := mb.OnMessage(Message{Text: "help"})

	require.True(t, resp.Send)
	require.Equal(t, "help\n", resp.Text)
}

func TestMultiBotCombinesAllBotResponses(t *testing.T) {
	msg := Message{Text: "cmd"}

	b1 := &InterfaceMock{
		ReactOnFunc:   func() []string { return []string{"cmd"} },
		OnMessageFunc: func(m Message) Response { return Response{Send: true, Text: "b1 resp", ReplyTo: 789} },
	}
	b2 := &InterfaceMock{
		ReactOnFunc:   func() []string { return []string{"cmd"} },
		OnMessageFunc: func(m Message) Response { return Response{Send: true, Text: "b2 resp", DeleteReplyTo: true} },
	}

	mb := MultiBot{b1, b2}
	resp := mb.OnMessage(msg)
	t.Logf("resp: %+v", resp)

	require.True(t, resp.Send)
	parts := strings.Split(resp.Text, "\n")
	require.Len(t, parts, 2)
	require.Contains(t, parts, "b1 resp")
	require.Contains(t, parts, "b2 resp")
	assert.Equal(t, 789, resp.ReplyTo)
	assert.True(t, resp.DeleteReplyTo)
}

func TestMultiBotKeepsLongestBanOwnerAndSyncsReplyTo(t *testing.T) {
	started := make(chan struct{})
	longUser := User{ID: 1, Username: "alice"}
	shortUser := User{ID: 2, Username: "bob"}

	b1 := &InterfaceMock{
		ReactOnFunc: func() []string { return []string{"cmd"} },
		OnMessageFunc: func(m Message) Response {
			close(started)
			return Response{
				Send:        true,
				Text:        "long ban",
				ReplyTo:     101,
				BanInterval: time.Hour,
				User:        longUser,
				ChannelID:   10,
			}
		},
	}
	b2 := &InterfaceMock{
		ReactOnFunc: func() []string { return []string{"cmd"} },
		OnMessageFunc: func(m Message) Response {
			<-started
			time.Sleep(15 * time.Millisecond)
			return Response{
				Send:        true,
				Text:        "short ban",
				ReplyTo:     202,
				BanInterval: time.Minute,
				User:        shortUser,
				ChannelID:   20,
			}
		},
	}

	resp := MultiBot{b1, b2}.OnMessage(Message{Text: "cmd"})
	require.True(t, resp.Send)
	assert.Equal(t, time.Hour, resp.BanInterval)
	assert.Equal(t, longUser, resp.User)
	assert.Equal(t, int64(10), resp.ChannelID)
	assert.Contains(t, []int{101, 202}, resp.ReplyTo)
}
