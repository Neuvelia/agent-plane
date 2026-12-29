package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// permissionsCommand prints the permissions report of a graph (F3.9a T3,
// requirement 8): what each node requests and what this machine can do about
// it. It reads the graph and probes the host; it runs nothing and enforces
// nothing.
func permissionsCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("graph permissions")
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	path, err := parseOperand(fs, args, "graph permissions requires a graph file path first")
	if err != nil || fs.NArg() != 0 {
		return usageError("graph permissions", err, wantsJSON(args), stdout, stderr)
	}
	def, err := readDefinition(path)
	if err != nil {
		return commandError("graph permissions", "error", "graph", err, nil, *jsonMode, stdout, stderr, exitGraph)
	}
	validation := validateGraph(def)
	if validation.HasErrors() {
		return invalidGraphResult("graph permissions", def.ID, validation.Diagnostics, *jsonMode, stdout, stderr)
	}
	report, err := permissions.Build(def, permissions.Machine{
		Facts: permissions.ProbeFacts(ctx, hostprobe.Host{}), Mechanisms: builtMechanisms(),
		WorkTrees: permissions.ObserveWorkTrees(ctx, def, gitWorkTrees{}),
	})
	if err != nil {
		return commandError("graph permissions", "error", "graph", err, nil, *jsonMode, stdout, stderr, exitGraph)
	}
	if *jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: "graph permissions", Status: "ok", GraphID: shownGraphID(def.ID), Diagnostics: nonNilDiagnostics(validation.Diagnostics), Permissions: &report}, exitOK)
	}
	if err := renderDiagnostics(stderr, validation.Diagnostics); err != nil {
		return presentationError(err, stderr)
	}
	if _, err := io.WriteString(stdout, renderPermissions(report)); err != nil {
		return presentationError(err, stderr)
	}
	return exitOK
}

// builtMechanisms is the one place that says which enforcement this build
// enforces. ShellLauncherChecks is set because nodeExecutor hands the run's
// launcher rules to the Shell launcher and a refused launch ends the node as
// policy_blocked (F3.9a T6a; owner decisions D2=A of #376 and #407).
// AgentWorktreeIntegrationChecks is set because the runtime checks an isolated
// Agent's changes and worktree.Manager.Integrate refuses an out-of-scope one
// (F3.9a T7; owner decision 2026-12-22 on PR #401). F3.9b adds the kernel
// mechanisms.
func builtMechanisms() permissions.Mechanisms {
	return permissions.Mechanisms{ShellLauncherChecks: true, AgentWorktreeIntegrationChecks: true}
}

// policyModeFlag registers --policy-mode (F3.9 requirement 4): the runner's
// mode, which a graph can raise to enforce and never lower. `run` has it for
// one run; `serve` has it for every run that sidecar starts (owner decision N3
// of #376).
func policyModeFlag(fs *flag.FlagSet) *string {
	return fs.String("policy-mode", string(graph.PolicyModeAudit), "execution policy `MODE`: audit or enforce; a graph can raise it, never lower it")
}

var errPolicyMode = errors.New("--policy-mode must be audit or enforce")

func parsePolicyMode(text string) (graph.PolicyMode, error) {
	switch mode := graph.PolicyMode(text); mode {
	case graph.PolicyModeAudit, graph.PolicyModeEnforce:
		return mode, nil
	}
	return "", errPolicyMode
}

// runPolicy composes the policy stage of a run: this machine's probe and path
// resolution, the mechanisms this build implements, and where the permissions
// report goes before run_started (nil: nowhere).
func runPolicy(mode graph.PolicyMode, report func(permissions.Report) error) runtime.PolicyOptions {
	return runtime.PolicyOptions{Mode: mode, Prober: hostprobe.Host{}, Mechanisms: builtMechanisms(), WorkTrees: gitWorkTrees{}, Paths: hostprobe.Roots{}, Report: report}
}

// reportTo prints the permissions report as text, the consent surface `run`
// shows before run_started for a graph with a policy or secrets.
func reportTo(w io.Writer) func(permissions.Report) error {
	return func(report permissions.Report) error {
		_, err := io.WriteString(w, renderPermissions(report))
		return err
	}
}

func invalidGraphResult(command, graphID string, diagnostics []graph.Diagnostic, jsonMode bool, stdout, stderr io.Writer) int {
	if jsonMode {
		return writeJSON(stdout, stderr, cliDocument{Command: command, Status: "invalid", GraphID: shownGraphID(graphID), Diagnostics: nonNilDiagnostics(diagnostics)}, exitGraph)
	}
	if err := renderDiagnostics(stderr, diagnostics); err != nil {
		return presentationError(err, stderr)
	}
	return exitGraph
}

// renderPermissions prints one block per node. The states are the closed
// vocabulary of requirement 8; none of them is called "sandboxed".
func renderPermissions(report permissions.Report) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Policy mode: %s\n", report.Mode)
	for _, node := range report.Nodes {
		fmt.Fprintf(&out, "\nNode %s (%s)\n", node.ID, node.Type)
		for _, permission := range node.Permissions {
			fmt.Fprintf(&out, "  %-12s %s", permission.Name, permission.Request)
			if len(permission.Value) > 0 {
				fmt.Fprintf(&out, " [%s]", strings.Join(permission.Value, ", "))
			}
			fmt.Fprintf(&out, "  state=%s applied=%t\n", permission.State, permission.Applied)
		}
		if len(node.Secrets) > 0 {
			fmt.Fprintf(&out, "  secrets      %s\n", strings.Join(node.Secrets, ", "))
		}
		for _, warning := range node.Warnings {
			fmt.Fprintf(&out, "  warning      %s: %s\n", warning.Code, warning.Message)
		}
	}
	return out.String()
}
