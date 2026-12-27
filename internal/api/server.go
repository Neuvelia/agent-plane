package api

import (
	"agentplane/internal/adapter/yamlgraph"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"agentplane/internal/adapter/yamlgraph/edit"
	"agentplane/internal/capability"
	"agentplane/internal/domain/events"
	"agentplane/internal/domain/graph"
	"agentplane/internal/runtime"
	"agentplane/internal/store"
)

// StartError carries a client-facing reason for a run that could not start.
type StartError struct {
	Status  int
	Message string
	// Code replaces the generic "cannot_start" reason code when set, and Nodes
	// names the graph nodes a refusal is about. Neither may carry a path.
	Code        string
	Nodes       []string
	Diagnostics []graph.Diagnostic
}

func (e *StartError) Error() string { return e.Message }

// startGate decides once whether a start is abandoned by its client or has
// begun. Whichever comes first wins, so a run that began is never cancelled by
// the request that started it, and an abandoned start never begins.
type startGate struct {
	mu               sync.Mutex
	begun, abandoned bool
	cancel           context.CancelFunc
}

type startGateKey struct{}

func (g *startGate) abandon() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.begun {
		g.abandoned = true
		g.cancel()
	}
}

func (g *startGate) begin() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.abandoned {
		return context.Canceled
	}
	g.begun = true
	return nil
}

// BeginRun marks the start as begun: a StartFunc calls it right before it
// creates the run. It returns context.Canceled when the client already left,
// in which case the StartFunc must create nothing. A context that did not come
// from POST /runs has no gate and always begins.
func BeginRun(ctx context.Context) error {
	if g, ok := ctx.Value(startGateKey{}).(*startGate); ok {
		return g.begin()
	}
	return nil
}

// StorageError wraps a failure to persist a run's events. Only this kind of
// error marks a started run as "could not be stored"; any other failure after a
// run began is an ordinary internal error.
type StorageError struct{ Err error }

func (e *StorageError) Error() string { return e.Err.Error() }
func (e *StorageError) Unwrap() error { return e.Err }

// StartRequest is what POST /runs asks a StartFunc to run (ADR-0064 decision 2).
type StartRequest struct {
	// GraphPath is the graph file: the request's graph_path or the granted file.
	GraphPath string
	// Inputs are the request's graph input flags, unparsed.
	Inputs []string
	// MaxConcurrency is the per-run bound the request chose, already checked to
	// be between 1 and Server.MaxConcurrency. Zero means the engine default.
	MaxConcurrency int
	// Cancel is the run's cancel handle for POST /runs/{id}/cancel (ADR-0079).
	// The StartFunc passes it as runtime.Options.CancelHandle; a run started
	// without it answers that route with 409 run_not_active.
	Cancel *runtime.CancelHandle
	// GraphVersion is the semantic version of the graph the client reviewed
	// (ADR-0021). When set, a start runs only bytes of that version and refuses
	// with 409 graph_changed otherwise; empty runs the file as it is.
	GraphVersion string
}

// StartFunc runs one graph to completion, calling persist for every retained
// event and decisions for human nodes. It returns an error only if the run did
// not start (a *StartError) or failed to persist. It calls BeginRun before it
// persists its first event.
type StartFunc func(ctx context.Context, request StartRequest, persist func(events.Event) error, decisions runtime.DecisionProvider) error

// ValidateFunc validates a graph file for the preflight screen.
type ValidateFunc func(path string) (status string, diagnostics []graph.Diagnostic, err error)

