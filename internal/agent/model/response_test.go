package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func choice(finish, message string) string {
	return `{"choices":[{"finish_reason":` + finish + `,"message":` + message + `}]}`
}

func TestOnlyOneFinishedChoiceYieldsAReply(t *testing.T) {
	ok := `{"content":"text"}`
	for name, c := range map[string]struct {
		body   string
		reason ReplyReason
	}{
		"truncated":        {choice(`"length"`, ok), ReplyTruncated},
		"filtered":         {choice(`"content_filter"`, ok), ReplyUnfinished},
		"no finish reason": {`{"choices":[{"message":{"content":"text"}}]}`, ReplyUnfinished},
		"null finish":      {choice(`null`, ok), ReplyUnfinished},
		"empty":            {choice(`"stop"`, `{"content":""}`), ReplyEmpty},
		"blank":            {choice(`"stop"`, `{"content":" \n"}`), ReplyEmpty},
		"null content":     {choice(`"stop"`, `{"content":null}`), ReplyEmpty},
		"no message":       {`{"choices":[{"finish_reason":"stop"}]}`, ReplyEmpty},
		"tool calls":       {choice(`"stop"`, `{"content":"text","tool_calls":[{}]}`), ReplyToolCalls},
		"function call":    {choice(`"stop"`, `{"content":"text","function_call":{"name":"x"}}`), ReplyToolCalls},
		"finish tools":     {choice(`"tool_calls"`, ok), ReplyToolCalls},
		"two choices":      {`{"choices":[{},{}]}`, ReplyChoices},
		"no choices":       {`{"choices":[]}`, ReplyNoChoice},
		"error object":     {`{"error":{"message":"provider-text"}}`, ReplyNoChoice},
		"not JSON":         {`<html>`, ReplyInvalid},
		"trailing data":    {choice(`"stop"`, ok) + "{}", ReplyInvalid},
		"content array":    {choice(`"stop"`, `{"content":[{"type":"text"}]}`), ReplyInvalid},
		"not UTF-8":        {choice(`"stop"`, "{\"content\":\"a\xff\"}"), ReplyInvalid},
		"lone surrogate":   {choice(`"stop"`, `{"content":"a\ud800b"}`), ReplyInvalid},
	} {
		got, err := parseResponse([]byte(c.body))
		var refused *ReplyError
		if !errors.As(err, &refused) || refused.Reason != c.reason || got.Reply != "" || strings.Contains(err.Error(), "provider-text") {
			t.Errorf("%s: reply=%q err=%v", name, got.Reply, err)
		}
	}
	for _, content := range []string{`"text"`, `"a\ufffdb"`, "\"a\ufffdb\""} {
		if _, err := parseResponse([]byte(choice(`"stop"`, `{"content":`+content+`,"tool_calls":[],"function_call":null}`))); err != nil {
			t.Errorf("%s: %v", content, err)
		}
	}
}

func usageText(c Completion) string {
	u := c.Usage
	if u == nil {
		return "none"
	}
	deref := func(p *int64) string {
		if p == nil {
			return "-"
		}
		return fmt.Sprint(*p)
	}
	text := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	return deref(u.InputTokens) + " " + deref(u.OutputTokens) + " " + text(u.ProviderCost) + " " + text(u.Currency) + " " + text(u.ModelName)
}

// Library part of F1.6b-AC6: absent or unbelievable usage is absent, not zero.
// roadmap: F1.6b-AC6
func TestUsageIsOnlyWhatTheProviderReturned(t *testing.T) {
	for usage, want := range map[string]string{
		``:                                                    "none",
		`,"usage":null`:                                       "none",
		`,"usage":{}`:                                         "none",
		`,"usage":"many"`:                                     "none",
		`,"usage":{"total_tokens":9}`:                         "none",
		`,"usage":{"prompt_tokens":-1}`:                       "none",
		`,"usage":{"prompt_tokens":-0}`:                       "none",
		`,"usage":{"prompt_tokens":1.5}`:                      "none",
		`,"usage":{"prompt_tokens":1e3}`:                      "none",
		`,"usage":{"prompt_tokens":"12"}`:                     "none",
		`,"usage":{"prompt_tokens":99999999999999999999}`:     "none",
		`,"usage":{"prompt_tokens":1099511627777}`:            "none",
		`,"usage":{"cost":-0.1}`:                              "none",
		`,"usage":{"cost":1e400}`:                             "none",
		`,"usage":{"prompt_tokens":0,"completion_tokens":0}`:  "0 0 - - m",
		`,"usage":{"prompt_tokens":12}`:                       "12 - - - m",
		`,"usage":{"completion_tokens":3,"prompt_tokens":-1}`: "- 3 - - m",
		`,"usage":{"cost":0.00150,"currency":"USD"}`:          "- - 0.00150 USD m",
		`,"usage":{"cost":2,"currency":"dollars"}`:            "- - 2 - m",
		`,"usage":{"prompt_tokens":1,"currency":"USD"}`:       "1 - - - m",
	} {
		body := `{"model":"m","choices":[{"finish_reason":"stop","message":{"content":"x"}}]` + usage + `}`
		got, err := parseResponse([]byte(body))
		if err != nil || usageText(got) != want {
			t.Errorf("%s: usage=%q err=%v", usage, usageText(got), err)
		}
	}
}

func TestRefusedReplyKeepsItsUsage(t *testing.T) {
	got, err := parseResponse([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"x"}}],"usage":{"completion_tokens":8}}`))
	var refused *ReplyError
	if !errors.As(err, &refused) || refused.Usage == nil || got.Usage != refused.Usage || *got.Usage.OutputTokens != 8 || got.Usage.ModelName != nil {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

func FuzzParseResponse(f *testing.F) {
	for _, seed := range []string{goodResponse, `{}`, `[]`, `null`, choice(`"length"`, `{"content":"a\ud800"}`),
		`{"choices":[{"finish_reason":"stop","message":{"content":"x"}}],"usage":{"prompt_tokens":-0,"cost":1E9}}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		got, err := parseResponse(body)
		var refused *ReplyError
		switch {
		case err == nil && (strings.TrimSpace(got.Reply) == "" || !utf8.ValidString(got.Reply)):
			t.Fatalf("accepted reply %q", got.Reply)
		case err != nil && (got.Reply != "" || !errors.As(err, &refused)):
			t.Fatalf("reply=%q err=%v", got.Reply, err)
		}
		if u := got.Usage; u != nil {
			if u.InputTokens == nil && u.OutputTokens == nil && u.ProviderCost == nil {
				t.Fatal("empty usage")
			}
			for _, n := range []*int64{u.InputTokens, u.OutputTokens} {
				if n != nil && (*n < 0 || *n > maxTokens) {
					t.Fatalf("tokens %d", *n)
				}
			}
		}
	})
}
