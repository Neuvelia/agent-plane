package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"net/http"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// These tests pin the roadmap invariant "the cloud never executes arbitrary
// commands; no such endpoint locally either" for the loopback API.
//
// The local API does start work: POST /runs runs a graph file, and graph files
// contain Shell commands. That is by design (ADR-0019, ADR-0021). What is
// pinned here is narrower: no route takes a command in its request, and the
// route set cannot grow without a developer re-checking that. Commands reach
// the engine only from a graph file on disk, which POST /runs names by path or
// grant. PUT /graphs/save writes graph text to a granted file; that is the
// ADR-0021 write-trust contract, not an execution path, and its `text` field is
// not a command field. POST /graphs/edit applies ADR-0020 operations
// (set_config can change a Shell node's command) to in-memory text only; it
// never writes the file or starts a run.
//
// Only the sources of internal/api are scanned: it is the only package that
// registers HTTP routes (cmd/tarmind builds no mux of its own today).
// Request input outside bodies (query, form, header and path values) is
// checked by TestNoRouteReadsACommandOutsideTheBody for string-literal keys
// read through Get, Values, FormValue, PostFormValue and PathValue; direct
// indexing of r.Form, r.URL.Query() or r.Header is not scanned.

// routeInventory is every pattern registered on the router. A new route fails
// TestRouteInventoryIsPinned until it is added here, which is the moment to
// check that its request body carries no command, argv, script or environment
// (see TestNoRouteAcceptsACommand).
var routeInventory = []string{
	"DELETE /graphs/grants/{id}",
	"DELETE /repositories/grants/{grant}",
	"GET /approvals",
	"GET /capabilities",
	"GET /runs",
	"GET /runs/{id}",
	"GET /runs/{id}/artifacts/{artifact_id}",
	"GET /runs/{id}/events",
	"GET /runs/{id}/export",
	"POST /capabilities/check",
	"POST /graphs/edit",
	"POST /graphs/grants",
	"POST /graphs/open",
	"POST /graphs/permissions",
	"POST /graphs/stat",
	"POST /graphs/validate",
	"POST /repositories/grants",
	"POST /runs",
	"POST /runs/{id}/cancel",
	"POST /runs/{id}/decisions/{nodeRun}",
	"POST /runs/{id}/resume",
	"PUT /graphs/save",
}

// requestBodyTypes lists every type a handler decodes from a request body.
// TestEveryBodyDecodeSiteIsListed ties its length to the source.
var requestBodyTypes = []reflect.Type{
	reflect.TypeOf(startBody{}),
	reflect.TypeOf(resumeBody{}),
	reflect.TypeOf(decisionBody{}),
	reflect.TypeOf(validateBody{}),
	reflect.TypeOf(permissionsBody{}),
	reflect.TypeOf(grantBody{}),
	reflect.TypeOf(grantRef{}),
	reflect.TypeOf(openBody{}),
	reflect.TypeOf(editBody{}),
	reflect.TypeOf(saveBody{}),
	reflect.TypeOf(repositoryBody{}),
}

// forbiddenFields are JSON field names that would carry something to execute.
var forbiddenFields = []string{
	"command", "cmd", "commands", "args", "argv", "script", "shell", "exec",
	"executable", "program", "binary", "bin", "env", "environment", "stdin",
	"arguments",
}

// openFields lists body fields whose type is open (interface, json.RawMessage
// or a string-keyed map) and so can carry anything, including a command. Each
// entry is "Type.jsonname" with the reason it is acceptable.
var openFields = map[string]string{
	"editBody.ops": "ADR-0020 edit ops, decoded and validated by internal/adapter/yamlgraph/edit; set_config edits in-memory text, never writes or runs",
}

// decodeHelpers are the only functions allowed to decode a request body;
// decodeSingleJSON is the decoder the three readers share.
var decodeHelpers = []string{"decodeSingleJSON", "readJSON", "readJSONLimit", "readOptionalEmptyObject"}

