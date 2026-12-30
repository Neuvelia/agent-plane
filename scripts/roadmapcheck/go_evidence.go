package main

import (
	"go/ast"
	"go/parser"
	"go/scanner"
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

// Scan tokens so examples inside Go strings cannot count as evidence or
// produce orphan warnings. ADR-0038 uses line comments, including comma lists.
func goCommentTags(content string) []string {
	file := token.NewFileSet().AddFile("", -1, len(content))
	var lexer scanner.Scanner
	lexer.Init(file, []byte(content), func(token.Position, string) {}, scanner.ScanComments)
	var tags []string
	for {
		_, kind, literal := lexer.Scan()
		if lexer.ErrorCount != 0 {
			return nil
		}
		if kind == token.EOF {
			return tags
		}
		if kind != token.COMMENT || !strings.HasPrefix(literal, "//") {
			continue
		}
		list, ok := strings.CutPrefix(strings.TrimSpace(literal[2:]), "roadmap:")
		if !ok {
			continue
		}
		tags = append(tags, goTagList(list)...)
	}
}

func goTagList(list string) []string {
	var tags []string
	for item := range strings.SplitSeq(list, ",") {
		fields := strings.Fields(item)
		if len(fields) == 0 || !criterionIDPattern.MatchString(fields[0]) {
			break
		}
		tags = append(tags, fields[0])
		if len(fields) > 1 {
			break
		}
	}
	return tags
}
