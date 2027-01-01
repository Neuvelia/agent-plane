//go:build darwin || linux

package adaptertest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// VendorSecret is the text a CLIFixture puts in its vendor error; the suite
// requires that it never reaches the adapter's error.
const VendorSecret = "PROVIDER_SECRET"

// CLIFixture supplies one installed adapter's fake CLI scripts to
// RunCLIConformance. Each script is the shell body the fake CLI runs; the
// record shapes are the adapter's own.
type CLIFixture struct {
	// New returns the adapter under test running a fake CLI whose shell script
	// is body, and a fresh workspace for it.
	New func(t *testing.T, body string) (agent.AgentAdapter, string)
	// Success is a complete run with no usage report. Its final answer has the
	// summary "done" and one artifact with the ref "artifact:report".
	Success string
	// UnknownFields is Success with unknown fields and record types added.
	UnknownFields string
	// VendorError is a run whose stream reports a failure that names
	// VendorSecret; the CLI then exits zero. Apart from that failure the run
	// must be one that would succeed, so that an adapter ignoring it is caught.
	VendorError string
	// Truncated is a run whose output stops inside the final record; the CLI
	// then exits zero.
	Truncated string
	// Unterminated is a run whose output stops at a record boundary before the
	// final record; the CLI then exits zero.
	Unterminated string
	// Claims are the capabilities the adapter's Detect must report.
	Claims Claims
	// WithUsage is Success with the vendor's usage numbers in its stream.
	WithUsage string
}

// Claims is the tri-state of the reported capabilities; nil is unknown.
type Claims struct {
	Streaming, StructuredOutput, UsageReporting *bool
}

// Emit is the fake CLI script that prints each record on its own line.
func Emit(records ...string) string {
	var script strings.Builder
	for _, record := range records {
		script.WriteString("printf '%s\\n' " + quote(record) + "\n")
	}
	return script.String()
}

// Truncate is the fake CLI script that prints only the first half of record,
// with no newline.
func Truncate(record string) string {
	return "printf '%s' " + quote(record[:len(record)/2]) + "\n"
}

func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// RunCLIConformance checks the behaviour every installed CLI adapter shares:
// unreported usage stays unknown, unknown vendor data is ignored, a vendor
// error or a truncated stream fails without output, and cancellation ends the
// run. Process-tree cleanup is CheckOwnedChildCleanup's job.
func RunCLIConformance(t *testing.T, fixture CLIFixture) {
	t.Helper()
	t.Run("success without usage report", func(t *testing.T) { checkSuccess(t, fixture, fixture.Success) })
	t.Run("unknown vendor data is ignored", func(t *testing.T) { checkSuccess(t, fixture, fixture.UnknownFields) })
	t.Run("vendor error", func(t *testing.T) { checkFailure(t, fixture, fixture.VendorError) })
	t.Run("truncated stream", func(t *testing.T) { checkFailure(t, fixture, fixture.Truncated) })
	t.Run("unterminated stream", func(t *testing.T) { checkFailure(t, fixture, fixture.Unterminated) })
	t.Run("cancellation", func(t *testing.T) { checkCancellation(t, fixture) })
	t.Run("claimed capabilities", func(t *testing.T) { checkClaims(t, fixture) })
}

// execute prefers the normalized progress path, which the runtime uses, so
// that stream records are projected as they are in a real run.
func execute(ctx context.Context, adapter agent.AgentAdapter, input agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	if normalized, ok := adapter.(agent.NormalizedProgressAdapter); ok {
		return normalized.ExecuteWithNormalizedProgress(ctx, input, func(events.Type, events.Payload) {})
	}
	return adapter.Execute(ctx, input)
}

func runScript(t *testing.T, fixture CLIFixture, script string) (agent.AgentAdapter, agent.AgentExecutionOutput, error) {
	t.Helper()
	if script == "" {
		t.Fatal("fixture script is missing")
	}
	adapter, workspace := fixture.New(t, script)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := execute(ctx, adapter, agent.AgentExecutionInput{Workspace: workspace, Task: "work"})
	return adapter, output, err
}

func checkSuccess(t *testing.T, fixture CLIFixture, script string) {
	t.Helper()
	_, output, err := runScript(t, fixture, script)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if output.Summary != "done" || len(output.Artifacts) != 1 || output.Artifacts[0].Ref != "artifact:report" {
		t.Fatalf("output = %+v", output)
	}
	if output.Usage != nil {
		t.Fatalf("unreported usage = %+v, want nil", output.Usage)
	}
}

