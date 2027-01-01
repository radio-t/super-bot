package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-pkgz/requester/middleware"
	tbapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/jessevdk/go-flags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/radio-t/super-bot/app/bot/openai"
	"github.com/radio-t/super-bot/app/bot/openai/jev"
)

func TestSetJev(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		enabled    bool
		timeout    time.Duration
		wantClient bool
		wantWarn   bool
		wantErr    bool
	}{
		{"enabled with key", "fake-jev-key", true, time.Second, true, false, false},
		{"disabled with key", "fake-jev-key", false, time.Second, true, false, false},
		{"enabled without key", "", true, time.Second, false, true, false},
		{"disabled without key", "", false, time.Second, false, false, false},
		{"zero timeout", "fake-jev-key", true, 0, false, false, true},
		{"negative timeout", "fake-jev-key", true, -time.Second, false, false, true},
		{"invalid timeout without key", "", false, 0, false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&output)
			t.Cleanup(func() { log.SetOutput(previous) })
			params := openai.Params{Model: "gpt-6-luna", EnableAutoResponse: tt.enabled,
				Jev: jev.New(jev.Params{Key: "old-fake-key", Model: "jev-old", Timeout: time.Second})}

			err := setJev(&params, jev.Params{Key: tt.key, Model: "jev-test", Timeout: tt.timeout}, tt.enabled)
			if tt.wantErr {
				require.ErrorContains(t, err, "timeout")
			} else {
				require.NoError(t, err)
			}
			if tt.wantClient {
				require.True(t, params.Jev != nil)
				assert.IsType(t, &jev.Client{}, params.Jev)
			} else {
				assert.True(t, params.Jev == nil)
			}
			if tt.wantWarn {
				assert.Contains(t, output.String(), "[WARN]")
				assert.Contains(t, output.String(), "JEV_KEY")
			} else {
				assert.Empty(t, output.String())
			}
			assert.NotContains(t, output.String(), "fake-jev-key")
			assert.NotContains(t, output.String(), "old-fake-key")
			assert.Equal(t, "gpt-6-luna", params.Model)
			assert.Equal(t, tt.enabled, params.EnableAutoResponse)
		})
	}
}

func TestRedactedOpts(t *testing.T) {
	previous := opts
	t.Cleanup(func() { opts = previous })
	opts.Telegram.Token = "fake-telegram-secret"
	opts.MashapeToken = "fake-mashape-secret"
	opts.OpenAI.AuthToken = "fake-openai-secret"
	opts.UreadabilityToken = "fake-ureadability-secret"
	opts.Jev.Key = "fake-jev-secret"
	opts.Jev.Model = "jev-public-model"
	opts.OpenAI.Model = "gpt-6-luna"
	want := opts

	dump := redactedOpts()
	for _, secret := range []string{opts.Telegram.Token, opts.MashapeToken, opts.OpenAI.AuthToken, opts.UreadabilityToken, opts.Jev.Key} {
		assert.NotContains(t, dump, secret)
	}
	assert.Contains(t, dump, "jev-public-model")
	assert.Contains(t, dump, "gpt-6-luna")
	assert.Equal(t, want, opts)
}

