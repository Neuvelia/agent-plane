package agentctl

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// maxItems bounds one foreach list.
	maxItems = 100
	// maxIDLength bounds the node id of one item.
	maxIDLength = shownLimit
)

var (
	// plainItem holds no byte that the shell reads as syntax, quoting,
	// expansion or a pattern, and does not start like an option.
	plainItem   = regexp.MustCompile(`^[A-Za-z0-9_./:@%,][A-Za-z0-9_./:@%,+-]*$`)
	wholeNumber = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	// reservedWords are syntax to the shell when they stand unquoted.
	reservedWords = []string{"case", "coproc", "do", "done", "elif", "else", "esac", "fi", "for", "function", "if", "in", "select", "then", "time", "until", "while"}
	// yaml11Words are booleans or null to a YAML 1.1 reader.
	yaml11Words = []string{"y", "n", "yes", "no", "on", "off", "true", "false", "null"}
)

// readForeach accepts a literal list whose items every YAML reader and shell
// take as the same single word. Everything else is refused, never guessed.
func readForeach(n *sourceNode, value *yaml.Node, report *Report) {
	n.foreach = true
	switch {
	case n.kind == kindHuman:
		report.refuse(n.at("foreach"), "foreach on a human node is not imported", "no feature")
	case holds(value, "{{"):
		report.refuse(n.at("foreach"), "a dynamic foreach is not imported", "FX.1")
	case value.Kind != yaml.SequenceNode || len(value.Content) == 0:
		report.refuse(n.at("foreach"), "foreach must be a nonempty literal list", "no feature")
	case len(value.Content) > maxItems:
		report.refuse(n.at("foreach"), "foreach has more than "+strconv.Itoa(maxItems)+" items", "no feature")
	default:
		n.items = readItems(n, value.Content, report)
	}
}

// readItems names a refused item by its position and never quotes it.
func readItems(n *sourceNode, values []*yaml.Node, report *Report) []string {
	items := make([]string, 0, len(values))
	for i, value := range values {
		if reason := refusedItem(value); reason != "" {
			report.refuse(n.at("foreach"), "item #"+strconv.Itoa(i+1)+" "+reason, "no feature")
			continue
		}
		items = append(items, value.Value)
	}
	if len(items) != len(values) {
		return nil
	}
	return items
}

func refusedItem(value *yaml.Node) string {
	switch {
	case value.Kind != yaml.ScalarNode:
		return "is a list or a mapping"
	case value.ShortTag() == "!!int" && !wholeNumber.MatchString(value.Value):
		return "is a number that YAML readers write differently; quote it"
	case value.ShortTag() != "!!int" && value.ShortTag() != "!!str":
		return "is not a string or a whole number; quote it"
	case value.ShortTag() == "!!str" && ambiguousPlain(value):
		return "is an unquoted value that YAML readers type differently; quote it"
	}
	return refusedText(value.Value)
}

// ambiguousPlain reports an unquoted string that a YAML 1.1 reader may take for
// a number, a time, a boolean or null.
func ambiguousPlain(value *yaml.Node) bool {
	if value.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 || value.Value == "" {
		return false
	}
	return value.Value[0] >= '0' && value.Value[0] <= '9' || slices.Contains(yaml11Words, strings.ToLower(value.Value))
}

func refusedText(item string) string {
	switch {
	case len(item) > maxIDLength:
		return "is longer than " + strconv.Itoa(maxIDLength) + " characters"
	case !plainItem.MatchString(item):
		return "cannot be spliced into a script safely: only ASCII letters, digits and _ . / : @ % , + - are accepted, not starting with - or +"
	case slices.Contains(reservedWords, item):
		return "is a reserved word of the shell"
	}
	return ""
}
