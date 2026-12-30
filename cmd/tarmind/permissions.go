package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/api"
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
	report, _, err := buildPermissions(ctx, def, graph.PolicyModeAudit, gitWorkTrees{})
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

// previewWorkTreeBudget is the whole Git work tree step of one report, as for
// the workspace counts of ADR-0073.
const previewWorkTreeBudget = 5 * time.Second

// previewCheckBudget is all questions of one report about its confined checks.
// Each question has its own limit of 10 s; this one ends a preview of many
// checks on a machine whose probe hangs.
const previewCheckBudget = 20 * time.Second

// buildPermissions is the permissions report of this machine in the effective
// mode of runner and graph, after the run preflight's admission step, with the
// faults that would stop such a run. `graph permissions` and the serve route use
// it; prober answers its Git questions.
func buildPermissions(ctx context.Context, def *graph.Definition, runner graph.PolicyMode, prober permissions.WorkTreeProber) (permissions.Report, []permissions.Fault, error) {
	report, err := permissions.BuildForRunner(def, runner, permissions.Machine{
		Facts: permissions.ProbeFactsFor(ctx, hostFacts(), def), Mechanisms: builtMechanisms(),
		WorkTrees: observeWorkTreesWithin(ctx, previewWorkTreeBudget, def, prober),
	})
	if err != nil {
		return permissions.Report{}, nil, err
	}
	blockers, err := runtime.AdmitPreview(ctx, def, &report, runtime.PreviewHost{Paths: hostprobe.Roots{}, Executor: nodeExecutor{localhost: localhostOnce()}, Budget: previewCheckBudget})
	if err != nil {
		return permissions.Report{}, nil, err
	}
	return report, blockers, nil
}

// observeWorkTreesWithin asks prober about the graph's directories inside one
// shared time budget; what the budget does not reach is unobserved.
func observeWorkTreesWithin(ctx context.Context, budget time.Duration, def *graph.Definition, prober permissions.WorkTreeProber) map[string]bool {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	return permissions.ObserveWorkTrees(ctx, def, prober)
}

// permissionsPreview answers POST /graphs/permissions (F3.9c) for a server in
// the given --policy-mode: a request can raise the mode and never lower it.
// Its Git questions take their turn in checks.
func permissionsPreview(server graph.PolicyMode, checks gitChecks) api.PermissionsFunc {
	prober := limitedWorkTrees{checks: checks, prober: gitWorkTrees{}}
	return func(ctx context.Context, def *graph.Definition, requested graph.PolicyMode) (api.PermissionsPreview, error) {
		report, blockers, err := buildPermissions(ctx, def, graph.EffectiveMode(server, requested), prober)
		if err != nil {
			return api.PermissionsPreview{}, err
		}
		sources, err := permissions.Sources(def)
		if err != nil {
			return api.PermissionsPreview{}, err
		}
		// A cancelled probe answers "nothing observed": never send that as fact.
		if err := ctx.Err(); err != nil {
			return api.PermissionsPreview{}, err
		}
		return api.PermissionsPreview{Report: report, Blockers: blockers, Sources: sources}, nil
	}
}

// builtMechanisms is the one place that says which enforcement this build
// enforces. ShellLauncherChecks is set because nodeExecutor hands the run's
// launcher rules to the Shell launcher and a refused launch ends the node as
// policy_blocked (F3.9a T6a; owner decisions D2=A of #376 and #407).
// AgentWorktreeIntegrationChecks is set because the runtime checks an isolated
// Agent's changes and worktree.Manager.Integrate refuses an out-of-scope one
// (F3.9a T7; owner decision 2026-12-22 on PR #401). ShellWriteConfinement and
// ShellNetworkIsolation are set because nodeExecutor gives the Shell launcher
// the helper that main answers (F3.9b T8, ADR-0094; T9, ADR-0096).
// ShellCheckConfinement is set because nodeExecutor gives a test_command Gate
// checkConfiner (F3.9f).
func builtMechanisms() permissions.Mechanisms {
	return permissions.Mechanisms{ShellLauncherChecks: true, AgentWorktreeIntegrationChecks: true, ShellWriteConfinement: true, ShellNetworkIsolation: true, ShellCheckConfinement: true}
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
	return runtime.PolicyOptions{Mode: mode, Prober: hostFacts(), Mechanisms: builtMechanisms(), WorkTrees: gitWorkTrees{}, Paths: hostprobe.Roots{}, Report: report}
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
		if node.Check != nil {
			renderCheck(&out, *node.Check)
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

// renderCheck prints what the node's test_command Gate is held to.
func renderCheck(out *strings.Builder, check permissions.Check) {
	asked := "policy"
	if check.Required {
		asked = "required"
	}
	limits := []string{}
	for _, limit := range []struct {
		name string
		on   bool
	}{{"network", check.Network}, {"writes", check.Writes}, {"credentials", check.Credentials}} {
		if limit.on {
			limits = append(limits, limit.name)
		}
	}
	fmt.Fprintf(out, "  check        confinement: %s [%s]  held=%t", asked, strings.Join(limits, ", "), check.Held)
	if check.Localhost != "" {
		fmt.Fprintf(out, " localhost=%s", check.Localhost)
	}
	out.WriteString("\n")
	if check.Code != "" {
		fmt.Fprintf(out, "  check        %s: %s\n", check.Code, check.Message)
	}
	if check.NotChecked {
		fmt.Fprintf(out, "  check        not checked: %s\n", check.Message)
	}
}