// parsePackageSources parses the non-test Go files of this package.
func parsePackageSources(t *testing.T) []*ast.File {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	var files []*ast.File
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// registeredPatterns collects the first argument of every call to a method
// named HandleFunc or Handle. It assumes routes are registered that way on a
// *http.ServeMux; a pattern that is not a string literal is returned in
// dynamic so the inventory cannot be bypassed.
func registeredPatterns(files []*ast.File) (patterns, dynamic []string) {
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != gotoken.STRING {
				dynamic = append(dynamic, sel.Sel.Name)
				return true
			}
			pattern, _ := strconv.Unquote(lit.Value)
			patterns = append(patterns, pattern)
			return true
		})
	}
	sort.Strings(patterns)
	return patterns, dynamic
}

func TestRouteInventoryIsPinned(t *testing.T) {
	patterns, dynamic := registeredPatterns(parsePackageSources(t))
	if len(dynamic) > 0 {
		t.Fatalf("a route is registered with a pattern that is not a string literal (%v); use a literal so the route inventory can see it", dynamic)
	}
	want := append([]string(nil), routeInventory...)
	sort.Strings(want)
	if !reflect.DeepEqual(patterns, want) {
		t.Fatalf("the registered routes differ from routeInventory in route_inventory_test.go.\n"+
			"registered: %v\ninventory:  %v\n"+
			"Edit routeInventory in internal/api/route_inventory_test.go, and add the route's body type to requestBodyTypes there, only after checking that its request (body, query, headers, path values) takes no command, argv, script or environment; commands enter only through graph files on disk (ADR-0019, ADR-0021).",
			patterns, want)
	}
}

// bodyDecodeTypes returns the sorted, de-duplicated type names of the
// `&body` argument at every readJSON/readJSONLimit call site, resolved from the
// variable's declaration in the enclosing function. A site whose argument
// cannot be resolved is reported as "<unresolved ...>" so the comparison fails.
func bodyDecodeTypes(files []*ast.File) []string {
	set := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok && isBodyReadCall(call) {
					set[decodedTypeName(fn, call.Args[2])] = true
				}
				return true
			})
		}
	}
	return sortedKeys(set)
}

func isBodyReadCall(call *ast.CallExpr) bool {
	id, ok := call.Fun.(*ast.Ident)
	return ok && (id.Name == "readJSON" || id.Name == "readJSONLimit") && len(call.Args) >= 3
}

// decodedTypeName resolves `&name` to the type of `var name T` or
// `name := T{}` inside fn.
func decodedTypeName(fn *ast.FuncDecl, arg ast.Expr) string {
	unary, ok := arg.(*ast.UnaryExpr)
	if !ok || unary.Op != gotoken.AND {
		return "<unresolved non-&var argument>"
	}
	id, ok := unary.X.(*ast.Ident)
	if !ok {
		return "<unresolved non-&var argument>"
	}
	name := "<unresolved " + id.Name + ">"
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if typ := declaredTypeName(node, id.Name); typ != "" {
			name = typ
		}
		return true
	})
	return name
}

// declaredTypeName returns T if node is `var name T` or `name := T{}`.
func declaredTypeName(node ast.Node, name string) string {
	switch decl := node.(type) {
	case *ast.ValueSpec:
		typ, ok := decl.Type.(*ast.Ident)
		if ok && len(decl.Names) == 1 && decl.Names[0].Name == name {
			return typ.Name
		}
	case *ast.AssignStmt:
		if decl.Tok != gotoken.DEFINE || len(decl.Lhs) != 1 || len(decl.Rhs) != 1 {
			return ""
		}
		lhs, ok := decl.Lhs[0].(*ast.Ident)
		lit, isLit := decl.Rhs[0].(*ast.CompositeLit)
		if !ok || !isLit || lhs.Name != name {
			return ""
		}
		if typ, ok := lit.Type.(*ast.Ident); ok {
			return typ.Name
		}
	}
	return ""
}

