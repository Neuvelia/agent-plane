package claudecode

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

// projectSettingsDir and projectSettingsFiles are the workspace-controlled
// Claude Code settings sources: a settings file can declare hooks, which are
// arbitrary commands outside the file-tools-only rule (ADR-0051 D4).
const projectSettingsDir = ".claude"

var projectSettingsFiles = []string{"settings.json", "settings.local.json"}

// guardLiftedBy is the exit condition shared by every refusal of the guard.
const guardLiftedBy = "; this account-token mode guard (ADR-0081) is lifted once the F1.2b spike verifies that --setting-sources \"\" loads no project settings, or run with ANTHROPIC_API_KEY instead"

// accountTokenGuard is the fail-closed guard the owner chose on 2026-12-22
// (ADR-0081, option A) for account-token mode, which runs without --bare:
// it refuses an empty token and a workspace with project settings before the
// CLI starts. API-key mode is unchanged.
func accountTokenGuard(mode authMode, env []string, workspace string) error {
	if mode != accountTokenMode {
		return nil
	}
	if err := requireAccountToken(env); err != nil {
		return err
	}
	return refuseProjectSettings(workspace)
}

// requireAccountToken refuses an account token that is delivered to the CLI
// but empty or only whitespace, whether environment_refs or secret_env named
// it: the CLI could then fall back to another credential source, such as the
// keychain (ADR-0081 guard). The message names the variable only. A missing
// variable is left to environment, which reports it as today.
func requireAccountToken(env []string) error {
	value, ok := cliproc.Value(env, accountTokenName)
	if ok && strings.TrimSpace(value) == "" {
		return fail("environment", accountTokenName+" is set but empty; set it to the token from `claude setup-token`", nil)
	}
	return nil
}

// refuseProjectSettings fails closed when the directory the CLI will run in
// holds a project settings source, until the spike confirms that
// `--setting-sources ""` loads none (ADR-0081 guard). Entries are inspected
// with Lstat, so a symlinked .claude, and a symlink, directory or any other
// entry under a settings file name, also refuse. A regular file named .claude
// cannot hold settings and is allowed. Only the relative name is reported,
// never the content. It runs on every Execute, so on every attempt: a file the
// agent wrote in an earlier attempt refuses the next one.
func refuseProjectSettings(workspace string) error {
	dir := filepath.Join(workspace, projectSettingsDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return settingsRefusal(projectSettingsDir, err)
	}
	if !info.IsDir() {
		return nil
	}
	for _, name := range projectSettingsFiles {
		rel := projectSettingsDir + "/" + name
		_, err := os.Lstat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		return settingsRefusal(rel, err)
	}
	return nil
}

// settingsRefusal reports rel, relative to the workspace, as claude_environment.
func settingsRefusal(rel string, cause error) error {
	return fail("environment", "the workspace contains "+rel+", which Claude Code may load as project settings with hooks; remove it"+guardLiftedBy, cause)
}
