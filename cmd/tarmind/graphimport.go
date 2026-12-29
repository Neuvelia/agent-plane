package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/adapter/agentctl"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const graphImportName = "graph import"

// importRequest is the parsed command line of graph import.
type importRequest struct {
	from, source, output string
	workdir              string
	allowWeaker, json    bool
}

// importDocument is the report of graph import --json (F0.1a requirement 1).
type importDocument struct {
	GraphPath    string                 `json:"graph_path"`
	Translations []agentctl.Translation `json:"translations"`
	Warnings     []agentctl.Warning     `json:"warnings"`
	Unsupported  []agentctl.Unsupported `json:"unsupported"`
	Weakened     []agentctl.Weakened    `json:"weakened"`
}

// graphImportCommand translates an agentctl v1 file into a schema v0 graph
// (F0.1a, ADR-0069). It writes a complete graph or none.
func graphImportCommand(args []string, stdout, stderr io.Writer) int {
	req, err := parseImportArgs(args)
	if err == nil && sameFile(req.source, req.output) {
		err = errors.New("--output must not be the source file")
	}
	if err != nil {
		return importUsageError(req, err, args, stdout, stderr)
	}
	data, err := readImportSource(req.source)
	if err != nil {
		return commandError(graphImportName, "error", "input", err, nil, req.json, jsonReportWriter(req, stdout, stderr), stderr, exitGraph)
	}
	definition, report := agentctl.Import(data, agentctl.Options{Workdir: req.workdir})
	if len(report.Unsupported) > 0 || (len(report.Weakened) > 0 && !req.allowWeaker) {
		return finishImport(req, report, "", exitGraph, stdout, stderr)
	}
	out, err := renderImport(definition, &report)
	if err == nil {
		err = writeImport(req.output, out, stdout)
	}
	if err != nil {
		return commandError(graphImportName, "error", "internal", err, nil, req.json, jsonReportWriter(req, stdout, stderr), stderr, exitInternal)
	}
	return finishImport(req, report, req.output, exitOK, stdout, stderr)
}

// importUsageError reports a command line graph import cannot use. Help goes to
// stdout, although the report writer of an import may be stderr.
func importUsageError(req importRequest, err error, args []string, stdout, stderr io.Writer) int {
	var help *helpRequest
	if errors.As(err, &help) {
		return writeCommandHelp(help.flags, stdout, stderr)
	}
	return usageError(graphImportName, err, wantsJSON(args), jsonReportWriter(req, stdout, stderr), stderr)
}

// parseImportArgs accepts the flags before and after the one SOURCE argument.
func parseImportArgs(args []string) (importRequest, error) {
	var req importRequest
	fs := newFlagSet(graphImportName)
	fs.StringVar(&req.from, "from", "", "source `FORMAT`: agentctl-v1")
	fs.StringVar(&req.output, "output", "", "write the graph to `FILE` instead of stdout")
	fs.StringVar(&req.workdir, "workdir", "", "resolve a relative cwd against the absolute `DIR`")
	fs.BoolVar(&req.allowWeaker, "allow-weaker", false, "import although source restrictions are dropped")
	fs.BoolVar(&req.json, "json", false, "write the report as one JSON document")
	var sources []string
	for {
		if err := parseFlags(fs, args); err != nil {
			return req, err
		}
		if fs.NArg() == 0 {
			break
		}
		sources = append(sources, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(sources) != 1 {
		return req, errors.New("graph import requires exactly one SOURCE file")
	}
	req.source = sources[0]
	if req.from != agentctl.Format {
		return req, fmt.Errorf("--from is required and must be %s", agentctl.Format)
	}
	return req, checkWorkdirFlag(fs, req.workdir)
}

// checkWorkdirFlag judges --workdir when it was given, also with no value.
func checkWorkdirFlag(fs *flag.FlagSet, dir string) error {
	var err error
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "workdir" {
			err = agentctl.CheckWorkdir(dir)
		}
	})
	return err
}

func sameFile(source, output string) bool {
	a, errA := os.Stat(source)
	b, errB := os.Stat(output)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// readImportSource reads at most one byte more than the importer accepts, so a
// huge source is refused without being loaded.
func readImportSource(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read source %q: %w", path, err)
	}
	data, err := io.ReadAll(io.LimitReader(file, agentctl.MaxSourceBytes+1))
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, fmt.Errorf("read source %q: %w", path, err)
	}
	return data, nil
}

