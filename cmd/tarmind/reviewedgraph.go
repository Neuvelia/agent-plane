package main

import (
	"errors"
	"io/fs"
	"net/http"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// readReviewedDefinition reads the graph file once; the returned definition and
// bytes are what a served run executes. With a reviewed version, bytes of any
// other version are refused (ADR-0021). Errors are *api.StartError.
func readReviewedDefinition(path, reviewed string) (*graph.Definition, []byte, error) {
	def, data, err := readDefinitionBytes(path)
	if reviewed == "" {
		if err != nil {
			return nil, nil, &api.StartError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
		}
		return def, data, nil
	}
	var unreadable *fs.PathError
	if errors.As(err, &unreadable) {
		return nil, nil, &api.StartError{Status: http.StatusUnprocessableEntity, Message: err.Error()}
	}
	// Bytes that no longer parse, or have no version, are not the reviewed graph.
	if err == nil {
		if version, verr := yamlgraph.SemanticVersion(def); verr == nil && version == reviewed {
			return def, data, nil
		}
	}
	return nil, nil, &api.StartError{Status: http.StatusConflict, Code: "graph_changed", Message: "the graph file changed since it was reviewed"}
}
