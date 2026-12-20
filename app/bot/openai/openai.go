package openai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	tokenizer "github.com/sandwich-go/gpt3-encoder"
	"github.com/sashabaranov/go-openai"

	"github.com/radio-t/super-bot/app/bot"
	"github.com/radio-t/super-bot/app/bot/openai/jev"
)

//go:generate moq --out mocks/openai_client.go --pkg mocks --skip-ensure . openAIClient:OpenAIClient
//go:generate moq --out mocks/jev_client.go --pkg mocks --skip-ensure . jevClient:JevClient

// openAIClient is interface for OpenAI client with the possibility to mock it
type openAIClient interface {
	CreateChatCompletion(context.Context, openai.ChatCompletionRequest) (openai.ChatCompletionResponse, error)
}

type jevClient interface {
	Ask(ctx context.Context, state any, questions map[string]jev.Question) (jev.Response, error)
}

// Params contains parameters for OpenAI bot
type Params struct {
	AuthToken          string
	MaxTokensResponse  int // hard limit for the response tokens, reasoning tokens included for reasoning models
	MaxTokensRequest   int // max request length in tokens
	MaxSymbolsRequest  int // fallback: Max request length in symbols, if tokenizer was failed
	Prompt             string
	EnableAutoResponse bool
	HistorySize        int
	Model              string
	ReasoningEffort    string // reasoning_effort for reasoning models, values depend on the model; empty means API default
	// Jev decides whether to reply automatically; nil disables unsolicited replies.
	Jev jevClient
}

// OpenAI bot, returns responses from ChatGPT via OpenAI API
type OpenAI struct {
	client openAIClient

	params    Params
	superUser bot.SuperUser

	history    LimitedMessageHistory
	autoLimits autoReplyLimits

	nowFn  func() time.Time // for testing
	lastDT time.Time
}

const cooldownDuration = 5 * time.Minute

// errEmptyResponse reports a completion with no text: autoReplyPrompt asks for one when there is
// nothing useful to say, and a reasoning model returns one when reasoning used the whole token limit
var errEmptyResponse = errors.New("empty response")

// NewOpenAI makes a bot for ChatGPT
func NewOpenAI(params Params, httpClient *http.Client, superUser bot.SuperUser) *OpenAI {
	log.Printf("[INFO] OpenAI bot with github.com/sashabaranov/go-openai, Prompt=%s, max=%d. Auto response is %v",
		params.Prompt, params.MaxTokensResponse, params.EnableAutoResponse)

	openAIConfig := openai.DefaultConfig(params.AuthToken)
	openAIConfig.HTTPClient = httpClient
	client := openai.NewClientWithConfig(openAIConfig)
	history := NewLimitedMessageHistory(params.HistorySize)

	return &OpenAI{client: client, params: params, superUser: superUser,
		history: history, nowFn: time.Now}
}

// OnMessage pass msg to all bots and collects responses
func (o *OpenAI) OnMessage(msg bot.Message) (response bot.Response) {
	if msg.ChatID < 0 {
		o.history.Add(msg)
	}

	ok, reqText := o.request(msg.Text)
	if ok {
		return o.answerDirect(msg, reqText)
	}
	return o.autoReply(msg)
}

func (o *OpenAI) autoReply(msg bot.Message) bot.Response {
	if !o.params.EnableAutoResponse || o.params.Jev == nil || msg.ChatID >= 0 || msg.Text == "idle" || len(msg.Text) < 8 {
		return bot.Response{}
	}
	now := o.nowFn()
	if !o.autoLimits.allowed(now) {
		return bot.Response{}
	}
	snapshot := o.history.snapshot(msg, now)
	if snapshot.oversized {
		return bot.Response{}
	}
	o.autoLimits.noteJevCall(now)
	if !o.shouldJoin(snapshot) {
		return bot.Response{}
	}
	response, err := o.chatGPTRequestWithHistory(snapshot, autoReplyPrompt)
	if errors.Is(err, errEmptyResponse) {
		log.Printf("[DEBUG] no auto reply, %v", err)
		return bot.Response{}
	}
	if err != nil {
		log.Printf("[WARN] failed to make context request to ChatGPT error=%v", err)
		return bot.Response{}
	}
	o.autoLimits.mark(o.nowFn())
	log.Printf("[DEBUG] OpenAI bot answer with history: %q", response)
	return bot.Response{Text: response, Send: true, ReplyTo: msg.ID}
}