// renderImport serializes the graph and checks the bytes as graph validate
// would (F0.1a requirement 7). A finding here is a defect of the importer. The
// validator's warnings join the report.
func renderImport(definition *graph.Definition, report *agentctl.Report) ([]byte, error) {
	data, err := yamlgraph.Marshal(definition)
	if err != nil {
		return nil, fmt.Errorf("importer defect: %w", err)
	}
	parsed, err := yamlgraph.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("importer defect: the graph does not parse back: %w", err)
	}
	if !sameTexts(definition, parsed) {
		return nil, errors.New("importer defect: a script, path or prompt changed when the graph was serialized")
	}
	for _, d := range validateGraph(parsed).Diagnostics {
		if d.Severity == graph.SeverityError {
			return nil, fmt.Errorf("importer defect: the graph is invalid: %s: %s", d.Code, d.Message)
		}
		report.Warnings = append(report.Warnings, agentctl.Warning{
			Code: d.Code, Location: d.Location.Path, Message: d.Message, Expected: expectedWarning(d, parsed),
		})
	}
	report.Sort()
	return data, nil
}

// expectedWarning reports a warning that the mapping itself causes.
func expectedWarning(d graph.Diagnostic, definition *graph.Definition) bool {
	switch d.Code {
	case "W_EDGE_INPUT_UNUSED":
		edge := d.Location.EdgeIndex
		return edge != nil && agentctl.IsOrderingInput(definition.Edges[*edge])
	case "W_DECLARED_OUTPUT_UNUSED":
		// A human node must declare decision, also when no node waits for it.
		return definition.Nodes[d.Location.NodeID].Type == humanNodeType
	}
	return false
}

// sameTexts reports whether the source text the graph carries survived
// serialization.
func sameTexts(built, parsed *graph.Definition) bool {
	for id, node := range built.Nodes {
		want, _ := node.Config["args"].([]any)
		got, _ := parsed.Nodes[id].Config["args"].([]any)
		if !slices.Equal(want, got) {
			return false
		}
		for _, key := range []string{"cwd", "prompt"} {
			if node.Config[key] != parsed.Nodes[id].Config[key] {
				return false
			}
		}
	}
	return true
}

// writeImport follows runs export: stdout without --output, else an atomic
// replacement of the file.
func writeImport(output string, data []byte, stdout io.Writer) error {
	if output != "" {
		return writeFileAtomic(output, "graph", data)
	}
	_, err := stdout.Write(data)
	return err
}

// jsonReportWriter selects the stream of a --json report or error: stdout only
// when --output names the graph file, else stderr, because stdout is then the
// graph. A command line refused before --output is read reports on stderr too.
func jsonReportWriter(req importRequest, stdout, stderr io.Writer) io.Writer {
	if req.output != "" {
		return stdout
	}
	return stderr
}

// finishImport writes the report: text on stderr, JSON where jsonReportWriter
// says.
func finishImport(req importRequest, report agentctl.Report, path string, code int, stdout, stderr io.Writer) int {
	var err error
	if req.json {
		err = json.NewEncoder(exactBytes(jsonReportWriter(req, stdout, stderr))).Encode(importJSON(report, path))
	} else {
		_, err = io.WriteString(stderr, importText(report, code, req.allowWeaker))
	}
	if err != nil {
		return presentationError(err, stderr)
	}
	return code
}

func importJSON(report agentctl.Report, path string) importDocument {
	return importDocument{
		GraphPath:    path,
		Translations: append([]agentctl.Translation{}, report.Translations...),
		Warnings:     append([]agentctl.Warning{}, report.Warnings...),
		Unsupported:  append([]agentctl.Unsupported{}, report.Unsupported...),
		Weakened:     append([]agentctl.Weakened{}, report.Weakened...),
	}
}

func warningText(w agentctl.Warning) string {
	label := "warning: "
	if w.Expected {
		label = "warning (expected): "
	}
	where := strings.TrimSpace(w.Code + " " + w.Location)
	if where != "" {
		where += ": "
	}
	return label + where + w.Message + "\n"
}

func importText(report agentctl.Report, code int, allowWeaker bool) string {
	var b strings.Builder
	for _, t := range report.Translations {
		fmt.Fprintf(&b, "translated: %s: %s -> %s\n", t.Location, t.Source, t.Target)
	}
	for _, w := range report.Warnings {
		b.WriteString(warningText(w))
	}
	for _, u := range report.Unsupported {
		fmt.Fprintf(&b, "unsupported: %s: %s", u.Location, u.Reason)
		if u.Feature != "" {
			fmt.Fprintf(&b, " [%s]", u.Feature)
		}
		b.WriteByte('\n')
	}
	for _, w := range report.Weakened {
		fmt.Fprintf(&b, "weakened: %s: %s is not enforced\n", w.Location, w.Dropped)
	}
	if code != exitOK {
		b.WriteString("no graph written")
		if len(report.Weakened) > 0 && !allowWeaker {
			b.WriteString("; --allow-weaker accepts the weakened restrictions")
		}
		b.WriteByte('\n')
	}
	return b.String()
}
