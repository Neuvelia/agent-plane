package model

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// ReplyReason says why a response holds no reply that may be applied.
type ReplyReason string

// Reply reasons.
const (
	ReplyInvalid    ReplyReason = "invalid_response"
	ReplyNoChoice   ReplyReason = "no_choice"
	ReplyChoices    ReplyReason = "several_choices"
	ReplyToolCalls  ReplyReason = "tool_calls"
	ReplyTruncated  ReplyReason = "truncated"
	ReplyUnfinished ReplyReason = "not_finished"
	ReplyEmpty      ReplyReason = "empty_reply"
)

// ReplyError is a response that must not be applied. Usage is what the provider
// still returned, because such a call was made and may be billed. It holds no
// provider text.
type ReplyError struct {
	Reason ReplyReason
	Usage  *agent.UsageMetadata
}

// Error renders the reason.
func (e *ReplyError) Error() string { return "model response: " + string(e.Reason) }

// Completion is the reply text for Apply and the usage the provider returned.
// Nil usage means none was returned.
type Completion struct {
	Reply string
	Usage *agent.UsageMetadata
}

type wireResponse struct {
	Model   json.RawMessage `json:"model"`
	Usage   json.RawMessage `json:"usage"`
	Choices []wireChoice    `json:"choices"`
}

type wireChoice struct {
	FinishReason *string `json:"finish_reason"`
	Message      struct {
		Content      *string           `json:"content"`
		ToolCalls    []json.RawMessage `json:"tool_calls"`
		FunctionCall json.RawMessage   `json:"function_call"`
	} `json:"message"`
}

// parseResponse reads one chat completion response. Only a single choice that
// the provider says it finished ("stop") yields a reply.
func parseResponse(body []byte) (Completion, error) {
	var response wireResponse
	if !utf8.Valid(body) || json.Unmarshal(body, &response) != nil {
		return Completion{}, &ReplyError{Reason: ReplyInvalid}
	}
	usage := parseUsage(response.Usage, modelName(response.Model))
	reply, reason := replyOf(response.Choices)
	if reason == "" && inventedRune(reply, body) {
		reason = ReplyInvalid
	}
	if reason != "" {
		return Completion{Usage: usage}, &ReplyError{Reason: reason, Usage: usage}
	}
	return Completion{Reply: reply, Usage: usage}, nil
}

func replyOf(choices []wireChoice) (string, ReplyReason) {
	switch {
	case len(choices) == 0:
		return "", ReplyNoChoice
	case len(choices) > 1:
		return "", ReplyChoices
	}
	message := choices[0].Message
	if reason := finishReason(choices[0]); reason != "" {
		return "", reason
	}
	if message.Content == nil || strings.TrimSpace(*message.Content) == "" {
		return "", ReplyEmpty
	}
	return *message.Content, ""
}

// finishReason refuses a choice that calls a tool or that the provider does not
// say it finished.
func finishReason(choice wireChoice) ReplyReason {
	finish, call := "", string(choice.Message.FunctionCall)
	if choice.FinishReason != nil {
		finish = *choice.FinishReason
	}
	switch {
	case len(choice.Message.ToolCalls) > 0 || call != "" && call != "null" || finish == "tool_calls":
		return ReplyToolCalls
	case finish == "length":
		return ReplyTruncated
	case finish != "stop":
		return ReplyUnfinished
	}
	return ""
}

// inventedRune reports a replacement character that the body does not spell: the
// JSON decoder put it in place of a broken escape, so the text is not what the
// model sent.
func inventedRune(reply string, body []byte) bool {
	return strings.ContainsRune(reply, utf8.RuneError) &&
		!bytes.ContainsRune(body, utf8.RuneError) && !bytes.Contains(bytes.ToLower(body), []byte(`\ufffd`))
}

// Bounds beyond which a provider's number is not believed.
const (
	maxTokens    = 1 << 40
	maxCost      = 1e9
	maxCostBytes = 32
	maxModelName = 256
)

func modelName(raw json.RawMessage) *string {
	var name string
	if json.Unmarshal(raw, &name) != nil || !validModelName(name) {
		return nil
	}
	return &name
}

func validModelName(name string) bool {
	return name != "" && len(name) <= maxModelName && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// parseUsage keeps the fields that are believable and leaves the others absent,
// never zero (F3.10-AC1). Without a token count or a cost there is no usage.
func parseUsage(raw json.RawMessage, model *string) *agent.UsageMetadata {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	usage := &agent.UsageMetadata{
		InputTokens:  tokenCount(fields["prompt_tokens"]),
		OutputTokens: tokenCount(fields["completion_tokens"]),
		ProviderCost: costText(fields["cost"]),
	}
	if usage.InputTokens == nil && usage.OutputTokens == nil && usage.ProviderCost == nil {
		return nil
	}
	if usage.ProviderCost != nil {
		usage.Currency = currencyCode(fields["currency"])
	}
	usage.ModelName = model
	return usage
}

// tokenCount accepts a non-negative integer literal.
func tokenCount(raw json.RawMessage) *int64 {
	n, err := strconv.ParseUint(string(raw), 10, 64) // refuses any sign, -0 too
	if err != nil || n > maxTokens {
		return nil
	}
	count := int64(n)
	return &count
}

// costText accepts a non-negative number literal and keeps its spelling.
func costText(raw json.RawMessage) *string {
	if len(raw) == 0 || len(raw) > maxCostBytes || raw[0] < '0' || raw[0] > '9' {
		return nil
	}
	n, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || math.IsInf(n, 0) || n > maxCost {
		return nil
	}
	text := string(raw)
	return &text
}

func currencyCode(raw json.RawMessage) *string {
	var code string
	if json.Unmarshal(raw, &code) != nil || len(code) != 3 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return nil
	}
	return &code
}
