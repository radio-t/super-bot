package openai

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-pkgz/lcw/v2"
	"github.com/radio-t/super-bot/app/bot/openai/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func genTestRemarkComment(user, text string, score int) remarkComment {
	return remarkComment{
		ParentID: "0",
		Text:     text,
		User: struct {
			Name     string `json:"name"`
			Admin    bool   `json:"admin"`
			Verified bool   `json:"verified,omitempty"`
		}{Name: user, Admin: false, Verified: true},
		Score: score,
	}
}

func TestSummarizer_GetSummariesByMessage(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "Summary: " + text, nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	summaries, err := s.GetSummariesByMessage("some message blah https://example.theme.com")
	assert.NoError(t, err)

	require.Equal(t, 1, len(summaries))
	assert.Equal(t, "<b>Title ABC</b>\n\nSummary: Title ABC - Content https://example.theme.com", summaries[0])

	assert.Equal(t, 1, len(os.SummaryCalls()))
	assert.Equal(t, 0, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 1, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessageRemark(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			c1 := genTestRemarkComment("User1", "some message blah <a href=\"https://example.user1.com\">Link</a>", 2)
			c2 := genTestRemarkComment("User2", "some message blah <a href=\"https://example.user2.com\">Link</a>", 1)
			return []string{c1.render(), c2.render()}, []string{c1.getLink(), c2.getLink()}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "Summary: " + text, nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	summaries, err := s.GetSummariesByMessage("some message blah https://radio-t.com/p/2023/04/04/prep-853/")
	assert.NoError(t, err)

	require.Equal(t, 2, len(summaries))
	assert.Equal(t, "[1/2] <b>+2</b> от <b>User1</b>\n<i>some message blah <a href=\"https://example.user1.com\">Link</a></i>\n\n<b>Title ABC</b>\n\nSummary: Title ABC - Content https://example.user1.com", summaries[0])
	assert.Equal(t, "[2/2] <b>+1</b> от <b>User2</b>\n<i>some message blah <a href=\"https://example.user2.com\">Link</a></i>\n\n<b>Title ABC</b>\n\nSummary: Title ABC - Content https://example.user2.com", summaries[1])

	assert.Equal(t, 2, len(os.SummaryCalls()))
	assert.Equal(t, 1, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 2, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessage_ErrorNoLink(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "Summary: " + text, nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	_, err = s.GetSummariesByMessage("some message blah")
	assert.Error(t, err)

	assert.Equal(t, 0, len(os.SummaryCalls()))
	assert.Equal(t, 0, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 0, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessage_ErrorSummary(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "", fmt.Errorf("some error")
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	_, err = s.GetSummariesByMessage("some message blah https://example.theme.com")
	assert.Error(t, err)

	assert.Equal(t, 1, len(os.SummaryCalls()))
	assert.Equal(t, 0, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 1, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessage_ErrorBadRadiotLink(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "", fmt.Errorf("some error")
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	_, err = s.GetSummariesByMessage("some message blah https://radio-t.com/about/")
	assert.Error(t, err)

	assert.Equal(t, 0, len(os.SummaryCalls()))
	assert.Equal(t, 0, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 0, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessage_ErrorGetComments(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, fmt.Errorf("some error")
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "", fmt.Errorf("some error")
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	_, err = s.GetSummariesByMessage("some message blah https://radio-t.com/p/2023/04/04/prep-853/")
	assert.Error(t, err)

	assert.Equal(t, 0, len(os.SummaryCalls()))
	assert.Equal(t, 1, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 0, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByMessage_ErrorGetContent(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "", "", fmt.Errorf("some error")
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			return []string{}, []string{}, fmt.Errorf("some error")
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "", nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	_, err = s.GetSummariesByMessage("some message blah https://example.theme.com")
	assert.Error(t, err)

	assert.Equal(t, 0, len(os.SummaryCalls()))
	assert.Equal(t, 0, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, 1, len(uk.GetCalls()))
}

func TestSummarizer_GetSummariesByRemarkLink(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content " + link, nil
		},
	}

	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			c1 := genTestRemarkComment("User1", "some message blah <a href=\"https://example.user1.com\">Link</a>", 2)
			c2 := genTestRemarkComment("User2", "some message blah <a href=\"https://example.user2.com\">Link</a>", 1)
			return []string{c1.render(), c2.render()}, []string{c1.getLink(), c2.getLink()}, nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) {
			return "Summary: " + text, nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		remark:        rc,
		uKeeper:       uk,
		cache:         cache,
		threads:       1,
		debug:         false,
	}

	summaries, err := s.GetSummariesByRemarkLink("https://radio-t.com/p/2023/04/04/prep-853/")
	assert.NoError(t, err)

	require.Equal(t, 2, len(summaries))
	assert.Equal(t, "[1/2] <b>+2</b> от <b>User1</b>\n<i>some message blah <a href=\"https://example.user1.com\">Link</a></i>\n\n<b>Title ABC</b>\n\nSummary: Title ABC - Content https://example.user1.com", summaries[0])
	assert.Equal(t, "[2/2] <b>+1</b> от <b>User2</b>\n<i>some message blah <a href=\"https://example.user2.com\">Link</a></i>\n\n<b>Title ABC</b>\n\nSummary: Title ABC - Content https://example.user2.com", summaries[1])

	require.Equal(t, 2, len(uk.GetCalls()))
	// parallel execution may change order of calls
	expected := []string{
		"https://example.user1.com",
		"https://example.user2.com",
	}
	actual := make([]string, 0)
	for _, call := range uk.GetCalls() {
		actual = append(actual, call.Link)
	}
	assert.ElementsMatch(t, expected, actual)

	require.Equal(t, 2, len(os.SummaryCalls()))
	// parallel execution may change order of calls
	expected = []string{
		"Title ABC - Content https://example.user1.com",
		"Title ABC - Content https://example.user2.com",
	}
	actual = make([]string, 0)
	for _, call := range os.SummaryCalls() {
		actual = append(actual, call.Text)
	}
	assert.ElementsMatch(t, expected, actual)

	assert.Equal(t, 1, len(rc.GetTopCommentsCalls()))
	assert.Equal(t, "https://radio-t.com/p/2023/04/04/prep-853/", rc.GetTopCommentsCalls()[0].RemarkLink)
}

func TestSummarizer_GetSummariesByRemarkLink_TopCommentsOnly(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) { return "Title", "Content " + link, nil },
	}
	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(string) (comments []string, links []string, err error) {
			for i := 1; i <= 7; i++ {
				comments = append(comments, fmt.Sprintf("comment %d", i))
				links = append(links, fmt.Sprintf("https://example.com/%d", i))
			}
			return comments, links, nil
		},
	}
	os := &mocks.OpenAISummary{
		SummaryFunc: func(text string) (summary string, err error) { return "Summary: " + text, nil },
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	s := Summarizer{openAISummary: os, remark: rc, uKeeper: uk, cache: cache, threads: 1}

	summaries, err := s.GetSummariesByRemarkLink("https://radio-t.com/p/2023/04/04/prep-853/")
	require.NoError(t, err)
	require.Len(t, summaries, 5)
	assert.Contains(t, summaries[0], "[1/7] comment 1")
	assert.Contains(t, summaries[4], "[5/7] comment 5")

	var fetched []string
	for _, call := range uk.GetCalls() {
		fetched = append(fetched, call.Link)
	}
	assert.ElementsMatch(t, []string{"https://example.com/1", "https://example.com/2", "https://example.com/3",
		"https://example.com/4", "https://example.com/5"}, fetched)
	assert.Len(t, os.SummaryCalls(), 5)
}

func TestSummarizer_Summary(t *testing.T) {
	uc := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "Title ABC", "Content CBA", nil
		},
	}

	os := &mocks.OpenAISummary{
		SummaryFunc: func(link string) (content string, err error) {
			return "Summary ABC", nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	assert.NoError(t, err)
	s := Summarizer{
		openAISummary: os,
		uKeeper:       uc,
		cache:         cache,
		debug:         false,
	}

	summary, err := s.Summary("https://radio-t.com")
	assert.NoError(t, err)
	assert.Equal(t, "<b>Title ABC</b>\n\nSummary ABC", summary)

	require.Equal(t, 1, len(uc.GetCalls()))
	assert.Equal(t, "https://radio-t.com", uc.GetCalls()[0].Link)
	require.Equal(t, 1, len(os.SummaryCalls()))
	assert.Equal(t, "Title ABC - Content CBA", os.SummaryCalls()[0].Text)
}

func TestSummaryItem_Render(t *testing.T) {
	tbl := []struct {
		name     string
		title    string
		content  string
		expected string
	}{
		{"Good", "Title ABC", "Content CBA", "<b>Title ABC</b>\n\nContent CBA"},
		{"Bad: empty title", "", "Content CBA", ""},
		{"Bad: empty content", "Title ABC", "", ""},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			si := summaryItem{
				Title:   tt.title,
				Content: tt.content,
			}

			assert.Equal(t, tt.expected, si.render())
		})
	}
}

func TestSummaryItem_RenderMarkdown(t *testing.T) {
	// model output in the shape the bot posted as raw markdown
	content := "Loop Engineering строит автономные циклы, которые создают изменения, измеряют результат и исправляют ошибки.\n\n" +
		"- **Ограничивайте поток:** при переполненной очереди PR или избытке конфликтов приостанавливайте цикл.\n" +
		"- **Разделяйте ответственность:** закрепляйте за каждым циклом конкретные выходные данные.\n" +
		"- **Назначайте одну цель:** у каждого цикла должна быть одна ясная измеримая задача."
	expected := "<b>Principles of Loop Engineering</b>\n\n" +
		"Loop Engineering строит автономные циклы, которые создают изменения, измеряют результат и исправляют ошибки.\n\n" +
		"• <b>Ограничивайте поток:</b> при переполненной очереди PR или избытке конфликтов приостанавливайте цикл.\n" +
		"• <b>Разделяйте ответственность:</b> закрепляйте за каждым циклом конкретные выходные данные.\n" +
		"• <b>Назначайте одну цель:</b> у каждого цикла должна быть одна ясная измеримая задача."

	si := summaryItem{Title: "Principles of Loop Engineering", Content: content}
	assert.Equal(t, expected, si.render())
}

func TestMarkdownToTelegramHTML(t *testing.T) {
	tbl := []struct {
		name     string
		in       string
		expected string
	}{
		{"plain text", "Content CBA", "Content CBA"},
		{"bold", "a **bold** b", "a <b>bold</b> b"},
		{"two bolds on a line", "**a** and **b**", "<b>a</b> and <b>b</b>"},
		{"dash, star and plus bullets", "- one\n* two\n+ three", "• one\n• two\n• three"},
		{"nested bullet keeps indent", "- one\n  - two", "• one\n  • two"},
		{"heading", "## Итоги", "<b>Итоги</b>"},
		{"heading with bold inside", "### **Итоги** недели ###", "<b>Итоги недели</b>"},
		{"hash without space is not a heading", "#golang news", "#golang news"},
		{"inline code", "run `go test`", "run <code>go test</code>"},
		{"bold markers inside code stay literal", "use `**x**` here", "use <code>**x**</code> here"},
		{"code inside bold splits the bold", "**call `f()` now**", "<b>call </b><code>f()</code><b> now</b>"},
		{"bold made of code only", "**`f()`**", "<code>f()</code>"},
		{"heading with code", "## Use `go test`", "<b>Use </b><code>go test</code>"},
		{"unpaired bold in heading stays", "## Python ** operator", "<b>Python ** operator</b>"},
		{"html is escaped", "<script>alert(1)</script> & co", "&lt;script&gt;alert(1)&lt;/script&gt; &amp; co"},
		{"html inside bold is escaped", "**<i>x</i>**", "<b>&lt;i&gt;x&lt;/i&gt;</b>"},
		{"html inside code is escaped", "`<b>`", "<code>&lt;b&gt;</code>"},
		{"unpaired bold stays literal", "a **b c", "a **b c"},
		{"bold does not cross lines", "**a\nb**", "**a\nb**"},
		{"spaced markers are not bold", "2 ** 3 ** 4", "2 ** 3 ** 4"},
		{"single stars and underscores stay", "a * b * c, snake_case_name", "a * b * c, snake_case_name"},
		{"unpaired backtick stays", "a ` b", "a ` b"},
		{"nul bytes are dropped", "a\x000\x00b", "a0b"},
	}

	for _, tt := range tbl {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, markdownToTelegramHTML(tt.in))
		})
	}
}

func TestSummarizer_GetSummariesByRemarkLink_SummaryErrorNotPosted(t *testing.T) {
	uk := &mocks.UKeeperClient{
		GetFunc: func(link string) (title, content string, err error) {
			return "", "", fmt.Errorf("can't get summary for %s: dial tcp: secret details", link)
		},
	}
	rc := &mocks.RemarkClient{
		GetTopCommentsFunc: func(remarkLink string) (comments []string, links []string, err error) {
			c := genTestRemarkComment("User1", "some message blah <a href=\"https://example.user1.com\">Link</a>", 2)
			return []string{c.render()}, []string{c.getLink()}, nil
		},
	}

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	s := Summarizer{openAISummary: &mocks.OpenAISummary{}, remark: rc, uKeeper: uk, cache: cache, threads: 1}

	summaries, err := s.GetSummariesByRemarkLink("https://radio-t.com/p/2023/04/04/prep-853/")
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	assert.Equal(t, "[1/1] <b>+2</b> от <b>User1</b>\n<i>some message blah <a href=\"https://example.user1.com\">Link</a></i>\n\nError: can't get summary", summaries[0])
}

func TestSummarizer_BackupRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())

	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	item := summaryItem{Title: "Title ABC", Content: "Content CBA"}
	_, err = cache.Get("https://example.com", func() (summaryItem, error) { return item, nil })
	require.NoError(t, err)
	require.NoError(t, saveBackup(cache))

	restored, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	require.NoError(t, loadBackup(restored))
	got, err := restored.Get("https://example.com", func() (summaryItem, error) { return summaryItem{}, nil })
	require.NoError(t, err)
	assert.Equal(t, item, got)
}

