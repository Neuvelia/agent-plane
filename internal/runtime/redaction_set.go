package runtime

import (
	"fmt"

	"agentplane/internal/domain/graph"
	"agentplane/internal/domain/run"
	"agentplane/internal/domain/secrets"
)

// resolvedSecret pairs a declared secret name with its resolved value for the
// redaction set only. The value is never formatted, stored or put in an error.
type resolvedSecret struct {
	name  string
	value string
}

const redactionBoundCode = "secret_redaction_bound_exceeded"

// newRedactionSet builds the run's redaction template: the --redact-env values
// and every resolved secret with the forms of secrets.Forms. A set beyond
// the bounds fails with a structured preflight diagnostic that names the source
// and the bound, never the value.
func newRedactionSet(logValues []string, resolved []resolvedSecret) (*logRedactor, error) {
	if len(resolved) > secrets.MaxSecrets {
		return nil, redactionBoundError("secrets", fmt.Sprintf("%d secrets were resolved but at most %d can be redacted", len(resolved), secrets.MaxSecrets),
			"assign fewer secrets to this run, or split the graph")
	}
	set := formCollector{seen: map[string]bool{}}
	for _, value := range logValues {
		set.addForm([]byte(value))
	}
	for _, s := range resolved {
		source := redactionSource{path: "secrets." + s.name, label: fmt.Sprintf("secret %q", s.name)}
		if err := set.add(source, s.value); err != nil {
			return nil, err
		}
	}
	return newByteRedactor(set.list)
}

// redactionSource says where a value came from, for diagnostics.
type redactionSource struct{ path, label string }

type formCollector struct {
	seen map[string]bool
	list [][]byte
}

func (c *formCollector) add(source redactionSource, value string) error {
	if len(value) > secrets.MaxSecretBytes {
		return redactionBoundError(source.path, fmt.Sprintf("%s is larger than the %d-byte redaction bound", source.label, secrets.MaxSecretBytes),
			"use a smaller secret; values above the bound cannot be reliably redacted")
	}
	forms := secrets.Forms(value)
	if len(forms) > secrets.MaxForms {
		return redactionBoundError(source.path, fmt.Sprintf("%s has %d redaction forms, more than the bound of %d", source.label, len(forms), secrets.MaxForms),
			"use a value with fewer lines; each line is redacted on its own")
	}
	for _, form := range forms {
		c.addForm(form)
	}
	return nil
}

func (c *formCollector) addForm(form []byte) {
	if len(form) > 0 && !c.seen[string(form)] {
		c.seen[string(form)] = true
		c.list = append(c.list, form)
	}
}

func redactionBoundError(path, message, suggestion string) error {
	return &run.PreflightError{Diagnostics: graph.ValidationResult{Diagnostics: []graph.Diagnostic{{
		Severity:   graph.SeverityError,
		Code:       redactionBoundCode,
		Message:    message,
		Location:   graph.DiagnosticLocation{Path: path},
		Suggestion: suggestion,
	}}}}
}
