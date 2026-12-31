package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-pkgz/lcw/v2"
	"github.com/go-pkgz/syncs"
	tbapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

//go:generate moq --out mocks/openai_summary.go --pkg mocks --skip-ensure . openAISummary:OpenAISummary
//go:generate moq --out mocks/remark.go --pkg mocks --skip-ensure . remarkCommentsGetter:RemarkClient
//go:generate moq --out mocks/ukeeper.go --pkg mocks --skip-ensure . uKeeperGetter:UKeeperClient

// Summarizer is a helper for summarizing articles by links
type Summarizer struct {
	openAISummary openAISummary
	remark        remarkCommentsGetter
	uKeeper       uKeeperGetter

	// cache is using to optimize `Summary` calls (generating summary by link)
	// in debug mode cache is dumped to local file
	cache lcw.LoadingCache[summaryItem]

	threads int
	debug   bool
}

type uKeeperGetter interface {
	Get(link string) (title, content string, err error)
}

type remarkCommentsGetter interface {
	GetTopComments(remarkLink string) (comments []string, links []string, err error)
}

type openAISummary interface {
	Summary(text string) (response string, err error)
}

// NewSummarizer creates new summarizer object
// If debug is true, it loads cache from file
func NewSummarizer(openAISummary openAISummary, remark remarkCommentsGetter, uKeeper uKeeperGetter, threads int, debug bool) Summarizer {
	o := lcw.NewOpts[summaryItem]()
	cache, _ := lcw.NewExpirableCache(o.MaxKeys(100), o.TTL(time.Hour*12))

	if debug {
		err := loadBackup(cache)
		if err != nil {
			log.Printf("[WARN] can't apply backup: %v", err)
		}
	}

	return Summarizer{
		openAISummary: openAISummary,
		remark:        remark,
		uKeeper:       uKeeper,
		cache:         cache,
		threads:       threads,
		debug:         debug,
	}
}

// GetSummariesByMessage returns one article summary or summaries for the top Remark comments
func (s Summarizer) GetSummariesByMessage(message string) (messages []string, err error) {
	link, err := getLink(message)
	if err != nil {
		return []string{link}, err
	}

	// if link is a remark link on radio-t.com, then we need to links by comments
	if strings.Contains(link, "radio-t.com") {
		err = matchRemarkLink(link)
		if err != nil {
			return []string{link}, err
		}
		return s.GetSummariesByRemarkLink(link)
	}

	summary, err := s.Summary(link)
	if err != nil {
		return []string{link}, err
	}
	messages = append(messages, summary)

	return messages, nil
}

func getLink(message string) (link string, err error) {
	re := regexp.MustCompile(`https?://[^\s"'<>]+`)
	link = re.FindString(message)

	log.Printf("[DEBUG] Link found: %s", link)

	if link == "" {
		return "", fmt.Errorf("no link found in message: %s", message)
	}

	return link, nil
}

func matchRemarkLink(remarkLink string) error {
	re := regexp.MustCompile(`https?://radio-t\.com/p/[^\s"'<>]+/prep-\d+/`)
	if re.MatchString(remarkLink) {
		return nil
	}

	return fmt.Errorf("radio-t link doesn't fit to format: %s", remarkLink) // ignore radio-t.com links
}

const maxRemarkSummaries = 5

// GetSummariesByRemarkLink returns summaries for the top comments by the remark link, up to maxRemarkSummaries
func (s Summarizer) GetSummariesByRemarkLink(remarkLink string) (messages []string, err error) {
	comments, links, err := s.remark.GetTopComments(remarkLink)
	if err != nil {
		return []string{}, fmt.Errorf("can't get comments: %w", err)
	}

	var mutex = &sync.Mutex{}
	withLock := func(f func()) {
		mutex.Lock()
		defer mutex.Unlock()
		f()
	}

	total := len(comments)
	comments = comments[:min(total, maxRemarkSummaries)]
	messages = make([]string, len(comments))
	swg := syncs.NewSizedGroup(s.threads)
	for i, c := range comments {
		taskNum := i
		withLock(func() {
			messages[taskNum] += fmt.Sprintf("[%d/%d] %s", i+1, total, c)
		})

		link := links[taskNum]
		log.Printf("[DEBUG] Get summary %d %s", i, link)
		if link == "" {
			continue
		}

		swg.Go(func(context.Context) {
			summary, err := s.Summary(link)
			if err != nil {
				log.Printf("[WARN] can't get summary for %s: %v", link, err)
				withLock(func() {
					messages[taskNum] += "\n\nError: can't get summary"
				})
				return
			}

			withLock(func() {
				messages[taskNum] += fmt.Sprintf("\n\n%s", summary)
			})
		})
	}
	swg.Wait()

	return messages, nil
}

// Summary returns summary for link
// It uses cache for links that was already summarized
// If debug is true, it saves cache to file
// Important: this isn't thread safe
func (s Summarizer) Summary(link string) (summary string, err error) {
	item, err := s.cache.Get(link, func() (summaryItem, error) { return s.summaryInternal(link) })
	if err != nil {
		return "", fmt.Errorf("failed to get summary from cache: %w", err)
	}

	if s.debug {
		err := saveBackup(s.cache)
		if err != nil {
			log.Printf("[WARN] can't save backup: %v", err)
		}
	}

	return item.render(), nil
}

