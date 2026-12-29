package run

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// declared counts the constants of typeName in file.
func declared(t *testing.T, file, typeName string) int {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(parsed, func(node ast.Node) bool {
		if spec, ok := node.(*ast.ValueSpec); ok {
			if id, ok := spec.Type.(*ast.Ident); ok && id.Name == typeName {
				n += len(spec.Names)
			}
		}
		return true
	})
	return n
}

func TestEveryFailureKindIsKnown(t *testing.T) {
	kinds := []FailureKind{
		FailureNeedsIntervention, FailureExecutor, FailureRejected, FailureBinding, FailureOutputContract,
		FailureGraphOutput, FailureScheduler, FailureTimeout, FailureShutdown, FailurePolicyBlocked,
		FailureBaselineGreen, FailureCheckBroken, FailureGoldenBroken, FailureCheckUnproven,
	}
	if n := declared(t, "result.go", "FailureKind"); n != len(kinds) {
		t.Fatalf("result.go declares %d failure kinds; add the new one here and to Known", n)
	}
	for _, kind := range kinds {
		if !kind.Known() {
			t.Errorf("%q is not known", kind)
		}
	}
	if FailureKind("other").Known() {
		t.Error("an undeclared kind is known")
	}
}