func TestLoadBackup_SkipsEmptySummaries(t *testing.T) {
	// regression: restoring an empty summary suppressed retries for that link until cache expiry
	t.Chdir(t.TempDir())
	data := `{"Summaries":{"empty":{"Title":"title","Content":""},"full":{"Title":"title","Content":"content"}}}`
	require.NoError(t, os.WriteFile("cache_openai.json", []byte(data), 0o600))
	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10))
	require.NoError(t, err)

	require.NoError(t, loadBackup(cache))
	assert.ElementsMatch(t, []string{"full"}, cache.Keys())
}

func TestSaveBackup_Concurrent(t *testing.T) {
	t.Chdir(t.TempDir())
	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(100))
	require.NoError(t, err)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			key := fmt.Sprintf("link-%d", i)
			_, _ = cache.Get(key, func() (summaryItem, error) {
				return summaryItem{Title: key, Content: strings.Repeat("summary text ", 200)}, nil
			})
			assert.NoError(t, saveBackup(cache))
		})
	}
	wg.Wait()

	restored, err := lcw.NewExpirableCache(o.MaxKeys(100))
	require.NoError(t, err)
	require.NoError(t, loadBackup(restored))
	assert.Len(t, restored.Keys(), 20)
}

func TestSummarizer_Summary_NoTitle(t *testing.T) {
	// regression: a page without a title rendered as nothing and stayed cached for 12 hours
	uc := &mocks.UKeeperClient{GetFunc: func(string) (title, content string, err error) { return "", "Content CBA", nil }}
	os := &mocks.OpenAISummary{SummaryFunc: func(string) (string, error) { return "Summary ABC", nil }}
	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	s := Summarizer{openAISummary: os, uKeeper: uc, cache: cache}

	summary, err := s.Summary("https://radio-t.com/p/1")
	require.NoError(t, err)
	assert.Equal(t, "<b>https://radio-t.com/p/1</b>\n\nSummary ABC", summary)
	require.Len(t, os.SummaryCalls(), 1)
	assert.Equal(t, " - Content CBA", os.SummaryCalls()[0].Text)
}

