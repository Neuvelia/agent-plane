package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/resume"
	"agentplane/internal/domain/secrets"
)

// What `runs resume` prints by itself does not pass the redactor of the runtime:
// the path names of a refusal and of a warning, and the result of a resume that only finishes a
// run. Both are masked here.

const maskedText = "***"

// secretMask hides the values the run is configured with that are set now. A
// value changed since the first process is not known (F3.3-Q15).
type secretMask struct {
	forms []string
	// missing are the graph secrets that could not be read, sorted.
	missing []string
}

// newSecretMask takes the --redact-env values and reads the assigned secrets of
// the graph.
func newSecretMask(ctx context.Context, def *graph.Definition, redactions []string) secretMask {
	mask := secretMask{}
	values := slices.Clone(redactions)
	plan := graph.PlanSecrets(def)
	for _, name := range plan.Assigned() {
		value, err := secretResolver().Resolve(ctx, plan.Refs[name])
		if err != nil || value.Reveal() == "" {
			mask.missing = append(mask.missing, name)
			continue
		}
		values = append(values, value.Reveal())
	}
	for _, value := range values {
		for _, form := range secrets.Forms(value) {
			mask.add(string(form))
		}
	}
	return mask
}

// add also takes the form a JSON document would show.
func (m *secretMask) add(form string) {
	m.forms = append(m.forms, form)
	if encoded, err := json.Marshal(form); err == nil {
		if escaped := string(encoded[1 : len(encoded)-1]); escaped != form {
			m.forms = append(m.forms, escaped)
		}
	}
}

// apply replaces every stretch of text that any form covers, overlapping forms
// included.
func (m secretMask) apply(text string) string {
	covered := make([]bool, len(text))
	for _, form := range m.forms {
		for from := 0; form != ""; {
			i := strings.Index(text[from:], form)
			if i < 0 {
				break
			}
			for j := from + i; j < from+i+len(form); j++ {
				covered[j] = true
			}
			from += i + 1
		}
	}
	var out strings.Builder
	for i := range len(text) {
		switch {
		case !covered[i]:
			out.WriteByte(text[i])
		case i == 0 || !covered[i-1]:
			out.WriteString(maskedText)
		}
	}
	return out.String()
}

// maskedWriter masks what is written through it, one write at a time.
type maskedWriter struct {
	w    io.Writer
	mask secretMask
}

func (w maskedWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.w, w.mask.apply(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// maskedOutput is the output of a resume that only finishes the run. It may
// show a graph that holds a secret, which every other resume refuses.
func (l loadedResume) maskedOutput(ctx context.Context, o runOutput) runOutput {
	mask := newSecretMask(ctx, l.graph.def, l.launch.redactions)
	if graphHoldsSecret(l.graph.def, l.graph.bytes, mask.forms) {
		o.stdout, o.stderr = maskedWriter{o.stdout, mask}, maskedWriter{o.stderr, mask}
	}
	return o
}

// terminalSafe is a file name as it is, or quoted when it holds a character a
// terminal would act on or not show.
func terminalSafe(name string) string {
	if strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return strconv.Quote(name)
	}
	return name
}

// plannerFailure prepares what the planner answered for printing: file names
// and Git messages are untrusted text that may hold a secret.
func (l loadedResume) plannerFailure(ctx context.Context, err, unobserved error) error {
	var refusal *resume.Refusal
	switch {
	case errors.Is(err, resume.ErrLeftoversNotObserved) && unobserved != nil:
		mask := newSecretMask(ctx, l.graph.def, l.launch.redactions)
		text := terminalSafe(mask.apply(unobserved.Error()))
		if len(mask.missing) > 0 {
			text = "set the secrets of the graph to see why (" + strings.Join(mask.missing, ", ") + ")"
		}
		return refused(fmt.Errorf("what an interrupted node run left in the workspace cannot be checked: %s", text))
	case errors.As(err, &refusal) && len(refusal.Paths) > 0:
		return maskedRefusal(*refusal, newSecretMask(ctx, l.graph.def, l.launch.redactions))
	}
	return err
}

// maskedRefusal is refusal with its path names masked, in the text too, where
// they are quoted. Without every secret of the graph no name can be cleared, so
// none is shown.
func maskedRefusal(refusal resume.Refusal, mask secretMask) *resume.Refusal {
	refusal.Detail = mask.applyQuoted(refusal.Detail)
	paths := slices.Clone(refusal.Paths)
	for i := range paths {
		paths[i].Path = mask.apply(paths[i].Path)
	}
	if len(mask.missing) > 0 {
		paths = nil
		refusal.Detail += mask.hiddenNote()
	}
	refusal.Paths = paths
	return &refusal
}

// hiddenNote says why no file name is shown.
func (m secretMask) hiddenNote() string {
	return fmt.Sprintf(". File names are not shown, because a name may hold the value of a secret that is not set (%s); set it as for the run and repeat the command", strings.Join(m.missing, ", "))
}

// applyQuoted masks the names that a text of the planner quotes. Each is
// unquoted first, so that an escape cannot hide a value, and all of them are
// hidden while a secret is missing.
func (m secretMask) applyQuoted(text string) string {
	var out strings.Builder
	for {
		start := strings.IndexByte(text, '"')
		if start < 0 {
			return out.String() + text
		}
		out.WriteString(text[:start])
		quoted, err := strconv.QuotedPrefix(text[start:])
		if err != nil { // not a quoted name; nothing of the planner does this
			return out.String() + m.apply(text[start:])
		}
		name, _ := strconv.Unquote(quoted) // QuotedPrefix returned a valid one
		if len(m.missing) > 0 {
			name = maskedText
		}
		out.WriteString(strconv.Quote(m.apply(name)))
		text = text[start+len(quoted):]
	}
}

// maskedWarnings is warnings with the file names they quote masked (F3.3-Q14).
// The secrets are read only when a warning quotes a name.
func (l loadedResume) maskedWarnings(ctx context.Context, warnings []resume.Warning) []resume.Warning {
	quotes := func(w resume.Warning) bool { return strings.Contains(w.Text, `"`) }
	if !slices.ContainsFunc(warnings, quotes) {
		return warnings
	}
	mask := newSecretMask(ctx, l.graph.def, l.launch.redactions)
	shown := slices.Clone(warnings)
	for i := range shown {
		if quotes(shown[i]) {
			shown[i].Text = mask.applyQuoted(shown[i].Text)
		}
	}
	return shown
}
