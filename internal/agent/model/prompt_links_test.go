package model

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

func TestLinkedFileIsNeverRead(t *testing.T) {
	outside := tree(t, map[string]string{"secret.txt": "outside\n"})
	root := tree(t, map[string]string{"a.txt": "a\n"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
	base := agent.AgentExecutionInput{Task: "t", Workspace: root, AllowedPaths: []string{"link"}}
	_, err := buildPrompt(base)
	var rejection *Rejection
	if !errors.As(err, &rejection) || rejection.Kind != KindOutOfScope || rejection.Reason != reasonSymlink {
		t.Fatalf("allowed: err=%v", err)
	}
	base.AllowedPaths, base.ContextRefs = []string{"a.txt"}, []string{"link"}
	var refused *PromptError
	if _, err := buildPrompt(base); !errors.As(err, &refused) {
		t.Fatalf("context: err=%v", err)
	}
}
