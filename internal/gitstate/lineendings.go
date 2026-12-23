package gitstate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
)

// gitTrue is the canonical spelling of a true Git boolean.
const gitTrue = "true"

// LineEndings is the user's effective core.autocrlf and core.eol. The zero
// value passes nothing. It holds only values its constructor accepted, so it
// cannot carry other configuration into a Git command.
type LineEndings struct{ autoCRLF, eol string }

// NewLineEndings normalises the two values as Git reads them; "" means unset.
func NewLineEndings(autoCRLF, eol string) (LineEndings, error) {
	var result LineEndings
	switch strings.ToLower(autoCRLF) {
	case "":
	case "input":
		result.autoCRLF = "input"
	case gitTrue, "yes", "on", "1":
		result.autoCRLF = gitTrue
	case "false", "no", "off", "0":
		result.autoCRLF = "false"
	default:
		return LineEndings{}, errors.New("core.autocrlf must be true, false or input")
	}
	switch value := strings.ToLower(eol); value {
	case "lf", "crlf", "native":
		result.eol = value
	default: // Git ignores an unknown core.eol
	}
	return result, nil
}

func (l LineEndings) config() []string {
	var config []string
	if l.autoCRLF != "" {
		config = append(config, "-c", "core.autocrlf="+l.autoCRLF)
	}
	if l.eol != "" {
		config = append(config, "-c", "core.eol="+l.eol)
	}
	return config
}

type lineEndingsKey struct{}

// WithLineEndings makes every Run under ctx use l. A context carries it because
// the calls for one source are spread over the worktree manager, the source
// guard, Gates, diff capture and adapters, which share nothing else.
func WithLineEndings(ctx context.Context, l LineEndings) context.Context {
	return context.WithValue(ctx, lineEndingsKey{}, l)
}

func lineEndingsFrom(ctx context.Context) LineEndings {
	l, _ := ctx.Value(lineEndingsKey{}).(LineEndings)
	return l
}

// EffectiveLineEndings reads the settings the user's own Git applies in dir.
// Git for Windows sets core.autocrlf in its system configuration, so ignoring
// it would show converted files as modified (ADR-0082 section 1a). Elsewhere
// system and global configuration stay ignored and the result is empty.
func EffectiveLineEndings(ctx context.Context, dir string) (LineEndings, error) {
	if runtime.GOOS != windowsOS {
		return LineEndings{}, nil
	}
	return readLineEndings(ctx, dir)
}

// readLineEndings is the only Git call that sees system and global
// configuration. It reads two keys and changes nothing.
func readLineEndings(ctx context.Context, dir string) (LineEndings, error) {
	result, err := run(ctx, dir, RunOptions{}, userEnvironment, "config", "--null", "--get-regexp", `^core\.(autocrlf|eol)$`)
	var failure *RunError
	if errors.As(err, &failure) && failure.Class == RunExit && failure.ExitCode == 1 {
		return LineEndings{}, nil // neither key is set
	}
	if err != nil {
		return LineEndings{}, fmt.Errorf("read core.autocrlf and core.eol: %w", err)
	}
	values := map[string]string{}
	for _, entry := range strings.Split(string(result.Stdout), "\x00") {
		key, value, hasValue := strings.Cut(entry, "\n")
		if !hasValue {
			value = gitTrue // a key without "=" is a true boolean
		}
		values[key] = value // Git lists the winning value last
	}
	return NewLineEndings(values["core.autocrlf"], values["core.eol"])
}

// configLocations are the variables that decide where Git looks for the user's
// system and global configuration.
var configLocations = []string{"HOME", "HOMEDRIVE", "HOMEPATH", "USERPROFILE", "PROGRAMDATA", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM"}

// userEnvironment is Environment with the user's configuration locations.
func userEnvironment(gitPath string) []string {
	env := slices.DeleteFunc(Environment(gitPath), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(configLocations, name)
	})
	for _, name := range configLocations {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}
