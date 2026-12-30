package runtime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// A loop's test_command Gate with confinement: required (F3.9f, ADR-0068), or
// of a node whose enforced policy limits its writes or its network, runs held or
// not at all. Preflight asks the executor about it before run_started; the
// executor's Gate applies the limits to every run of the check: baseline, golden
// proof and attempts.

const (
	// CodeConfinementFailed is the node's diagnostic code when the limits could
	// not be applied at the start of its check.
	CodeConfinementFailed = "E_CONFINEMENT_FAILED"

	// CheckCleanupNote ends the reason of a confined check whose private
	// directory could not be removed. It is no part of what two failures are
	// compared by.
	CheckCleanupNote = "; private directory: not removed"

	codeConfinementUnavailable = "E_CONFINEMENT_UNAVAILABLE"
	codeNoLocalhost            = "W_CONFINEMENT_LOCALHOST"
	// codeNotChecked marks a check of a preview that the machine was not asked
	// about within the preview's time limit. It is no finding of a run.
	codeNotChecked = "W_CONFINEMENT_NOT_CHECKED"
)

// CheckAsk is what one check asks to be held to.
type CheckAsk struct {
	// Cwd is the check's directory as the graph names it.
	Cwd string
	// Required says that the check has confinement: required, so the whole
	// profile is asked for. Without it the node's policy asks, and whether this
	// machine can hold the policy was decided with its permissions.
	Required bool
	// NoNetwork says that the check loses its network.
	NoNetwork bool
}

// CheckConfinement is what this machine can do for one confined check.
type CheckConfinement struct {
	// Root is the check's cwd, absolute and without symbolic links.
	Root string
	// Localhost says that the check can have a localhost of its own.
	Localhost bool
}

// CheckConfiner is an optional capability of an Executor: it holds a loop's
// test_command Gate to confinement: required and to the node's enforced policy.
// An executor without it, or one that is not an ObservedExecutor, fails such a
// run in preflight.
type CheckConfiner interface {
	// PreflightCheckConfinement resolves the check's cwd and, for a check with
	// confinement: required, does what a launch does, up to the command. It
	// starts nothing of the graph. An error names the missing element, is safe
	// to show and stops the run.
	PreflightCheckConfinement(ctx context.Context, ask CheckAsk) (CheckConfinement, error)
}

// checkConfinements is what preflight established for the confined checks.
type checkConfinements struct {
	// roots holds the resolved cwd of each node's check.
	roots    map[string]string
	warnings []graph.Diagnostic
	// reports holds what the permissions report says of each.
	reports map[string]permissions.Check
}

// nodeCheck is one check that is to be confined.
type nodeCheck struct {
	node string
	ask  CheckAsk
	// writes says that its writes are limited.
	writes bool
}

// confinedChecks lists the checks of definition that are to be confined, in ID
// order: by their own key, or by the launcher rules in launch.
func confinedChecks(definition *graph.Definition, launch map[string]LaunchRestrictions) []nodeCheck {
	var checks []nodeCheck
	for _, id := range sortedDefinitionIDs(definition) {
		rules := launch[id].Enforce
		if ask, confined := checkAsk(definition.Nodes[id], rules); confined {
			checks = append(checks, nodeCheck{node: id, ask: ask, writes: ask.Required || rules.Writes.Declared})
		}
	}
	return checks
}

// report is what the permissions report says of the check after the machine's
// answer.
func (c nodeCheck) report(answer CheckConfinement, err error) permissions.Check {
	check := permissions.Check{Required: c.ask.Required, Held: err == nil, Network: c.ask.NoNetwork, Writes: c.writes, Credentials: c.ask.Required}
	switch {
	case err != nil || !c.ask.NoNetwork:
	case answer.Localhost:
		check.Localhost = permissions.LocalhostPrivate
	default:
		check.Localhost = permissions.LocalhostUnavailable
	}
	return check
}

// preflightCheckConfinement asks about every confined check of definition. A
// cancelled run is left to record its cancel: a check it still starts is
// confined or does not start.
func preflightCheckConfinement(ctx context.Context, definition *graph.Definition, executor Executor, launch map[string]LaunchRestrictions) (checkConfinements, error) {
	checks := checkConfinements{roots: map[string]string{}, reports: map[string]permissions.Check{}}
	for _, asked := range confinedChecks(definition, launch) {
		answer, err := askConfinement(ctx, executor, asked.ask)
		if ctx.Err() != nil {
			return checks, nil
		}
		if err != nil {
			return checks, confinementRefused(definition.ID, asked, err)
		}
		checks.roots[asked.node], checks.reports[asked.node] = answer.Root, asked.report(answer, nil)
		if asked.ask.NoNetwork && !answer.Localhost {
			checks.warnings = append(checks.warnings, noLocalhost(definition.ID, asked.node, asked.ask))
		}
	}
	return checks, nil
}

