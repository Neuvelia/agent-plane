package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Match Go's syntactic test discovery without loading or running the package.
func hasGoTest(path, content, name string) bool {
	if !goTestName(name) || !strings.HasSuffix(path, "_test.go") {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, content, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	for _, declaration := range file.Decls {
		fn, ok := declaration.(*ast.FuncDecl)
		if ok && fn.Name.Name == name && fn.Recv == nil && fn.Body != nil && testSignature(fn.Type) {
			return true
		}
	}
	return false
}

func goTestName(name string) bool {
	suffix, ok := strings.CutPrefix(name, "Test")
	first, _ := utf8.DecodeRuneInString(suffix)
	return ok && !unicode.IsLower(first)
}

func testSignature(signature *ast.FuncType) bool {
	if signature.TypeParams != nil || signature.Results.NumFields() != 0 || signature.Params.NumFields() != 1 {
		return false
	}
	pointer, ok := signature.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	// Like go test, allow an aliased or dot import of testing.
	switch target := pointer.X.(type) {
	case *ast.SelectorExpr:
		return target.Sel.Name == "T"
	case *ast.Ident:
		return target.Name == "T"
	}
	return false
}