func sortedKeys(set map[string]bool) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// decodingFunctions returns the sorted names of the functions that call a
// Decode or Unmarshal method (edit.Decode excepted: it parses edit operations
// from an already-read field, not a request body) or decodeSingleJSON.
func decodingFunctions(files []*ast.File) []string {
	set := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok && isBodyDecodeCall(call) {
					set[fn.Name.Name] = true
				}
				return true
			})
		}
	}
	return sortedKeys(set)
}

func isBodyDecodeCall(call *ast.CallExpr) bool {
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "decodeSingleJSON" {
		return true
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Decode" && sel.Sel.Name != "Unmarshal") {
		return false
	}
	pkg, isIdent := sel.X.(*ast.Ident)
	return !isIdent || pkg.Name != "edit"
}

func TestRequestBodiesAreDecodedOnlyByTheHelpers(t *testing.T) {
	got := decodingFunctions(parsePackageSources(t))
	want := append([]string(nil), decodeHelpers...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("functions that decode JSON: %v, want %v; a request body is decoded outside readJSON/readJSONLimit; use them and list the type in requestBodyTypes", got, want)
	}
}

// TestEveryBodyDecodeSiteIsListed keeps requestBodyTypes complete: the set of
// types decoded at the readJSON/readJSONLimit call sites must equal the set of
// listed types, so swapping a body type for a new one fails here too.
// TestRequestBodiesAreDecodedOnlyByTheHelpers keeps other decode paths out.
func TestEveryBodyDecodeSiteIsListed(t *testing.T) {
	got := bodyDecodeTypes(parsePackageSources(t))
	set := map[string]bool{}
	for _, typ := range requestBodyTypes {
		set[typ.Name()] = true
	}
	want := sortedKeys(set)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("types decoded from request bodies: %v\nrequestBodyTypes:             %v\n"+
			"Edit requestBodyTypes in internal/api/route_inventory_test.go to match: add reflect.TypeOf(yourBody{}) for a new body type "+
			"(and its route to routeInventory), remove a type no handler decodes; then check that the new body has no command, argv, script or environment field (TestNoRouteAcceptsACommand).",
			got, want)
	}
}

var rawMessageType = reflect.TypeOf(json.RawMessage(nil))

// isOpenType reports whether t can carry arbitrary JSON.
func isOpenType(t reflect.Type) bool {
	for t != rawMessageType && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
		t = t.Elem()
	}
	return t.Kind() == reflect.Interface || t == rawMessageType ||
		(t.Kind() == reflect.Map && t.Key().Kind() == reflect.String)
}

// jsonName returns the JSON name of a struct field, or "" if it is skipped.
func jsonName(f reflect.StructField) string {
	name := strings.Split(f.Tag.Get("json"), ",")[0]
	if name == "" {
		name = f.Name
	}
	if name == "-" {
		return ""
	}
	return name
}

// bodyFields is what a walk over a request body type found.
type bodyFields struct {
	names []string // JSON field names
	open  []string // "Type.jsonname" of fields with an open type
}

// walk collects every JSON field name reachable from t through structs,
// pointers, slices, arrays and map values, and the fields of open type.
func (b *bodyFields) walk(t reflect.Type, seen map[reflect.Type]bool) {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		b.walk(t.Elem(), seen)
	case reflect.Struct:
		if seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name := jsonName(f)
			if name == "" {
				continue
			}
			b.names = append(b.names, name)
			if isOpenType(f.Type) {
				b.open = append(b.open, t.Name()+"."+strings.ToLower(name))
			}
			b.walk(f.Type, seen)
		}
	}
}

var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// nameTokens splits a JSON field name into lowercase tokens on _, - and
// camel-case boundaries.
func nameTokens(name string) []string {
	name = camelBoundary.ReplaceAllString(name, "${1}_${2}")
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '_' || r == '-' })
}

// isForbiddenName reports whether any token of name is a forbidden field.
func isForbiddenName(name string) bool {
	for _, tok := range nameTokens(name) {
		for _, f := range forbiddenFields {
			if tok == f {
				return true
			}
		}
	}
	return false
}