// PreviewHost is what a preview asks of the machine, as a run's preflight does.
type PreviewHost struct {
	Paths    PathResolver
	Executor Executor
	// Budget limits all questions about the confined checks together; zero sets
	// no limit. A check without an answer inside it is not said to be held.
	Budget time.Duration
}

// AdmitPreview applies the run preflight's admission steps to a report built
// for a preview (F3.9c): as in a run, audit-mode root findings become warnings
// of the report, and every confined check is asked about and recorded on its
// node (F3.9f requirement 12). It returns the faults that would stop a run,
// ordered by node as the run's diagnostics are. It fails when ctx ends, because
// a cancelled question is no answer.
func AdmitPreview(ctx context.Context, definition *graph.Definition, report *permissions.Report, host PreviewHost) ([]permissions.Fault, error) {
	_, faults := admitPolicy(definition, report, host.Paths)
	// Which checks the policy holds does not depend on the scope roots.
	launch, err := launchPlans(definition, *report, nil)
	if err != nil {
		return nil, err
	}
	return previewChecks(ctx, definition, report, host, launch, faults)
}

// previewChecks records every confined check of definition on its node of
// report and adds the faults of those that cannot be held to faults, which
// holds what admission refused.
func previewChecks(ctx context.Context, definition *graph.Definition, report *permissions.Report, host PreviewHost, launch map[string]LaunchRestrictions, faults []permissions.Fault) ([]permissions.Fault, error) {
	refused := map[string]bool{}
	for _, fault := range faults {
		refused[fault.Node] = true
	}
	if err := addRefusedLimits(definition, *report, refused, launch); err != nil {
		return nil, err
	}
	probes, cancel := host.probeContext(ctx)
	defer cancel()
	for _, asked := range confinedChecks(definition, launch) {
		check, fault := previewCheck(probes, host.Executor, asked, refused[asked.node])
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if fault != nil {
			faults = append(faults, *fault)
		}
		report.SetCheck(asked.node, check)
	}
	sort.SliceStable(faults, func(i, j int) bool { return faults[i].Node < faults[j].Node })
	return faults, nil
}

func (h PreviewHost) probeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if h.Budget <= 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, h.Budget)
}

// previewCheck is what a preview says of one check. A node that admission
// refuses holds nothing, and its policy alone is then no question for the
// machine. No answer that came after the time limit of probes counts.
func previewCheck(probes context.Context, executor Executor, asked nodeCheck, refused bool) (permissions.Check, *permissions.Fault) {
	if refused && !asked.ask.Required {
		return asked.unheld(), nil
	}
	var answer CheckConfinement
	var err error
	if probes.Err() == nil {
		answer, err = askConfinement(probes, executor, asked.ask)
	}
	if probes.Err() != nil {
		check := asked.unheld()
		check.Code, check.Message = codeNotChecked, fmt.Sprintf("node %q: this computer was not asked about its check in time", asked.node)
		return check, nil
	}
	check := asked.report(answer, err)
	if err != nil {
		fault := checkFault(asked, err)
		check.Code, check.Message = fault.Code, fault.Message
		return check, &fault
	}
	if refused {
		return asked.unheld(), nil
	}
	return check, nil
}

// unheld names the limits asked for and says that none is held.
func (c nodeCheck) unheld() permissions.Check {
	check := c.report(CheckConfinement{}, nil)
	check.Held, check.Localhost = false, ""
	return check
}

// addRefusedLimits adds to the launch rules of a refused Shell loop the limits
// it asks for that this machine cannot hold, so that its check names every
// limit asked for. A run has no such rules: it does not start.
func addRefusedLimits(definition *graph.Definition, report permissions.Report, refused map[string]bool, launch map[string]LaunchRestrictions) error {
	if report.Mode != events.PolicyModeEnforce {
		return nil
	}
	for _, node := range report.Nodes {
		if node.Type != nodeTypeShell || !refused[node.ID] {
			continue
		}
		effective, err := graph.NodePolicy(definition, node.ID)
		if err != nil {
			return fmt.Errorf("read policy of node %q: %w", node.ID, err)
		}
		plan := launch[node.ID]
		for _, permission := range node.Permissions {
			if permission.Request == permissions.RequestRestricted && permission.State == events.PolicyStateUnenforceable {
				plan.Enforce.add(permission.Name, effective)
			}
		}
		launch[node.ID] = plan
	}
	return nil
}

