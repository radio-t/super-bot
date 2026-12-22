package bot

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// Podcasts search bot, returns search result via site-api see https://radio-t.com/api-docs/
// GET /search?q=text-to-search&skip=10&limit=5, example: : https://radio-t.com/site-api/search?q=mongo&limit=10
type Podcasts struct {
	client     HTTPClient
	siteAPI    string
	maxResults int
}

type siteAPIResp struct {
	URL        string    `json:"url"`
	Title      string    `json:"title"`
	Date       time.Time `json:"date"`
	Categories []string  `json:"categories"`
	Image      string    `json:"image,omitempty"`
	FileName   string    `json:"file_name,omitempty"`
	ShowNotes  string    `json:"show_notes,omitempty"`
	Body       string    `json:"body"`
	ShowNum    int       `json:"show_num,omitempty"`
}

// NewPodcasts makes new Podcasts bot
func NewPodcasts(client HTTPClient, api string, maxResults int) *Podcasts {
	log.Printf("[INFO] podcasts bot with api %s", api)
	return &Podcasts{client: client, siteAPI: api, maxResults: maxResults}
}

// Help returns help message
func (p *Podcasts) Help() string {
	return GenHelpMsg(p.ReactOn(), "искать в описаниях подкастов, например: search! lambda")
}

// OnMessage returns result of search via https://radio-t.com/site-api/search?
func (p *Podcasts) OnMessage(msg Message) (response Response) {

	defer func() { // to catch possible panics from potentially dangerous makeBotResponse
		if r := recover(); r != nil {
			response.Text = ""
			response.Send = false
		}
	}()

	ok, reqText := p.request(msg.Text)
	if !ok || reqText == "" {
		return Response{}
	}

	for _, query := range p.queries(reqText) {
		sr, err := p.search(query)
		if err != nil {
			log.Printf("[WARN] podcasts search failed, %v", err)
			return Response{}
		}
		if text := p.makeBotResponse(sr, reqText); text != "" {
			return Response{Text: text, Send: true}
		}
	}
	return Response{Text: fmt.Sprintf("ничего не нашел на запрос %q", reqText), Send: true}
}

// queries makes site-api searches for the text: the whole phrase, then all of its words in any place.
// words are quoted, otherwise site-api matches any one of them. the second search is needed because
// site-api looks in html, where a link inside the phrase breaks it.
func (p *Podcasts) queries(text string) []string {
	text = strings.ReplaceAll(text, "&", "&amp;")
	res := []string{`"` + text + `"`}

	var words []string
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '.' || r == '-' }) {
		if w = strings.Trim(w, `,:!?…"'«»“”‘’()`); w != "" {
			words = append(words, `"`+w+`"`)
		}
	}
	if q := strings.Join(words, " "); q != "" && q != res[0] {
		res = append(res, q)
	}
	return res
}

// search returns the latest episodes matching the query
func (p *Podcasts) search(query string) ([]siteAPIResp, error) {
	reqURL := fmt.Sprintf("%s/search?limit=%d&q=%s", p.siteAPI, p.maxResults, url.QueryEscape(query))
	req, err := http.NewRequest("GET", reqURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("failed to make request %s: %w", reqURL, err)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request %s: %w", reqURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request %s returned %s", reqURL, resp.Status)
	}

	sr := []siteAPIResp{}
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, fmt.Errorf("failed to parse response from %s: %w", reqURL, err)
	}
	return sr, nil
}

// makeBotResponse lists the notes containing reqText, empty if there are none
func (p *Podcasts) makeBotResponse(sr []siteAPIResp, reqText string) string {

	makeRepLine := func(nl noteWithLink) string {
		if nl.link != "" {
			return fmt.Sprintf("[%s](%s)", nl.text, nl.link)
		}
		return nl.text
	}

	var res strings.Builder
	for _, s := range sr {
		nls := p.notesWithLinks(s)
		nlsStr := ""
		for _, nl := range nls {

			noteText := strings.Join(strings.Fields(nl.text), " ") // notes may have double and non-breaking spaces
			if strings.Contains(strings.ToLower(noteText), strings.ToLower(reqText)) {
				nlsStr += "●  " + makeRepLine(nl) + "\n"
				continue
			}

			if strings.Contains(strings.ToLower(nl.link), strings.ToLower(reqText)) {
				nlsStr += "○  " + makeRepLine(nl) + "\n"
				continue
			}
		}

		if nlsStr != "" {
			fmt.Fprintf(&res, "[Радио-Т #%d](%s) _%s_\n", s.ShowNum, s.URL, s.Date.Format("02 Jan 06"))
			res.WriteString(nlsStr)
			res.WriteString("\n")
		}
	}
	return res.String()
}

type noteWithLink struct {
	text string
	link string
}

// linRe is a matching regex for links from href
var linkRe = regexp.MustCompile(`<a\s+(?:[^>]*?\s+)?href="([^"]*)"`)

// notesWithLinks gets notes and matching links from body
func (p *Podcasts) notesWithLinks(s siteAPIResp) (res []noteWithLink) {

	// show notes may start with multiple \n, strip them all
	showNotes := s.ShowNotes
	for range 10 {
		showNotes = strings.TrimPrefix(showNotes, "\n")
	}

	notes := strings.Split(showNotes, "\n")
	links := strings.Split(s.Body, "<li>")[1:] // we don't care what the 0 element was, links starts with <li>
	for i, note := range notes {
		if strings.Contains(note, " лог чата") || strings.Contains(note, "Темы наших слушателей") {
			break
		}
		nl := noteWithLink{text: note}
		if i < len(links) {
			ll := linkRe.FindStringSubmatch(links[i])
			if len(ll) >= 2 {
				nl.link = ll[1]
			}
		}
		res = append(res, nl)
	}
	return res
}

func (p *Podcasts) request(text string) (react bool, reqText string) {

	for _, prefix := range p.ReactOn() {
		if after, ok := strings.CutPrefix(text, prefix); ok {
			return true, strings.Join(strings.Fields(after), " ")
		}
	}
	return false, ""
}

// ReactOn keys
func (p *Podcasts) ReactOn() []string {
	return []string{"search!", "подкаст!"}
}