func TestForbiddenNameMatchingSplitsTokens(t *testing.T) {
	for name, want := range map[string]bool{
		"shell_command": true, "cmdLine": true, "env_vars": true, "graph_path": false,
	} {
		if got := isForbiddenName(name); got != want {
			t.Errorf("isForbiddenName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestNoRouteAcceptsACommand(t *testing.T) {
	for _, typ := range requestBodyTypes {
		var b bodyFields
		b.walk(typ, map[reflect.Type]bool{})
		for _, name := range b.names {
			if isForbiddenName(name) {
				t.Errorf("request body %s has the field %q, which could carry a command; commands may only come from graph files on disk (ADR-0019, ADR-0021)", typ.Name(), name)
			}
		}
		for _, field := range b.open {
			if _, ok := openFields[field]; !ok {
				t.Errorf("request body field %s has an open type that could carry a command; add it to openFields with a reason, or give it a closed type", field)
			}
		}
	}
}

// requestValueReaders are the methods that read a named query, form, header
// or path value from a request.
var requestValueReaders = map[string]bool{
	"Get": true, "Values": true, "FormValue": true, "PostFormValue": true, "PathValue": true,
}

// requestValueKeys returns the string-literal keys passed to
// requestValueReaders in files.
func requestValueKeys(files []*ast.File) []string {
	var keys []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			lit, isLit := call.Args[0].(*ast.BasicLit)
			if ok && isLit && lit.Kind == gotoken.STRING && requestValueReaders[sel.Sel.Name] {
				key, _ := strconv.Unquote(lit.Value)
				keys = append(keys, key)
			}
			return true
		})
	}
	return keys
}

func TestNoRouteReadsACommandOutsideTheBody(t *testing.T) {
	keys := requestValueKeys(parsePackageSources(t))
	for _, pattern := range routeInventory {
		for _, placeholder := range pathPlaceholder.FindAllString(pattern, -1) {
			keys = append(keys, strings.Trim(placeholder, "{}."))
		}
	}
	for _, key := range keys {
		if isForbiddenName(key) {
			t.Errorf("a handler reads the query, form, header or path value %q, which could carry a command; commands may only come from graph files on disk (ADR-0019, ADR-0021)", key)
		}
	}
}

var pathPlaceholder = regexp.MustCompile(`\{[^}]*\}`)

// answeredByAHandler reports whether the response came from a handler rather
// than the mux: handlers answer in JSON, the mux's 404 and 405 are plain text.
func answeredByAHandler(resp *http.Response) bool {
	return strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") ||
		resp.Header.Get("Content-Type") == "text/event-stream"
}

func TestEveryInventoryRouteIsServedByAHandler(t *testing.T) {
	_, ts := newServer(t, nil)
	for _, pattern := range routeInventory {
		method, path, _ := strings.Cut(pattern, " ")
		path = pathPlaceholder.ReplaceAllString(path, runID)
		resp, _ := do(t, ts, method, path, "not json", true)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusMisdirectedRequest {
			t.Fatalf("%s: rejected by guard (%d); the test is not reaching the router", pattern, resp.StatusCode)
		}
		if !answeredByAHandler(resp) {
			t.Errorf("%s was answered by the mux (%d, %s), not a handler", pattern, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
}

func TestUnknownCommandLikeRoutesAreNotFound(t *testing.T) {
	_, ts := newServer(t, nil)
	for _, c := range [][2]string{
		{"POST", "/exec"}, {"POST", "/run"}, {"POST", "/commands"}, {"POST", "/shell"},
		{"POST", "/runs/" + runID + "/exec"},
	} {
		resp, _ := do(t, ts, c[0], c[1], `{"command":"echo"}`, true)
		notFound := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed
		if !notFound || answeredByAHandler(resp) {
			t.Errorf("%s %s answered %d (%s), want a 404 or 405 from the mux, not a handler", c[0], c[1], resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
}