// checkAsk is what the node's test_command Gate asks for, when it asks for
// anything.
func checkAsk(node graph.NodeDefinition, rules LaunchRules) (CheckAsk, bool) {
	if !hasCommandGate(node) {
		return CheckAsk{}, false
	}
	required := node.Loop.CheckConfinementRequired()
	ask := CheckAsk{Cwd: configText(node.Loop.Gate.Config, "cwd"), Required: required, NoNetwork: required || rules.Network == graph.ToggleOff}
	return ask, required || rules.Confines()
}

func askConfinement(ctx context.Context, executor Executor, ask CheckAsk) (CheckConfinement, error) {
	confiner, ok := executor.(CheckConfiner)
	if !ok || !confinesChecks(executor) {
		return CheckConfinement{}, errors.New("this runner cannot confine a check")
	}
	return confiner.PreflightCheckConfinement(ctx, ask)
}

// checkFault is the finding of a check that cannot be held: the profile's own
// code, or the policy's when only the policy asked.
func checkFault(c nodeCheck, err error) permissions.Fault {
	if !c.ask.Required {
		return undeliverable(c.node, "loop.gate", fmt.Sprintf("node %q: its test_command Gate cannot be held to the policy: %v", c.node, err))
	}
	return permissions.Fault{
		Code: codeConfinementUnavailable, Node: c.node, Path: confinementLocation(c.node).Path,
		Message:    fmt.Sprintf("node %q: its check cannot be held to confinement: required: %v", c.node, err),
		Suggestion: "run on Linux 6.2 or newer with Landlock and unprivileged user namespaces, with HOME set, a cwd outside the credential locations and the runner's TMPDIR outside that cwd",
	}
}

// confinementRefused is the preflight error of a check that cannot be held.
func confinementRefused(graphID string, c nodeCheck, err error) error {
	fault := checkFault(c, err)
	if !c.ask.Required {
		return policyFailure(graphID, []permissions.Fault{fault})
	}
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
		Severity: graph.SeverityError, Code: fault.Code, GraphID: graphID, Location: confinementLocation(c.node),
		Message: fault.Message, Suggestion: fault.Suggestion,
	}}}}
}

func confinementLocation(node string) graph.DiagnosticLocation {
	return graph.DiagnosticLocation{NodeID: node, Path: "nodes." + node + ".loop.gate.config." + graph.GateConfinementKey}
}

func noLocalhost(graphID, node string, ask CheckAsk) graph.Diagnostic {
	location := confinementLocation(node)
	if !ask.Required {
		location.Path = "nodes." + node + ".config.policy.network"
	}
	return graph.Diagnostic{
		Severity: graph.SeverityWarning, Code: codeNoLocalhost, GraphID: graphID, Location: location,
		Message:    fmt.Sprintf("node %q: its confined check runs with localhost: unavailable", node),
		Suggestion: "a test that starts a local server fails on this machine; the network limit holds",
	}
}

// announce shows what preflight found, as its last step before run_started.
func (p runPreparation) announce(options Options) error {
	if p.policy.report != nil {
		for node, check := range p.checks.reports {
			p.policy.report.SetCheck(node, check)
		}
	}
	if err := p.policy.announce(options.Policy.Report); err != nil {
		return err
	}
	if len(p.checks.warnings) == 0 || options.PreflightWarnings == nil {
		return nil
	}
	if err := options.PreflightWarnings(p.checks.warnings); err != nil {
		return fmt.Errorf("show preflight warnings: %w", err)
	}
	return nil
}

// checkRootFor is the resolved directory of the node's confined check, when
// node is that Gate in the directory the graph names. A Gate moved into a
// worktree names its directory itself.
func (m *runMachine) checkRootFor(id string, node graph.NodeDefinition) string {
	loop := m.definition.Nodes[id].Loop
	if node.Type != nodeTypeGate || loop == nil || configText(node.Config, "cwd") != configText(loop.Gate.Config, "cwd") {
		return ""
	}
	return m.checkRoots[id]
}

// unconfinedStart reports a check that could not be confined.
func unconfinedStart(err error) bool {
	var coded interface{ DiagnosticCode() string }
	return errors.As(err, &coded) && coded.DiagnosticCode() == CodeConfinementFailed
}