func TestJevFlags(t *testing.T) {
	for _, mode := range []string{"defaults", "environment", "flags", "removed probability"} {
		t.Run(mode, func(t *testing.T) {
			for _, key := range []string{"JEV_KEY", "JEV_MODEL", "JEV_TIMEOUT", "OPENAI_HISTORY_SIZE", "OPENAI_MODEL", "OPENAI_MAX_TOKENS", "GO_FLAGS_COMPLETION"} {
				t.Setenv(key, "")
				require.NoError(t, os.Unsetenv(key))
			}
			for _, key := range []string{"TELEGRAM_TOKEN", "MASHAPE_TOKEN", "OPENAI_AUTH_TOKEN", "UREADABILITY_TOKEN"} {
				t.Setenv(key, "fake-test-secret")
			}
			args := []string{"--telegram.token=fake-telegram", "--telegram.group=test-group"}
			switch mode {
			case "environment":
				t.Setenv("JEV_KEY", "fake-jev-key")
				t.Setenv("JEV_MODEL", "jev-test")
				t.Setenv("JEV_TIMEOUT", "750ms")
			case "flags":
				t.Setenv("JEV_KEY", "overridden-fake-key")
				args = append(args, "--jev.key=fake-jev-key", "--jev.model=jev-test", "--jev.timeout=750ms")
			case "removed probability":
				args = append(args, "--openai.history-reply-probability=7")
			}
			parsed := opts
			_, err := flags.NewParser(&parsed, flags.None).ParseArgs(args)
			if mode == "removed probability" {
				require.ErrorContains(t, err, "unknown flag")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 10, parsed.OpenAI.HistorySize)
			if mode == "defaults" {
				assert.Equal(t, "gpt-6-luna", parsed.OpenAI.Model)
				assert.Equal(t, 3000, parsed.OpenAI.MaxTokensResponse)
				assert.Empty(t, parsed.Jev.Key)
				assert.Equal(t, "jev-1.13.0", parsed.Jev.Model)
				assert.Equal(t, 2*time.Second, parsed.Jev.Timeout)
			} else {
				assert.Equal(t, "fake-jev-key", parsed.Jev.Key)
				assert.Equal(t, "jev-test", parsed.Jev.Model)
				assert.Equal(t, 750*time.Millisecond, parsed.Jev.Timeout)
			}
		})
	}
}

func TestMakeOpenAIHttpClient_Retries(t *testing.T) {
	tests := []struct {
		name         string
		statuses     []int
		wantStatus   int
		wantRequests int
		wantTime     time.Duration
	}{
		{"success", []int{200}, 200, 1, 0},
		{"single 503", []int{503, 200}, 200, 2, 5 * time.Second},
		{"single 429", []int{429, 200}, 200, 2, 5 * time.Second},
		{"single dropped connection", []int{0, 200}, 200, 2, 5 * time.Second},
		{"lasting 500", []int{500}, 0, 2, 10 * time.Second},
		{"lasting 502", []int{502}, 0, 2, 10 * time.Second},
		{"lasting 503", []int{503}, 0, 2, 10 * time.Second},
		{"lasting 504", []int{504}, 0, 2, 10 * time.Second},
		{"bad request", []int{400}, 400, 1, 0},
		{"unauthorized", []int{401}, 401, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prevOpts, prevTransport := opts, http.DefaultTransport
			t.Cleanup(func() { opts, http.DefaultTransport = prevOpts, prevTransport })
			opts.OpenAI.Timeout = 2 * time.Minute

			synctest.Test(t, func(t *testing.T) {
				var bodies []string
				http.DefaultTransport = middleware.RoundTripperFunc(func(r *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					bodies = append(bodies, string(body))
					status := tt.statuses[min(len(bodies), len(tt.statuses))-1]
					if status == 0 {
						return nil, errors.New("connection reset")
					}
					return &http.Response{StatusCode: status, Status: http.StatusText(status), Request: r,
						Body: io.NopCloser(strings.NewReader("response"))}, nil
				})

				st := time.Now()
				resp, err := makeOpenAIHttpClient().Post("https://api.example.com", "application/json", strings.NewReader("question"))
				if tt.wantStatus == 0 {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
					defer resp.Body.Close()
					assert.Equal(t, tt.wantStatus, resp.StatusCode)
					body, err := io.ReadAll(resp.Body)
					require.NoError(t, err)
					assert.Equal(t, "response", string(body))
				}
				assert.Equal(t, tt.wantTime, time.Since(st))
				require.Len(t, bodies, tt.wantRequests)
				for _, body := range bodies {
					assert.Equal(t, "question", body)
				}
			})
		})
	}
}

