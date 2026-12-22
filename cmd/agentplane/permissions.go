package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"agentplane/internal/adapter/hostprobe"
	"agentplane/internal/app/permissions"
	"agentplane/internal/domain/graph"
)

// permissionsCommand prints the permissions report of a graph (F3.9a T3,
// requirement 8): what each node requests and what this machine can do about
// it. It reads the graph and probes the host; it runs nothing and enforces
// nothing.
func permissionsCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	path, fs, err := commandFlags("graph permissions", args)
	if err != nil {
		return usageError("graph permissions", err, wantsJSON(args), stdout, stderr)
	}
	jsonMode := fs.Bool("json", false, "emit one JSON document")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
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
	report, err := permissions.Build(def, permissions.ProbeFacts(ctx, hostprobe.Host{}), builtMechanisms())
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
// implements. None is built yet, so none is reported as available: T5 sets
// ShellLauncherChecks with the launcher check (owner decision D2=A of #376),
// F3.9b the kernel mechanisms.
func builtMechanisms() permissions.Mechanisms {
	return permissions.Mechanisms{}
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
	}
	return out.String()
}
