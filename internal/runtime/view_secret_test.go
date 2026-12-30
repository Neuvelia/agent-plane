package runtime_test

import (
	"context"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

type receivingShellRunner struct{ shellRunner }

func (receivingShellRunner) ReceivesSecret(node graph.NodeDefinition, _ string) bool {
	return node.Type == "shell"
}

// The secret scan of a node with a view reads the files of that view, not
// those of the source repository.
// roadmap: F3.1b-AC7
func TestSecretScanOfAViewNodeCoversItsView(t *testing.T) {
	src := viewRepo(t)
	d := twoWriters(src, "true")
	d.Secrets = map[string]graph.SecretDefinition{"gh_token": {SecretRef: "env/GITHUB_TOKEN"}}
	d.Nodes["n"].Config["secret_env"] = map[string]any{"GH_TOKEN": "gh_token"}
	scanner := &fakeScanner{}
	options := gitOptions(newGitWorkspaces(t), "")
	options.SecretResolver, options.WorkspaceScanner = tokenResolver{}, scanner
	result, err := runtime.Run(context.Background(), d, nil, receivingShellRunner{shellRunner{agents: compose(newLoopAdapter())}}, options)
	if err != nil {
		t.Fatal(err)
	}
	requireSucceeded(t, result)
	view := releasedOf(t, result, "n").Path
	if !slices.Contains(scanner.beginRoots, view) || slices.Contains(scanner.beginRoots, src) {
		t.Fatalf("scanned %v, view %s", scanner.beginRoots, view)
	}
}