func TestSummarizer_Summary_NoContent(t *testing.T) {
	for name, blank := range map[string]string{"empty": "", "whitespace only": " \n\t\u00a0"} {
		t.Run(name, func(t *testing.T) {
			content := blank
			uc := &mocks.UKeeperClient{GetFunc: func(string) (string, string, error) { return "Title ABC", content, nil }}
			os := &mocks.OpenAISummary{SummaryFunc: func(string) (string, error) { return "Summary ABC", nil }}
			o := lcw.NewOpts[summaryItem]()
			cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
			require.NoError(t, err)
			s := Summarizer{openAISummary: os, uKeeper: uc, cache: cache}

			messages, err := s.GetSummariesByMessage("⚠ topic https://example.com/post")
			require.ErrorContains(t, err, "no text content for https://example.com/post")
			assert.Equal(t, []string{"https://example.com/post"}, messages)
			assert.Empty(t, os.SummaryCalls())

			content = "Content CBA"
			messages, err = s.GetSummariesByMessage("⚠ topic https://example.com/post")
			require.NoError(t, err, "the error must not be cached")
			assert.Equal(t, []string{"<b>Title ABC</b>\n\nSummary ABC"}, messages)
			assert.Len(t, uc.GetCalls(), 2)
			assert.Len(t, os.SummaryCalls(), 1)
		})
	}
}

func TestSummarizer_GetSummariesByRemarkLink_NoContent(t *testing.T) {
	uk := &mocks.UKeeperClient{GetFunc: func(string) (string, string, error) { return "Title ABC", "", nil }}
	rc := &mocks.RemarkClient{GetTopCommentsFunc: func(string) (comments, links []string, err error) {
		return []string{"comment"}, []string{"https://example.com/post"}, nil
	}}
	os := &mocks.OpenAISummary{SummaryFunc: func(string) (string, error) { return "Summary ABC", nil }}
	o := lcw.NewOpts[summaryItem]()
	cache, err := lcw.NewExpirableCache(o.MaxKeys(10), o.TTL(time.Hour))
	require.NoError(t, err)
	s := Summarizer{openAISummary: os, remark: rc, uKeeper: uk, cache: cache, threads: 1}

	summaries, err := s.GetSummariesByRemarkLink("https://radio-t.com/p/2023/04/04/prep-853/")
	require.NoError(t, err)
	assert.Equal(t, []string{"[1/1] comment\n\nError: can't get summary"}, summaries)
	assert.Empty(t, os.SummaryCalls())
}
