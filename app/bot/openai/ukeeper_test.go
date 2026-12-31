package openai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUKeeperClient_Get(t *testing.T) {
	tbl := []struct {
		name            string
		response        string
		expectedTitle   string
		expectedContent string
		err             string
	}{
		{"Good content-type: text/html", `{"Content": "some Content", "Title": "some Title", "Type": "text/html"}`, "some Title", "some Content", ""},
		{"Bad content-type: image/jpeg", `{"Content": "some Content", "Title": "some Title", "Type": "image/jpeg"}`, "", "", "bad content type http://radio-t.com: image/jpeg"},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "token123", r.URL.Query().Get("token"))
				_, err := w.Write([]byte(tt.response))
				require.NoError(t, err)
			}))

			uk := UKeeperClient{
				API:    ts.URL,
				Token:  "token123",
				Client: ts.Client(),
			}

			title, content, err := uk.Get("http://radio-t.com")
			if tt.err == "" {
				assert.NoError(t, err)
			} else {
				assert.Equal(t, tt.err, err.Error())
			}
			assert.Equal(t, tt.expectedTitle, title)
			assert.Equal(t, tt.expectedContent, content)
		})
	}
}

func TestUKeeperClient_GetEscapesLink(t *testing.T) {
	tbl := []struct {
		name string
		link string
	}{
		{"several query parameters", "https://example.com/read?a=1&b=2"},
		{"plus in path", "https://example.com/CAHk-=wi4zC+Ze8e@mail.gmail.com/"},
		{"escaped characters", "https://example.com/a%2Fb?q=100%25"},
		{"semicolon", "https://example.com/read?q=x;y"},
		{"fragment", "https://example.com/read#part"},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "token123", r.URL.Query().Get("token"))
				assert.Equal(t, tt.link, r.URL.Query().Get("url"))
				_, err := w.Write([]byte(`{"Content": "some Content", "Title": "some Title", "Type": "text/html"}`))
				assert.NoError(t, err)
			}))
			defer ts.Close()

			uk := UKeeperClient{API: ts.URL, Token: "token123", Client: ts.Client()}
			_, _, err := uk.Get(tt.link)
			require.NoError(t, err)
		})
	}
}

func TestUKeeperClient_GetTransportErrorHidesToken(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	ts.Close()

	uk := UKeeperClient{API: ts.URL, Token: "token123", Client: ts.Client()}
	_, _, err := uk.Get("http://radio-t.com")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't get summary for http://radio-t.com")
	assert.NotContains(t, err.Error(), "token123")
	assert.NotContains(t, err.Error(), ts.URL)
}
