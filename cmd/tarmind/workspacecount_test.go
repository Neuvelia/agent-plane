package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/api"
)

// roadmap: F2.5e-AC1
func TestCountWorkspaceMapsFailuresToClosedReasons(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{ name, path, want string }{
		{"relative", "rel/dir", api.WorkspaceInvalid},
		{"missing", filepath.Join(dir, "absent"), api.WorkspaceMissing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, reason := countWorkspace(context.Background(), c.path); reason != c.want {
				t.Fatalf("reason %q, want %q", reason, c.want)
			}
		})
	}
}
