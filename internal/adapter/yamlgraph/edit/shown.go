package edit

import (
	"regexp"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// longRun is a stretch of a message over graph.MaxNodeIDLength characters
// without a space, a quote or a dot: a name, which messages carry shortened.
var longRun = regexp.MustCompile(`[^ ."]{129,}`)

func shortenNames(text string) string { return longRun.ReplaceAllStringFunc(text, graph.ShownName) }

// shortenError shortens the names in what a refused operation says. Node, Edge
// and Path keep what the operation named.
func shortenError(err *Error) *Error {
	err.Message, err.Suggestion = shortenNames(err.Message), shortenNames(err.Suggestion)
	return err
}

// shortenQuery is shortenError for the answer of a query operation.
func shortenQuery(q *QueryResult) *QueryResult {
	if q != nil {
		q.Message = shortenNames(q.Message)
	}
	return q
}