// Server is the loopback API. Create with New, serve with Serve.
type Server struct {
	Token    string
	Store    store.Store
	Hub      *Hub
	Start    StartFunc
	Validate ValidateFunc
	// MaxConcurrency is the `serve --max-concurrency` value: the default and the
	// ceiling of a per-run max_concurrency on POST /runs (ADR-0064). A request
	// may only lower it; with zero every requested value is above the ceiling.
	MaxConcurrency int
	// ValidateDefinition is the full validation of a parsed graph: graph rules
	// plus each node's static configuration. Nil means graph rules only.
	ValidateDefinition func(*graph.Definition) []graph.Diagnostic
	// NodeTypes is the node-type catalogue for the inspector (F2.2), built by
	// the composition root from the validators' descriptors. Nil offers no
	// descriptors; every config key is then shown as Advanced. Read-only once
	// serving starts.
	NodeTypes []NodeType
	// Capabilities serves the read-only capability report (ADR-0025); nil
	// answers 503.
	Capabilities *capability.Service
	// ValidateRepository canonicalises and checks a Git working-tree root for
	// POST /repositories/grants (ADR-0063); nil answers 503. The composition
	// root injects gitstate.CanonicalWorkspace so delivery imports no adapter.
	ValidateRepository RepositoryValidator
	// DrainBound is how long Serve waits for cancelled runs to record their
	// terminal event once shutdown begins. Zero means defaultDrainBound.
	DrainBound time.Duration
	// WorkspaceCount counts the uncommitted files of a shared Agent workspace
	// for a granted validation (ADR-0073), built by the composition root over
	// internal/gitstate. Nil omits workspace_state.
	WorkspaceCount WorkspaceCountFunc

	// readTimeout bounds reading one request and idleTimeout an idle
	// connection (ADR-0019). Zero means the default; only tests set them.
	readTimeout, idleTimeout time.Duration

	docs     docState  // graph document grants (ADR-0021)
	repos    repoState // repository grants (ADR-0063)
	baseCtx  context.Context
	addr     string
	active   sync.WaitGroup // runs started through the API and not yet returned
	mu       sync.Mutex
	draining bool // set once shutdown begins; no new run may be admitted
}

// ExpectHost pins the Host header that guard accepts. Serve sets it from the
// listener; tests use it to exercise the check.
func (s *Server) ExpectHost(addr string) { s.addr = addr }

// NewToken returns 32 random bytes, hex encoded.
func NewToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Listen binds an ephemeral port on 127.0.0.1 only. There is deliberately no
// way to choose another address (ADR-0019).
func Listen() (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }

// defaultDrainBound is the shutdown wait for cancelled runs when DrainBound is
// unset.
const defaultDrainBound = 5 * time.Second

func (s *Server) drainBound() time.Duration {
	if s.DrainBound <= 0 {
		return defaultDrainBound
	}
	return s.DrainBound
}

// Serve blocks until ctx ends, then shuts down and returns. Runs started
// through the API are cancelled with ctx.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	s.baseCtx = ctx
	s.ExpectHost(l.Addr().String())
	srv := s.httpServer()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(l) }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		_ = srv.Close()
		s.mu.Lock()
		s.draining = true
		s.mu.Unlock()
		// Runs were cancelled with ctx; give them a bounded moment to record
		// their terminal event so a stopped server leaves no half-written run.
		drained := make(chan struct{})
		go func() { s.active.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-time.After(s.drainBound()):
		}
		return nil
	case err := <-errc:
		return err
	}
}

