package main

import (
	"agentplane/internal/domain/run"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/term"

	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/runtime"
)

// decidedByFlag is the comment recorded with a decision of --approve or
// --reject.
const decidedByFlag = "decided by command-line flag"

// hangupGrace is how long the prompt waits for a cancellation after its input
// ends. A closing terminal ends the input before its SIGHUP has cancelled the
// run (#509); without the wait that run would be recorded as failed and exit 4
// instead of cancelled and 130. Neither can be resumed. Ctrl+D waits this long
// too.
const hangupGrace = 250 * time.Millisecond

// cliDecisions answers human nodes from --approve/--reject flags first and,
// on an interactive terminal, by prompting. It never decides unlisted nodes
// without a person: preflight fails instead (ADR-0017).
type cliDecisions struct {
	flags  map[string]bool // node ID -> approve
	prompt *bufio.Reader   // nil when not interactive
	out    io.Writer
	// turn serializes interactive prompts: nodes in one batch may ask at the
	// same time, but a person answers one question at a time, and one
	// terminal reader must never be shared between concurrent readers.
	turn chan struct{}
	// after replaces time.After in tests; nil uses it.
	after func(time.Duration) <-chan time.Time
}

//nolint:gocognit,gocyclo // legacy size, split in stage 3c of docs/audits/2026-11-16-clean-architecture-refactor-plan.md
func (c cliDecisions) Decide(ctx context.Context, req run.ApprovalRequest) (run.Decision, error) {
	if approve, ok := c.flags[req.NodeID]; ok {
		return run.Decision{Approve: approve, Comment: decidedByFlag}, nil
	}
	if c.prompt == nil || c.turn == nil {
		return run.Decision{}, errors.New("no interactive terminal")
	}
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return run.Decision{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return run.Decision{}, err
	}
	fmt.Fprintf(c.out, "\nApproval needed for node %q\n", req.NodeID)
	if req.Prompt != "" {
		_, _ = fmt.Fprintf(c.out, "  %s\n", promptText(req.Prompt)) // the answer is read either way
	}
	for _, item := range req.Context {
		_, _ = fmt.Fprintf(c.out, "  %s: %s\n", escapeText(item.Name), promptText(item.Value))
		if item.Truncated {
			_, _ = fmt.Fprintf(c.out, "  (cut: the end of this value is not shown; the request keeps at most %d bytes)\n", events.MaxApprovalContextValue)
		}
	}
	answers := make(chan string, 1)
	go func() {
		defer close(answers)
		for {
			fmt.Fprint(c.out, "Approve? [y/n] ")
			line, err := c.prompt.ReadString('\n')
			if err != nil {
				return // a line cut by the end of the input is no answer
			}
			answer := strings.ToLower(strings.TrimSpace(line))
			if answer == "y" || answer == "yes" || answer == "n" || answer == "no" {
				answers <- answer
				return
			}
		}
	}()
	select {
	case <-ctx.Done():
		// The reader goroutine may stay blocked in ReadString until the process
		// exits. That is safe: ctx is already cancelled, and every later Decide
		// re-checks ctx after taking its turn, so no second reader ever starts
		// on the same terminal.
		return run.Decision{}, ctx.Err()
	case answer, ok := <-answers:
		if !ok {
			return run.Decision{}, c.endOfInput(ctx)
		}
		return run.Decision{Approve: strings.HasPrefix(answer, "y"), Comment: "decided interactively"}, nil
	}
}

// endOfInput is why a prompt whose input ended has no decision: the
// cancellation that arrives within hangupGrace, else the closed terminal.
func (c cliDecisions) endOfInput(ctx context.Context) error {
	after := c.after
	if after == nil {
		after = time.After
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-after(hangupGrace):
		return errors.New("terminal closed before a decision")
	}
}

// continuation starts every line of a prompt or context value after its first,
// so that a line break in one cannot start a line of the command. A line that the
// terminal itself wraps has no such mark.
const continuation = "\n    | "

// promptText is text of a request as the prompt shows it. It may hold anything a
// node printed, and it is what the person decides on: line breaks stay, on
// indented lines, and everything that could move the cursor, hide or reorder
// text is escaped.
func promptText(text string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	for i, line := range lines {
		lines[i] = escapeText(line)
	}
	return strings.Join(lines, continuation)
}

// escapeText writes every control, bidirectional and other non-graphic
// character of text as its Go escape.
func escapeText(text string) string {
	var out strings.Builder
	for _, r := range text {
		if unicode.IsGraphic(r) {
			out.WriteRune(r)
			continue
		}
		quoted := strconv.QuoteRune(r)
		out.WriteString(quoted[1 : len(quoted)-1])
	}
	return out.String()
}

// stdinInteractive is true only for a real terminal. Character devices such as
// /dev/null or /dev/zero are not terminals and must not be prompted.
func stdinInteractive() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

// decisionProvider returns nil when some human node could not be answered, so
// the runtime reports the missing provider before any node executes.
func decisionProvider(def *graph.Definition, approve, reject inputFlags, interactive bool, stdin io.Reader, out io.Writer) (runtime.DecisionProvider, error) {
	flags := map[string]bool{}
	human := map[string]bool{}
	for id, n := range def.Nodes {
		if n.Type == humanNodeType {
			human[id] = true
		}
	}
	ids := make([]string, 0, len(human))
	for id := range human {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	// Flag text is quoted only when it is a human node id: anything else may be
	// a value typed in the wrong place (F3.8 criterion 18).
	for _, group := range []struct {
		flag    string
		names   inputFlags
		approve bool
	}{{"--approve", approve, true}, {"--reject", reject, false}} {
		for position, id := range group.names {
			if !human[id] {
				return nil, fmt.Errorf("%s #%d does not name a human node (human nodes in this graph: %s)", group.flag, position+1, listOrNone(ids))
			}
			if _, dup := flags[id]; dup {
				return nil, fmt.Errorf("node %q has both or repeated --approve/--reject flags", id)
			}
			flags[id] = group.approve
		}
	}
	if len(human) == 0 {
		return nil, nil
	}
	provider := cliDecisions{flags: flags, out: out}
	if interactive {
		provider.prompt = bufio.NewReader(stdin)
		provider.turn = make(chan struct{}, 1)
		return provider, nil
	}
	for _, id := range ids {
		if _, ok := flags[id]; !ok {
			return nil, nil
		}
	}
	return provider, nil
}

func listOrNone(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return strings.Join(ids, ", ")
}