func (s Summarizer) summaryInternal(link string) (item summaryItem, err error) {
	log.Printf("[DEBUG] summary for link:%s", link)

	title, content, err := s.uKeeper.Get(link)
	if err != nil {
		return summaryItem{}, fmt.Errorf("can't get content for %s: %w", link, err)
	}
	if strings.TrimSpace(content) == "" {
		return summaryItem{}, fmt.Errorf("no text content for %s", link)
	}

	res, err := s.openAISummary.Summary(title + " - " + content)
	if err != nil {
		return summaryItem{}, fmt.Errorf("can't get summary for %s: %w", link, err)
	}

	if title == "" {
		title = link // an item without a title renders as nothing
	}
	result := summaryItem{
		Title:   title,
		Content: res,
	}

	return result, nil
}

type summaryItem struct {
	Title   string `json:"Title"`
	Content string `json:"Content"`
}

// render telegram message
func (s summaryItem) render() string {
	if s.isEmpty() {
		return ""
	}

	title := tbapi.EscapeText(tbapi.ModeHTML, s.Title)
	content := markdownToTelegramHTML(s.Content)
	return fmt.Sprintf("<b>%s</b>\n\n%s", title, content)
}

var (
	mdCodeSpanRe    = regexp.MustCompile("`([^`\n]+)`")
	mdBoldRe        = regexp.MustCompile(`\*\*([^\s*](?:[^*\n]*?[^\s*])?)\*\*`)
	mdHeadingRe     = regexp.MustCompile(`^#{1,6}\s+(.+?)(?:\s+#+)?\s*$`)
	mdBulletRe      = regexp.MustCompile(`^(\s*)[-*+]\s+`)
	mdPlaceholderRe = regexp.MustCompile("\x00(\\d+)\x00")
)

// markdownToTelegramHTML converts the markdown subset the summary model writes
// (bold, headings, bullet lists and inline code) into telegram HTML.
// the text is escaped first, so the only tags in the result are the ones added here,
// and markers without a pair stay as literal text
func markdownToTelegramHTML(text string) string {
	text = strings.ReplaceAll(text, "\x00", "") // NUL delimits code span placeholders
	text = tbapi.EscapeText(tbapi.ModeHTML, text)
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = markdownLineToTelegramHTML(line)
	}
	return strings.Join(lines, "\n")
}

// markdownLineToTelegramHTML converts one escaped line. inline code spans are swapped
// for placeholders first, so markers inside them are not converted and no tag lands inside <code>
func markdownLineToTelegramHTML(line string) string {
	var codeSpans []string
	line = mdCodeSpanRe.ReplaceAllStringFunc(line, func(m string) string {
		codeSpans = append(codeSpans, "<code>"+m[1:len(m)-1]+"</code>")
		return "\x00" + strconv.Itoa(len(codeSpans)-1) + "\x00"
	})

	if m := mdHeadingRe.FindStringSubmatch(line); m != nil {
		line = boldHTML(mdBoldRe.ReplaceAllString(m[1], "$1"))
	} else {
		line = mdBulletRe.ReplaceAllString(line, "${1}• ")
		line = mdBoldRe.ReplaceAllStringFunc(line, func(m string) string { return boldHTML(m[2 : len(m)-2]) })
	}

	return mdPlaceholderRe.ReplaceAllStringFunc(line, func(m string) string {
		idx, err := strconv.Atoi(m[1 : len(m)-1])
		if err != nil || idx >= len(codeSpans) {
			return ""
		}
		return codeSpans[idx]
	})
}

// boldHTML wraps text in <b>, closing the tag around code span placeholders,
// because telegram does not allow code entities inside other entities
func boldHTML(text string) string {
	text = mdPlaceholderRe.ReplaceAllString(text, "</b>$0<b>")
	return strings.ReplaceAll("<b>"+text+"</b>", "<b></b>", "")
}

func (s summaryItem) isEmpty() bool {
	return s.Title == "" || s.Content == ""
}

// loadBackup loads cache from local file in debug mode
func loadBackup(cache lcw.LoadingCache[summaryItem]) error {
	type LocalCache struct {
		Summaries map[string]summaryItem `json:"Summaries"`
	}

	lc := LocalCache{
		Summaries: make(map[string]summaryItem),
	}

	data, err := os.ReadFile("cache_openai.json")
	if err != nil {
		return fmt.Errorf("can't open cache file, %v", err)
	}
	if err := json.Unmarshal(data, &lc); err != nil {
		return fmt.Errorf("can't unmarshal cache file, %v", err)
	}

	for k, v := range lc.Summaries {
		if v.isEmpty() {
			continue
		}
		_, _ = cache.Get(k, func() (summaryItem, error) { return v, nil })
	}

	return nil
}

// backupLock serializes saveBackup calls from concurrent summarizer goroutines, which share one file
var backupLock sync.Mutex

// saveBackup saves cache to local file in debug mode
func saveBackup(cache lcw.LoadingCache[summaryItem]) error {
	type LocalCache struct {
		Summaries map[string]summaryItem `json:"Summaries"`
	}

	lc := LocalCache{
		Summaries: make(map[string]summaryItem),
	}

	backupLock.Lock()
	defer backupLock.Unlock()
	for _, k := range cache.Keys() {
		// peek, not get: a key that expired after Keys would be reloaded as an empty summary
		if v, ok := cache.Peek(k); ok && !v.isEmpty() {
			lc.Summaries[k] = v
		}
	}

	data, err := json.Marshal(lc)
	if err != nil {
		return fmt.Errorf("failed to marshal cache: %w", err)
	}

	if err := os.WriteFile("cache_openai.json", data, 0o600); err != nil {
		return fmt.Errorf("failed to write cache file: %w", err)
	}
	return nil
}
