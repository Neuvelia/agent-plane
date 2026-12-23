package agentctl

// The warnings name what a reader has to review by hand, because the importer
// cannot tell whether a script depends on it.
const (
	emptyEnvironment = "a shell node starts with an empty environment; a script that needs PATH, HOME or another variable must add it to env_allowlist"
	evaluatedAgain   = "a command that evaluates its argument again (such as eval, trap, sh -c, ssh, let, (( )), [[ x -eq y ]], an array subscript) can still execute the value; review this script"
	timeoutPerItem   = "timeout_s limits the node of each item on its own here; whether agentctl meant it for each item or for the whole foreach is not known"
	oneWord          = "a value at an unquoted placeholder is now one literal word: it is not split at blanks, file name, brace and tilde expansion do not apply, it is no pattern or regular expression, and an empty value is still an argument; review for loops, option lists, case patterns and [[ ]] matches that relied on this"
)

func trailingNewline(id string) string {
	return "the stdout of " + id + " keeps its trailing newline, also in a comparison or a path; print it without one (printf '%s') if the script needs that"
}
