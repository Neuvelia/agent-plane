package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
)

const permissionsFixture = "permissions.yaml"

func TestGraphPermissionsJSONGolden(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("golden fixtures use POSIX commands")
	}
	binary := buildGoldenBinary(t)
	stdout, stderr, exit := runGolden(t, binary, "graph", "permissions", filepath.Join("testdata", "golden", permissionsFixture), "--json")
	if exit != exitOK {
		t.Fatalf("exit %d: %s", exit, stderr)
	}
	compareGolden(t, "permissions.golden.json", stdout)
}

// roadmap: F3.9-AC11
func TestGraphPermissionsHoldsNoSecretValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden fixtures use POSIX commands")
	}
	const secretValue = "s3cr3t-value-for-permissions-test"
	t.Setenv("TARMIND_GOLDEN_TOKEN", secretValue)
	for _, args := range [][]string{{"--json"}, {}} {
		var stdout, stderr bytes.Buffer
		code := runCommand(context.Background(), append([]string{"graph", "permissions", filepath.Join("testdata", "golden", permissionsFixture)}, args...), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		if strings.Contains(stdout.String()+stderr.String(), secretValue) {
			t.Fatalf("the report holds the secret value (args %v)", args)
		}
		if !strings.Contains(stdout.String(), "token") {
			t.Errorf("the report must name the assigned secret (args %v)", args)
		}
	}
}

func TestGraphPermissionsTextListsEveryNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden fixtures use POSIX commands")
	}
	var stdout, stderr bytes.Buffer
	if code := runCommand(context.Background(), []string{"graph", "permissions", filepath.Join("testdata", "golden", permissionsFixture)}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	for _, want := range []string{"Policy mode: audit", "Node build (shell)", "Node coder (agent)", "Node plain (shell)", "unrestricted (not declared)", "state=unenforceable"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, stdout.String())
		}
	}
}

func TestGraphPermissionsRefusesAnInvalidGraph(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("schema_version: 0\nid: bad\nnodes: {a: {type: shell}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runCommand(context.Background(), []string{"graph", "permissions", path, "--json"}, &stdout, &stderr); code != exitGraph {
		t.Fatalf("exit %d, want %d", code, exitGraph)
	}
	var document struct {
		Status      string `json:"status"`
		Permissions any    `json:"permissions"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.Status != "invalid" || document.Permissions != nil {
		t.Fatalf("document = %+v", document)
	}
}

func TestGraphPermissionsNeedsAPath(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runCommand(context.Background(), []string{"graph", "permissions"}, &stdout, &stderr); code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
}

// An audit-mode warning (owner decision 2026-12-22 on PR #401) is shown in the
// text report under its node.
func TestPermissionsReportTextShowsNodeWarnings(t *testing.T) {
	report := permissions.Report{Version: 1, Mode: "audit", Nodes: []permissions.NodeReport{{
		ID: "a", Type: "shell", Permissions: []permissions.Permission{},
		Warnings: []permissions.Warning{{Code: "policy_root_escapes", Message: "node \"a\": a paths.write pattern leaves its scope root"}},
	}}}
	if text := renderPermissions(report); !strings.Contains(text, "warning      policy_root_escapes: node \"a\"") {
		t.Fatalf("report text lacks the warning:\n%s", text)
	}
}
