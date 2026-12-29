package archtest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// pinnedAction is an action or reusable workflow of another repository at a
// full commit SHA. A tag or a branch can move to other code; a commit cannot.
var pinnedAction = regexp.MustCompile(`^[\w.-]+/[\w.-]+(/[^@\s]+)?@[0-9a-f]{40}$`)

// exactVersion is the comment that says which release the commit is.
var exactVersion = regexp.MustCompile(`^# v\d+\.\d+\.\d+$`)

// actionFile is a composite action. Its own steps can use other actions, and a
// workflow can call it from any directory.
var actionFile = regexp.MustCompile(`^action\.ya?ml$`)

// roadmap: REL1-AC9
func TestExternalActionsArePinnedByCommit(t *testing.T) {
	root := repoRoot(t)
	references := 0
	for _, path := range workflowFiles(t, root) {
		content, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		found, problems, err := checkActionPins(content)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		}
		for _, problem := range problems {
			t.Errorf("%s:%s", path, problem)
		}
		references += found
	}
	if references == 0 {
		t.Error("no `uses:` found under .github/; this test checks nothing")
	}
}

// workflowFiles lists the YAML files under .github/ and every composite action
// in the repository, relative to root.
func workflowFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		extension := filepath.Ext(path)
		isYAML := extension == ".yml" || extension == ".yaml"
		underGitHub := strings.HasPrefix(filepath.ToSlash(relative), ".github/")
		if isYAML && underGitHub || actionFile.MatchString(entry.Name()) {
			files = append(files, relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// checkActionPins returns the number of `uses` keys in a workflow or action
// file and one "line: problem" for each that is neither local nor pinned. It
// reads the parsed YAML, so quoting and flow style cannot hide a reference.
func checkActionPins(content []byte) (int, []string, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(content, &document); err != nil {
		return 0, nil, err
	}
	references := usesValues(&document)
	var problems []string
	for _, reference := range references {
		if problem := pinProblem(reference); problem != "" {
			problems = append(problems, fmt.Sprintf("%d: uses: %s: %s", reference.Line, reference.Value, problem))
		}
	}
	return len(references), problems, nil
}

func usesValues(node *yaml.Node) []*yaml.Node {
	var values []*yaml.Node
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 1 && node.Content[i-1].Value == "uses" {
			values = append(values, child)
		}
		values = append(values, usesValues(child)...)
	}
	return values
}

func pinProblem(reference *yaml.Node) string {
	if strings.HasPrefix(reference.Value, "./") {
		return "" // a file of this repository, at the same commit
	}
	if !pinnedAction.MatchString(reference.Value) {
		return "pin it to a full 40-character commit SHA, not a tag, a branch or a short SHA (REL1 requirement 9)"
	}
	if !exactVersion.MatchString(reference.LineComment) {
		return "name the exact version of the commit in a comment on the same line, such as `# v4.3.1`"
	}
	return ""
}

func TestActionPinCheck(t *testing.T) {
	const sha = "34e114876b0b11c390a56381ad16ebd13914f8d5"
	cases := []struct {
		name, step string
		accepted   bool
	}{
		{"commit with version", "uses: actions/checkout@" + sha + " # v4.3.1", true},
		{"quoted commit with version", `uses: "actions/checkout@` + sha + `" # v4.3.1`, true},
		{"action in a subdirectory", "uses: github/codeql-action/init@" + sha + " # v4.3.1", true},
		{"local action", "uses: ./.github/actions/setup", true},
		{"major tag", "uses: actions/checkout@v4", false},
		{"exact tag", "uses: actions/checkout@v4.3.1 # v4.3.1", false},
		{"branch", "uses: actions/checkout@main # v4.3.1", false},
		{"short SHA", "uses: actions/checkout@34e1148 # v4.3.1", false},
		{"SHA one character short", "uses: actions/checkout@" + sha[1:] + " # v4.3.1", false},
		{"no ref", "uses: actions/checkout # v4.3.1", false},
		{"container image", "uses: docker://alpine:3.20 # v3.20.0", false},
		{"no version comment", "uses: actions/checkout@" + sha, false},
		{"major version comment", "uses: actions/checkout@" + sha + " # v4", false},
		{"other comment", "uses: actions/checkout@" + sha + " # checkout", false},
		{"quoted key", `"uses": actions/checkout@v4`, false},
		{"flow style", "{uses: actions/checkout@v4}", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workflow := "jobs:\n  check:\n    steps:\n      - " + tc.step + "\n"
			found, problems, err := checkActionPins([]byte(workflow))
			if err != nil {
				t.Fatal(err)
			}
			if found != 1 {
				t.Fatalf("found %d references, want 1", found)
			}
			if accepted := len(problems) == 0; accepted != tc.accepted {
				t.Errorf("accepted = %t, want %t: %q", accepted, tc.accepted, problems)
			}
		})
	}
}

func TestActionPinCheckReadsReusableWorkflows(t *testing.T) {
	workflow := "jobs:\n  release:\n    uses: owner/repository/.github/workflows/release.yml@main\n"
	_, problems, err := checkActionPins([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "3: ") {
		t.Errorf("problems = %q, want one on line 3", problems)
	}
}