// Handler returns the authenticated router. Exposed for tests.
func (s *Server) Handler() http.Handler {
	if s.baseCtx == nil {
		s.baseCtx = context.Background()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /runs", s.listRuns)
	mux.HandleFunc("POST /runs", s.startRun)
	mux.HandleFunc("GET /runs/{id}", s.getRun)
	mux.HandleFunc("GET /runs/{id}/events", s.streamEvents)
	mux.HandleFunc("GET /runs/{id}/artifacts/{artifact_id}", s.getArtifact)
	mux.HandleFunc("POST /runs/{id}/decisions/{nodeRun}", s.decide)
	mux.HandleFunc("POST /runs/{id}/cancel", s.cancelRun)
	mux.HandleFunc("GET /approvals", s.approvals)
	mux.HandleFunc("POST /graphs/validate", s.validate)
	mux.HandleFunc("POST /graphs/grants", s.grants)
	mux.HandleFunc("DELETE /graphs/grants/{id}", s.revokeGrant)
	mux.HandleFunc("POST /repositories/grants", s.registerRepository)
	mux.HandleFunc("DELETE /repositories/grants/{grant}", s.revokeRepository)
	mux.HandleFunc("POST /graphs/open", s.openDoc)
	mux.HandleFunc("POST /graphs/stat", s.statDoc)
	mux.HandleFunc("POST /graphs/edit", s.editDoc)
	mux.HandleFunc("PUT /graphs/save", s.saveDoc)
	mux.HandleFunc("GET /capabilities", s.getCapabilities)
	mux.HandleFunc("POST /capabilities/check", s.checkCapabilities)
	return s.guard(mux)
}

// guard enforces the Host header (DNS-rebinding defence) and the bearer token
// (CSRF defence). No CORS headers are ever written, so browsers cannot read
// responses cross-origin.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.addr != "" && r.Host != s.addr {
			writeError(w, http.StatusMisdirectedRequest, "host_mismatch", "request host is not the loopback address")
			return
		}
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 || s.Token == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Diagnostics []graph.Diagnostic `json:"diagnostics,omitempty"`
	// Nodes lists the ids of the graph nodes a refused start is about.
	Nodes []string `json:"nodes,omitempty"`
	// Detail carries the structured editing error; CurrentHash the hash a stale
	// client should reconcile with.
	Detail      any    `json:"detail,omitempty"`
	CurrentHash string `json:"current_hash,omitempty"`
	// State is the artifact state of a refused artifact read (F3.5).
	State store.ArtifactState `json:"state,omitempty"`
	// RootLabel is the base name of the working tree's root in a
	// not_repository_root repository refusal (F2.13); never a path.
	RootLabel string `json:"root_label,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	var b errorBody
	b.Error.Code, b.Error.Message = code, message
	writeJSON(w, status, b)
}

// readJSON decodes a bounded request body, rejecting unknown fields.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return false
	}
	return true
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.Store.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store", "could not read the run store")
		return
	}
	for i := range runs {
		if live, ok := s.Hub.Live(runs[i].RunID); ok {
			if msg := live.Err(); msg != "" {
				runs[i].Error = "run stopped: could not be stored (" + msg + ")"
			} else if !live.Finished() {
				runs[i].Status = "running"
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) getRun(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := s.Store.Read(id)
	if err != nil {
		writeReadFailure(w, err)
		return
	}
	if live, ok := s.Hub.Live(id); ok {
		if msg := live.Err(); msg != "" {
			rec.Summary.Error = "run stopped: could not be stored (" + msg + ")"
		} else if !live.Finished() {
			rec.Summary.Status = "running"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": rec.Summary, "graph": string(rec.Graph), "graph_summary": summarizeGraph(rec.Graph), "artifacts": s.Store.RunArtifacts(id, rec.Events)})
}

type startBody struct {
	GraphPath      string           `json:"graph_path"`
	GraphGrant     string           `json:"graph_grant"`
	GraphVersion   string           `json:"graph_version"`
	Inputs         []string         `json:"inputs"`
	MaxConcurrency concurrencyField `json:"max_concurrency"`
}

// refusalBody is the error envelope of a refused start; Code overrides the
// generic reason and Nodes is omitted when empty.
func refusalBody(se *StartError) errorBody {
	var b errorBody
	b.Error.Code, b.Error.Message = "cannot_start", se.Message
	if se.Code != "" {
		b.Error.Code = se.Code
	}
	b.Nodes, b.Diagnostics = se.Nodes, se.Diagnostics
	return b
}

func (s *Server) startRun(w http.ResponseWriter, r *http.Request) {
	var body startBody
	if !readJSON(w, r, &body) {
		return
	}
	if problem := body.targetProblem(); problem != "" {
		writeError(w, http.StatusBadRequest, "bad_request", problem)
		return
	}
	// ADR-0064 decision 2: the value is checked before any grant is resolved
	// or a run exists.
	concurrency, refusal := body.MaxConcurrency.check(s.MaxConcurrency)
	if refusal != nil {
		writeError(w, refusal.status, refusal.code, refusal.message)
		return
	}
	graphPath := body.GraphPath
	if body.GraphGrant != "" {
		// A granted graph runs from its saved bytes, never from unsaved editor text.
		g := s.lookup(w, body.GraphGrant)
		if g == nil {
			return
		}
		if info, err := os.Lstat(g.path); err != nil || !info.Mode().IsRegular() {
			writeError(w, http.StatusConflict, "not_regular", "the graph file is missing or no longer a regular file")
			return
		}
		graphPath = g.path
	}
	// The hub sink runs after StartFunc's own store write, so anything a client
	// can see is already durable.
	slot := s.Hub.NewSlot(nil)
	slot.cancel = runtime.NewCancelHandle()
	failed := make(chan error, 1)
	s.mu.Lock()
	if s.draining {
		s.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "shutting_down", "the server is shutting down")
		return
	}
	s.active.Add(1)
	s.mu.Unlock()
	// A client that leaves before the run began abandons the start: the checks
	// the StartFunc still runs see a cancelled context and no run is created.
	// The StartFunc calls BeginRun right before it creates the run; from then
	// on the run outlives the request, and the latch decides that exactly once.
	baseCtx, release := context.WithCancel(s.baseCtx)
	gate := &startGate{cancel: release}
	startCtx := context.WithValue(baseCtx, startGateKey{}, gate)
	go func() {
		defer s.active.Done()
		defer release()
		err := s.Start(startCtx, StartRequest{GraphPath: graphPath, Inputs: body.Inputs, MaxConcurrency: concurrency, Cancel: slot.cancel, GraphVersion: body.GraphVersion}, slot.Sink, s.Hub)
		var storage *StorageError
		if errors.As(err, &storage) {
			slot.Fail(err) // a started run that could not be stored is stopped and flagged
		}
		failed <- err
	}()
	select {
	case <-slot.Started:
		writeJSON(w, http.StatusAccepted, map[string]string{"run_id": slot.RunID()})
	case err := <-failed:
		select {
		case <-slot.Started: // the run began and already finished; it is listed normally
			writeJSON(w, http.StatusAccepted, map[string]string{"run_id": slot.RunID()})
			return
		default:
		}
		var se *StartError
		if errors.As(err, &se) {
			writeJSON(w, se.Status, refusalBody(se))
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "run failed to start")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "run ended without events")
	case <-r.Context().Done():
		gate.abandon()
	}
}

type decisionBody struct {
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	var body decisionBody
	if !readJSON(w, r, &body) {
		return
	}
	if body.Decision != events.ApprovalApproved && body.Decision != events.ApprovalRejected {
		writeError(w, http.StatusBadRequest, "bad_request", `decision must be "approved" or "rejected"`)
		return
	}
	rec, already, err := s.Hub.Submit(r.PathValue("id"), events.NodeRunID(r.PathValue("nodeRun")), body.Decision == events.ApprovalApproved, body.Comment)
	switch {
	case errors.Is(err, ErrInvalidComment):
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, ErrNotPending):
		writeError(w, http.StatusNotFound, "not_pending", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "could not record decision")
	case already:
		writeJSON(w, http.StatusConflict, map[string]any{"error": map[string]string{"code": "already_decided", "message": "this node run was already decided"}, "decision": rec})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"decision": rec})
	}
}

func (s *Server) approvals(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"approvals": s.Hub.Pending()})
}

// validateBody names exactly one graph to validate: a file path (the original
// contract), unsaved text, or a grant (the granted file as it is on disk).
type validateBody struct {
	Path  string  `json:"path"`
	Text  *string `json:"text"`
	Grant string  `json:"grant"`
}

func (s *Server) validate(w http.ResponseWriter, r *http.Request) {
	var body validateBody
	if !readJSONLimit(w, r, &body, docBodyLimit) {
		return
	}
	given := 0
	for _, set := range []bool{body.Path != "", body.Text != nil, body.Grant != ""} {
		if set {
			given++
		}
	}
	if given != 1 {
		writeError(w, http.StatusBadRequest, "bad_request", "exactly one of path, text and grant is required")
		return
	}
	if body.Path != "" {
		if s.Validate == nil {
			writeError(w, http.StatusBadRequest, "bad_request", "path is required")
			return
		}
		status, diagnostics, err := s.Validate(body.Path)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "unreadable", err.Error())
			return
		}
		if diagnostics == nil {
			diagnostics = []graph.Diagnostic{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": status, "diagnostics": diagnostics})
		return
	}
	var text []byte
	if body.Text != nil {
		text = []byte(*body.Text)
	} else {
		g := s.lookup(w, body.Grant)
		if g == nil {
			return
		}
		data, _, err := readGranted(g)
		if err != nil {
			readError(w, err)
			return
		}
		text = data
	}
	if !checkText(w, text) {
		return
	}
	// The editor validates typed text through this route, so it carries the same
	// inspector data as open and edit (F2.2): descriptors of the types in use.
	out := map[string]any{"diagnostics": []graph.Diagnostic{}, "node_types": s.nodeTypesFor(nil, false)}
	if reasons := edit.Inspect(text); len(reasons) > 0 {
		out["readonly_canvas"], out["readonly_reasons"] = true, reasons
	}
	def, err := yamlgraph.Parse(text)
	if err != nil {
		out["status"], out["parse_error"] = "invalid", parseErrorMessage(err)
		if line := edit.ParseErrorLine(err.Error()); line > 0 {
			out["parse_line"] = line
		}
		if column := edit.ParseErrorColumn(text, err.Error()); column > 0 {
			out["parse_column"] = column
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	diags := s.diagnostics(def)
	out["diagnostics"] = withLines(text, diags)
	out["definition"] = toDefinitionDTO(def)
	out["node_types"] = s.nodeTypesFor(def, false)
	info := s.nodeInfo(text, def)
	s.addWorkspaceStates(r.Context(), info, def, body.Grant)
	out["node_info"] = info
	out["status"] = "valid"
	for _, d := range diags {
		if d.Severity == graph.SeverityError {
			out["status"] = "invalid"
			break
		}
	}
	if v, err := yamlgraph.SemanticVersion(def); err == nil {
		out["version"] = v
	}
	writeJSON(w, http.StatusOK, out)
}

// streamEvents replays a run from sequence zero and follows it to completion.
// Live runs are served from memory (no gaps, no duplicates: one index walks
// one slice); finished or foreign runs come from the store. Each SSE message
// carries one event as JSON with id = its sequence number.
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	send := func(e events.Event) bool {
		data, err := json.Marshal(e)
		if err != nil {
			return false
		}
		_, err = fmt.Fprintf(w, "id: %d\nevent: event\ndata: %s\n\n", e.Sequence, data)
		flusher.Flush()
		return err == nil
	}
	header := func() {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
	}
	if live, ok := s.Hub.Live(id); ok {
		header()
		next := 0
		for {
			batch, done, changed := live.From(next)
			for _, e := range batch {
				if !send(e) {
					return
				}
			}
			next += len(batch)
			if done && live.Err() != "" {
				body, _ := json.Marshal(map[string]string{"message": "the run was stopped because it could not be stored"})
				_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", body)
				flusher.Flush()
				return
			}
			if done {
				_, _ = fmt.Fprint(w, "event: end\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			select {
			case <-changed:
			case <-r.Context().Done():
				return
			}
		}
	}
	rec, err := s.Store.Read(id)
	if err != nil {
		writeReadFailure(w, err)
		return
	}
	header()
	for _, e := range rec.Events {
		if !send(e) {
			return
		}
	}
	_, _ = fmt.Fprint(w, "event: end\ndata: {}\n\n")
	flusher.Flush()
}
