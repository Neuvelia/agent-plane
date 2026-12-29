//go:build windows

package shell

import (
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func TestAllowlistComparesWindowsPathsWithoutCase(t *testing.T) {
	node, marker := launchNode(t)
	allowed := graph.CommandSet{Declared: true, Names: []string{strings.ToUpper(os.Args[0])}}
	requireStarted(t, runLaunch(node, LaunchPolicy{Commands: allowed}), marker)
}
