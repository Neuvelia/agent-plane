package capability

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Clients admit only the listed values, so a new constant must be listed.
func TestStatusesAndReasonsListEveryConstant(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "capability.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	statuses, reasons := 0, 0
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if id, ok := spec.Type.(*ast.Ident); ok && id.Name == "Status" && spec.Values != nil {
			statuses++
		}
		if name := spec.Names[0].Name; strings.HasPrefix(name, "Reason") && name != "Reasons" {
			reasons++
		}
		return true
	})
	if statuses != len(Statuses) || reasons != len(Reasons) {
		t.Fatalf("declared %d statuses and %d reasons, listed %d and %d", statuses, reasons, len(Statuses), len(Reasons))
	}
}
