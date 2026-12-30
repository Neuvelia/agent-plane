package model

import (
	"context"
	"strings"
	"testing"
)

// roadmap: F1.6b-AC6
func TestAdapterKeepsOnlyReportedUsage(t *testing.T) {
	response := strings.Replace(goodResponse, `"prompt_tokens":7,"completion_tokens":3`, `"prompt_tokens":0,"cost":0.0120,"currency":"USD"`, 1)
	fixture := newRig(t, "127.0.0.1", answer(200, response))
	configured := fixture.adapter()
	report, err := configured.Detect(context.Background())
	if err != nil || report.UsageReporting == nil || !*report.UsageReporting {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	output, err := configured.Execute(context.Background(), fixture.call.Input)
	usage := output.Usage
	if err != nil || usage == nil || usage.InputTokens == nil || *usage.InputTokens != 0 || usage.OutputTokens != nil ||
		usage.ProviderCost == nil || *usage.ProviderCost != "0.0120" || usage.Currency == nil || *usage.Currency != "USD" || usage.ModelName == nil || *usage.ModelName != "m1" {
		t.Fatalf("usage=%+v err=%v", usage, err)
	}
}

func TestAdapterOmitsMissingUsage(t *testing.T) {
	response := strings.Replace(goodResponse, `,"usage":{"prompt_tokens":7,"completion_tokens":3}`, "", 1)
	fixture := newRig(t, "127.0.0.1", answer(200, response))
	output, err := fixture.adapter().Execute(context.Background(), fixture.call.Input)
	if err != nil || output.Usage != nil {
		t.Fatalf("usage=%+v err=%v", output.Usage, err)
	}
}

func TestAdapterPreservesUsageWhenProviderResponseOrEditIsRejected(t *testing.T) {
	for _, response := range []string{
		strings.Replace(goodResponse, `"stop"`, `"length"`, 1),
		strings.Replace(goodResponse, "b.txt", "outside.txt", 1),
	} {
		fixture := newRig(t, "127.0.0.1", answer(200, response))
		output, err := fixture.adapter().Execute(context.Background(), fixture.call.Input)
		if err == nil || output.ChangedFiles != nil || output.Usage == nil || output.Usage.InputTokens == nil || *output.Usage.InputTokens != 7 {
			t.Fatalf("output=%+v err=%v", output, err)
		}
	}
}
