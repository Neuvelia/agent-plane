package model

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// roadmap: F1.6b-AC3
func TestAdapterRejectsEditsWithBoundedFeedback(t *testing.T) {
	for _, test := range []struct {
		reply  string
		kind   Kind
		reason string
	}{
		{"private reply", KindFormat, reasonOutsideText},
		{create("private.txt", "private reply\n"), KindOutOfScope, reasonNotAllowed},
		{edit("a.txt", "private search\n", "private replacement\n"), KindFormat, reasonSearchAbsent},
	} {
		response := strings.Replace(goodResponse, `=== FILE b.txt ===\n=== END ===\n`, strings.ReplaceAll(test.reply, "\n", `\n`), 1)
		fixture := newRig(t, "127.0.0.1", answer(200, response))
		before := snapshot(t, fixture.call.Input.Workspace)
		output, err := fixture.adapter().Execute(context.Background(), fixture.call.Input)
		var feedback *editFeedback
		if !errors.As(err, &feedback) || feedback.kind != test.kind || feedback.reason != test.reason || strings.Contains(err.Error(), "private") || len(err.Error()) > 256 {
			t.Fatalf("feedback=%v, want %s %s", err, test.kind, test.reason)
		}
		if len(fixture.provider.seen()) != 1 || output.ChangedFiles != nil || !reflect.DeepEqual(before, snapshot(t, fixture.call.Input.Workspace)) {
			t.Fatal("edit rejection retried, reported changes or wrote files")
		}
	}
}

func TestAdapterDoesNotClassifyProviderFailuresAsBadEdits(t *testing.T) {
	for _, status := range []int{200, 403} {
		fixture := newRig(t, "127.0.0.1", answer(status, "{}"))
		_, err := fixture.adapter().Execute(context.Background(), fixture.call.Input)
		var feedback *editFeedback
		if err == nil || errors.As(err, &feedback) {
			t.Fatalf("status %d: %v", status, err)
		}
	}
}