func TestMakeUKeeperClient_Timeout(t *testing.T) {
	tests := []struct {
		name     string
		delay    time.Duration
		wantErr  bool
		wantTime time.Duration
	}{
		{"slow page", 50 * time.Second, false, 50 * time.Second},
		{"stuck page", 5 * time.Minute, true, time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prevOpts, prevTransport := opts, http.DefaultTransport
			t.Cleanup(func() { opts, http.DefaultTransport = prevOpts, prevTransport })
			opts.UreadabilityAPI = "https://ukeeper.example.com/api"
			opts.UreadabilityToken = "fake-token"

			synctest.Test(t, func(t *testing.T) {
				http.DefaultTransport = middleware.RoundTripperFunc(func(r *http.Request) (*http.Response, error) {
					assert.Equal(t, "ukeeper.example.com", r.URL.Host)
					assert.Equal(t, "fake-token", r.URL.Query().Get("token"))
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-time.After(tt.delay):
					}
					return &http.Response{StatusCode: http.StatusOK, Request: r,
						Body: io.NopCloser(strings.NewReader(`{"title": "some title", "content": "some text", "type": "text/html"}`))}, nil
				})

				st := time.Now()
				title, content, err := makeUKeeperClient().Get("https://example.com/article")
				assert.Equal(t, tt.wantTime, time.Since(st))
				if tt.wantErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, "some title", title)
				assert.Equal(t, "some text", content)
			})
		})
	}
}

func TestSetupLog_TelegramErrors(t *testing.T) {
	const token = "1234567:fake-telegram-token"
	tests := []struct {
		name            string
		dbg             bool
		wantLibraryLogs bool
	}{
		{"debug on", true, true},
		{"debug off", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prevStdout, prevWriter, prevFlags, prevPrefix := os.Stdout, log.Writer(), log.Flags(), log.Prefix()
			t.Cleanup(func() {
				os.Stdout = prevStdout
				log.SetOutput(prevWriter)
				log.SetFlags(prevFlags)
				log.SetPrefix(prevPrefix)
				require.NoError(t, tbapi.SetLogger(log.New(os.Stderr, "", log.LstdFlags)))
			})
			output, err := os.Create(filepath.Join(t.TempDir(), "stdout.log"))
			require.NoError(t, err)
			defer output.Close()
			os.Stdout = output
			setupLog(tt.dbg, token)

			synctest.Test(t, func(t *testing.T) {
				client := &http.Client{Transport: middleware.RoundTripperFunc(func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/getMe") {
						return &http.Response{StatusCode: http.StatusOK, Request: r,
							Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"id":1}}`))}, nil
					}
					return nil, errors.New("connection reset")
				})}
				tbAPI, err := tbapi.NewBotAPIWithClient(token, tbapi.APIEndpoint, client)
				require.NoError(t, err)

				updates := tbAPI.GetUpdatesChan(tbapi.NewUpdate(0))
				synctest.Wait()
				tbAPI.StopReceivingUpdates()
				_, ok := <-updates
				require.False(t, ok)

				_, err = tbAPI.GetChat(tbapi.ChatInfoConfig{})
				require.ErrorContains(t, err, token)
				log.Printf("[WARN] failed to get chat, %v", err)
			})

			data, err := os.ReadFile(output.Name())
			require.NoError(t, err)
			logs := string(data)
			assert.NotContains(t, logs, token)
			assert.Contains(t, logs, `failed to get chat, Post "https://api.telegram.org/bot******/getChat": connection reset`)
			if tt.wantLibraryLogs {
				assert.Contains(t, logs, `Post "https://api.telegram.org/bot******/getUpdates": connection reset`)
				assert.Contains(t, logs, "Failed to get updates, retrying in 3 seconds...")
			} else {
				assert.NotContains(t, logs, "getUpdates")
				assert.NotContains(t, logs, "Failed to get updates")
			}
		})
	}
}