func checkFailure(t *testing.T, fixture CLIFixture, script string) {
	t.Helper()
	adapter, output, err := runScript(t, fixture, script)
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.AdapterID != adapter.ID() {
		t.Fatalf("error = %v, want an ExecutionError of %s", err, adapter.ID())
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("failure reported as cancellation: %v", err)
	}
	if strings.Contains(err.Error(), VendorSecret) {
		t.Fatalf("vendor text leaked: %v", err)
	}
	if !reflect.DeepEqual(output, agent.AgentExecutionOutput{}) {
		t.Fatalf("failed run published output %+v", output)
	}
}

// checkCancellation cancels after the CLI has printed a whole successful run
// but has not exited: the run must still end as cancelled, with no output.
func checkCancellation(t *testing.T, fixture CLIFixture) {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "ready")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("READY", fifo)
	adapter, workspace := fixture.New(t, fixture.Success+"printf ready >\"$READY\"\n/bin/sleep 60\n")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ready := waitReady(fifo)
	type result struct {
		output agent.AgentExecutionOutput
		err    error
	}
	done := make(chan result, 1)
	go func() {
		output, err := execute(ctx, adapter, agent.AgentExecutionInput{Workspace: workspace, Task: "work", EnvironmentRefs: []string{"READY"}})
		done <- result{output, err}
	}()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatal(err)
		}
	case got := <-done:
		releaseReader(fifo)
		t.Fatalf("run ended before cancellation: %v", got.err)
	case <-ctx.Done():
		t.Fatal("fake CLI readiness timed out")
	}
	cancel()
	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) || !reflect.DeepEqual(got.output, agent.AgentExecutionOutput{}) {
			t.Fatalf("cancelled run = %+v, %v", got.output, got.err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("cancellation did not end the run")
	}
}

// releaseReader unblocks a waitReady goroutine whose writer never came.
func releaseReader(fifo string) {
	if file, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = file.Close()
	}
}

// checkClaims requires Detect to report exactly the fixture's claims, and a
// run of the fake CLI to behave as every yes or no says (ADR-0109). An unknown
// is not checked.
func checkClaims(t *testing.T, fixture CLIFixture) {
	t.Helper()
	argv := filepath.Join(t.TempDir(), "argv")
	// A fake that consumes its arguments saves them in $argv first.
	record := "printf '%s\\n' \"${argv:-$*}\" >" + quote(argv) + "\n"
	if fixture.WithUsage == "" {
		t.Fatal("fixture script is missing")
	}
	adapter, workspace := fixture.New(t, record+fixture.WithUsage)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	report, err := adapter.Detect(ctx)
	got := Claims{report.Streaming, report.StructuredOutput, report.UsageReporting}
	if err != nil || !report.Available || !reflect.DeepEqual(got, fixture.Claims) {
		t.Fatalf("claims = %s, want %s (%v)", claimText(got), claimText(fixture.Claims), err)
	}
	progress := 0
	input := agent.AgentExecutionInput{Workspace: workspace, Task: "work"}
	var output agent.AgentExecutionOutput
	if normalized, ok := adapter.(agent.NormalizedProgressAdapter); ok {
		output, err = normalized.ExecuteWithNormalizedProgress(ctx, input, func(events.Type, events.Payload) { progress++ })
	} else {
		output, err = adapter.Execute(ctx, input)
	}
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	checkStreamingClaim(t, got.Streaming, progress)
	checkStructuredClaim(t, got.StructuredOutput, argv)
	if usage := got.UsageReporting; usage != nil && *usage != (output.Usage != nil) {
		t.Fatalf("usage reporting = %t, but the run's usage is %+v", *usage, output.Usage)
	}
}

func checkStreamingClaim(t *testing.T, claim *bool, progress int) {
	t.Helper()
	if claim != nil && *claim != (progress > 0) {
		t.Fatalf("streaming = %t, but the run reported %d progress events", *claim, progress)
	}
}

// checkStructuredClaim reads the run's arguments: a schema flag is the way a
// CLI is asked for structured output.
func checkStructuredClaim(t *testing.T, claim *bool, argv string) {
	t.Helper()
	if claim == nil {
		return
	}
	arguments, err := os.ReadFile(argv)
	if err != nil {
		t.Fatal(err)
	}
	if *claim != strings.Contains(string(arguments), "-schema") {
		t.Fatalf("structured output = %t, but the CLI ran with %q", *claim, arguments)
	}
}

func claimText(c Claims) string {
	word := func(claim *bool) string {
		if claim == nil {
			return "unknown"
		}
		if *claim {
			return "yes"
		}
		return "no"
	}
	return "streaming " + word(c.Streaming) + ", structured output " + word(c.StructuredOutput) + ", usage " + word(c.UsageReporting)
}