func (o *OpenAI) answerDirect(msg bot.Message, reqText string) bot.Response {
	if ok, banMessage := o.checkRequest(msg, reqText); !ok {
		return bot.Response{
			Text:        banMessage,
			Send:        true,
			BanInterval: time.Hour,
			User:        msg.From,
			ReplyTo:     msg.ID, // reply to the message
		}
	}

	// use chatGPTRequestWithHistoryAndFocus to include history while focusing on the current question
	responseAI, err := o.chatGPTRequestWithHistoryAndFocus(o.history.snapshot(msg, o.nowFn()), reqText, "Answer the question directly in at most 50 words. Provide concrete information only. Do not praise, do not editorialize, do not add follow-up questions, do not invite further chat. No emojis, neutral tone.")
	if err != nil {
		log.Printf("[WARN] failed to make request to ChatGPT, error=%v", err)
		// return a more informative response about API errors to super users
		if o.superUser.IsSuper(msg.From.Username) {
			apiErrMsg := "OpenAI API error occurred. Please check logs for details."
			return bot.Response{
				Text:    apiErrMsg,
				Send:    true,
				ReplyTo: msg.ID,
			}
		}
		return bot.Response{}
	}

	if ok, banMessage := o.checkResponseAI(msg.From.Username, responseAI); !ok {
		return bot.Response{
			Text:        banMessage,
			Send:        true,
			BanInterval: time.Hour,
			User:        msg.From,
			ReplyTo:     msg.ID, // reply to the message
		}
	}

	if !o.superUser.IsSuper(msg.From.Username) {
		o.lastDT = o.nowFn() // don't update lastDT for super users
	}

	log.Printf("[DEBUG] next request to ChatGPT can be made after %s, in %d minutes",
		o.lastDT.Add(cooldownDuration), int(cooldownDuration.Minutes()-time.Since(o.lastDT).Minutes()))
	return bot.Response{
		Text:    responseAI,
		Send:    true,
		ReplyTo: msg.ID, // reply to the message
	}
}

func (o *OpenAI) request(text string) (react bool, reqText string) {
	textLowerCase := strings.ToLower(text)
	for _, prefix := range o.ReactOn() {
		if strings.HasPrefix(textLowerCase, prefix) {
			return true, strings.TrimSpace(text[len(prefix):])
		}
	}
	return false, ""
}

func (o *OpenAI) checkRequest(msg bot.Message, text string) (ok bool, banMessage string) {
	if o.superUser.IsSuper(msg.From.Username) {
		return true, ""
	}

	username := UserNameOrDisplayName(msg)

	wtfContains := bot.WTFSteroidChecker{Message: text}

	if wtfContains.ContainsWTF() {
		log.Printf("[WARN] OpenAI bot has wtf request, %s banned", username)
		reason := "Вы знаете правила"
		return false, fmt.Sprintf("%s\n%s получает бан на 1 час.", reason, username)
	}

	if o.nowFn().Sub(o.lastDT) < cooldownDuration {
		log.Printf("[WARN] OpenAI bot is too busy, last request was %s ago, %s banned", time.Since(o.lastDT), username)
		reason := fmt.Sprintf("Слишком много запросов, следующий запрос можно будет сделать через %d минут.",
			int(cooldownDuration.Minutes()-time.Since(o.lastDT).Minutes()))

		return false, fmt.Sprintf("%s\n%s получает бан на 1 час.", reason, username)
	}

	return true, ""
}

func (o *OpenAI) checkResponseAI(username, responseAI string) (ok bool, banMessage string) {
	if o.superUser.IsSuper(username) {
		return true, ""
	}

	wtfContains := bot.WTFSteroidChecker{Message: responseAI}

	if wtfContains.ContainsWTF() {
		log.Printf("[WARN] OpenAI bot response contains wtf, User %s banned", username)
		return false, fmt.Sprintf("@%s выиграл в лотерею и получает бан на 1 час.", username)
	}

	return true, ""
}

// Help returns help message
func (o *OpenAI) Help() string {
	return bot.GenHelpMsg(o.ReactOn(), "Спросите что-нибудь у ChatGPT")
}

func (o *OpenAI) chatGPTRequest(request, userPrompt, sysPrompt string) (response string, err error) {
	// reduce the request to MaxTokensRequest tokens, or MaxSymbolsRequest bytes if the tokenizer fails
	reduceRequest := func(text string) (result string) {
		// defaultReducer is a fallback if tokenizer fails
		defaultReducer := func(text string) (result string) {
			if len(text) <= o.params.MaxSymbolsRequest {
				return text
			}

			return text[:o.params.MaxSymbolsRequest]
		}

		encoder, err := tokenizer.NewEncoder()
		if err != nil {
			log.Printf("[WARN] Can't init tokenizer: %v", err)
			return defaultReducer(text)
		}

		tokens, err := encoder.Encode(text)
		if err != nil {
			log.Printf("[WARN] Can't encode request: %v", err)
			return defaultReducer(text)
		}

		if len(tokens) <= o.params.MaxTokensRequest {
			return text
		}

		return encoder.Decode(tokens[:o.params.MaxTokensRequest])
	}

	r := request
	if userPrompt != "" {
		r = userPrompt + ".\n" + request
	}

	r = reduceRequest(r)

	return o.chatGPTRequestInternal([]openai.ChatCompletionMessage{
		{
			Role:    openai.ChatMessageRoleSystem,
			Content: sysPrompt,
		},
		{
			Role:    openai.ChatMessageRoleUser,
			Content: r,
		},
	})
}

