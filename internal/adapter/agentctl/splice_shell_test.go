//go:build unix

package agentctl

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// spliceCase is one accepted script and the same script reading the item from a
// variable, which the shell can never take as syntax.
type spliceCase struct{ spliced, variable string }

// neighbours are all texts of one and two printable ASCII bytes.
func neighbours() []string {
	var one []string
	for c := ' '; c <= '~'; c++ {
		one = append(one, string(c))
	}
	out := append([]string{}, one...)
	for _, a := range one {
		for _, b := range one {
			out = append(out, a+b)
		}
	}
	return out
}

// acceptedSplice builds the case, or false when the importer refuses it.
func acceptedSplice(before, after, item string) (spliceCase, bool) {
	const head = "printf '<%s>' "
	script := head + before + "{{ item }}" + after
	found := scanPlaceholders(script)
	if len(found) != 1 || unsafeSplice(script, found[0], item) != "" {
		return spliceCase{}, false
	}
	p, variable := found[0], "\"$I\""
	if p.quoting == doubleQuoted {
		variable = "${I}"
	}
	return spliceCase{script[:p.start] + item + script[p.end:], script[:p.start] + variable + script[p.end:]}, true
}

// acceptedCases splits the accepted scripts: those that stay one printf, and
// those a neighbour splits into several commands. A > could write a file, so
// TestSplicePositions covers it instead.
func acceptedCases(item string) (single, split []spliceCase) {
	add := func(before, after string) {
		text := before + after
		if strings.Contains(text, ">") {
			return
		}
		c, ok := acceptedSplice(before, after, item)
		switch {
		case !ok:
		// At command position an = after the item is the script's own
		// assignment to a name that holds the item, which "$I" cannot spell.
		case strings.ContainsAny(text, "();|&<") && strings.Contains(after, "="):
		case strings.ContainsAny(text, "();|&<"):
			split = append(split, c)
		default:
			single = append(single, c)
		}
	}
	for _, text := range neighbours() {
		add(text, "")
		add("", text)
		if len(text) == 2 {
			add(text[:1], text[1:])
		}
	}
	return single, split
}

// batch runs every case in one shell process and returns what each half prints.
// wrap isolates a case that may not parse.
func batch(t *testing.T, shell, item string, cases []spliceCase, wrap func(string) string) []string {
	t.Helper()
	var script strings.Builder
	script.WriteString("I=" + item + "\n")
	for _, c := range cases {
		script.WriteString(wrap(c.spliced) + "\nprintf '\\001'\n" + wrap(c.variable) + "\nprintf '\\001'\n")
	}
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "cases.sh")
	if err := os.WriteFile(path, []byte(script.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	// A file for a pattern to match, if one got through.
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shell, path)
	// An empty PATH leaves the builtins only.
	cmd.Dir, cmd.Env = dir, []string{"PATH=", "HOME=/nonexistent"}
	out, _ := cmd.Output()
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatalf("%s wrote files: %v %v", shell, files, err)
	}
	parts := strings.Split(string(out), "\x01")
	if len(parts) != 2*len(cases)+1 {
		t.Fatalf("%s ran %d of %d cases", shell, len(parts)/2, len(cases))
	}
	return parts
}

func compareSplices(t *testing.T, shell, item string, cases []spliceCase, parts []string) {
	t.Helper()
	failures := 0
	for i, c := range cases {
		got, want := parts[2*i], parts[2*i+1]
		// A script that the neighbour alone breaks prints nothing either way.
		if got == want && (strings.Contains(got, item) || want == "") {
			continue
		}
		if failures++; failures <= 10 {
			t.Errorf("%s: %q printed %q, the item as data printed %q", shell, c.spliced, got, want)
		}
	}
}

// Every accepted script, for all printable neighbours of one and two bytes,
// behaves as the script that reads the item from a variable, and one printf
// also prints the item.
func TestAcceptedSplicesPrintTheItem(t *testing.T) {
	// command eval keeps a script that a neighbour broke from ending the shell.
	plain := func(s string) string { return "command eval " + shellQuote(s) + " 2>/dev/null" }
	// Where a neighbour splits the script, the item may name a command that does
	// not exist: the status shows that both forms ran the same. The split can also
	// leave a job in the background and then end the subshell, as "." without a
	// file does in a POSIX mode bash, so nothing inside the subshell can wait for
	// the job. The substitution does: it reads until every writer has closed the
	// output, and only then does the outer shell print it with the status.
	isolated := func(s string) string {
		return "out=$(" + plain(s) + `); printf '%s %s' "$out" "$?"`
	}
	shells := []string{"/bin/sh", "bash"}
	for _, item := range []string{"b,c", "i", "2"} {
		single, split := acceptedCases(item)
		if len(single) < 1000 || len(split) < 100 {
			t.Fatalf("item %q: only %d and %d cases are accepted", item, len(single), len(split))
		}
		for _, shell := range shells {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Logf("no %s", shell)
				continue
			}
			compareSplices(t, path, item, single, batch(t, path, item, single, plain))
			// Each split case costs a process, so one item is enough.
			if item == "i" {
				compareSplices(t, path, "", split, batch(t, path, item, split, isolated))
			}
		}
		t.Log(item + ": " + strconv.Itoa(len(single)) + " single, " + strconv.Itoa(len(split)) + " split")
	}
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