func (o *OpenAI) chatGPTRequestWithHistory(s historySnapshot, sysPrompt string) (response string, err error) {
	return o.chatGPTRequestInternal(s.chatMessages(sysPrompt, s.current.text.value))
}

// chatGPTRequestWithHistoryAndFocus works like chatGPTRequest but includes conversation history
// while making the current message more prominent for focused responses
func (o *OpenAI) chatGPTRequestWithHistoryAndFocus(s historySnapshot, reqText, sysPrompt string) (response string, err error) {
	if o.params.Prompt != "" {
		reqText = o.params.Prompt + ".\n" + reqText
	}
	sysPrompt += " Use the conversation history for context, but focus on responding to the latest message."
	return o.chatGPTRequestInternal(s.chatMessages(sysPrompt, reqText))
}

func (o *OpenAI) chatGPTRequestInternal(messages []openai.ChatCompletionMessage) (response string, err error) {
	req := openai.ChatCompletionRequest{
		Model:    o.params.Model,
		Messages: messages,
	}
	// reasoning models (o1, o3, o4, gpt-5, gpt-6) require max_completion_tokens; others use max_tokens
	if isReasoningModel(o.params.Model) {
		req.MaxCompletionTokens = o.params.MaxTokensResponse
		if o.params.ReasoningEffort != "" {
			req.ReasoningEffort = o.params.ReasoningEffort
		}
	} else {
		// max_tokens is deprecated upstream but still accepted for non-reasoning models;
		// switching to max_completion_tokens would change the request the bot sends
		req.MaxTokens = o.params.MaxTokensResponse //nolint:staticcheck // deliberate, see above
	}
	resp, err := o.client.CreateChatCompletion(context.Background(), req)
	if err != nil {
		// message content stays out of the error: callers log it, and it carries chat text and authors
		return "", fmt.Errorf("OpenAI request failed, model: %s, messages: %d, max_tokens: %d: %w",
			o.params.Model, len(messages), o.params.MaxTokensResponse, err)
	}
	// openAI platform supports to return multiple chat completion choices
	// but we use only the first one
	// https://platform.openai.com/docs/api-reference/chat/create#chat/create-n
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("no choices in response")
	}
	choice := resp.Choices[0]
	if strings.TrimSpace(choice.Message.Content) == "" {
		return "", fmt.Errorf("%w, model: %s, finish_reason: %s", errEmptyResponse, o.params.Model, choice.FinishReason)
	}

	return choice.Message.Content, nil
}

// Summary returns summary of the text
func (o *OpenAI) Summary(text string) (response string, err error) {
	return o.chatGPTRequest(text, "", "Make a short summary, up to 50 words, followed by a list of bullet points. Each bullet point is limited to 50 words, up to 7 in total. All in markdown format and translated to russian:\n")
}

// ReactOn keys
func (o *OpenAI) ReactOn() []string {
	return []string{"chat!", "gpt!", "ai!", "чат!"}
}

// CreateChatCompletion exposes the underlying openai.CreateChatCompletion method
func (o *OpenAI) CreateChatCompletion(ctx context.Context, req openai.ChatCompletionRequest) (openai.ChatCompletionResponse, error) {
	resp, err := o.client.CreateChatCompletion(ctx, req)
	if err != nil {
		return openai.ChatCompletionResponse{}, fmt.Errorf("failed to create chat completion: %w", err)
	}
	return resp, nil
}

// isReasoningModel reports whether the model requires max_completion_tokens
// instead of max_tokens. Covers o1/o3/o4 reasoning models and the gpt-5/gpt-6 families.
func isReasoningModel(model string) bool {
	m := strings.ToLower(model)
	return strings.HasPrefix(m, "o1") ||
		strings.HasPrefix(m, "o3") ||
		strings.HasPrefix(m, "o4") ||
		strings.Contains(m, "gpt-5") ||
		strings.Contains(m, "gpt-6")
}

// UserNameOrDisplayName username or display name or "пользователь"
func UserNameOrDisplayName(msg bot.Message) string {
	username := ""
	if msg.From.Username != "" {
		username = "@" + msg.From.Username
	}
	if username == "" && msg.From.DisplayName != "" {
		username = msg.From.DisplayName
	}
	if username == "" {
		username = "пользователь"
	}

	return strings.TrimSpace(username)
}
