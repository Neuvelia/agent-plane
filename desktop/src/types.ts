// Wire shapes of the Tarmind event stream (event schema 29; older schemas are
// still delivered for older stored runs). Payloads are kept loose on purpose:
// the reducer reads only the fields it needs and ignores the rest, so additive
// schema changes never break the renderer. Schema 10 adds opt-in
// value_recorded events (ADR-0023), schema 11 workspace isolation facts
// (ADR-0024) and schema 12 opt-in attempt_diff events (ADR-0026), which the
// human gate panel shows for the attempt being approved (F2.10). Schema 23 adds
// baseline_check (ADR-0067), which the event log lists with its classification.
// Schema 24 widens policy_violation (ADR-0086), which the renderer does not read.
// Schema 25 adds run_interrupted (ADR-0091), which the event log lists; the run
// status stays derived.
// Schema 26 adds attempt_finished.duration_ms (ADR-0093), the time of an attempt
// without the wait for its batch; the timeline draws that wait separately.
// Schema 29 adds usage_recorded (ADR-0107), which the event log lists by type;
// usage.ts reads its numbers for the run summary and the inspector (F3.10a).
export interface ApEvent {
  event_schema_version: number
  type: string
  timestamp: string
  sequence: number
  run_id: string
  graph_id: string
  graph_version: string
  node_id?: string
  node_run_id?: string
  attempt_id?: string
  payload: Record<string, unknown>
}

/** A declared node input or output (F2.7, ADR-0019 amendment). */
export interface GraphPortSummary {
  name: string
  type: string
  required: boolean
}

/** Which source feeds a node input: a node output (`node`, `port`) or a graph input (`input`). */
export interface GraphBindingSummary {
  source: { node?: string; port?: string; input?: string }
  target: { node: string; input: string }
}

export interface GraphSummary {
  /** `inputs` and `outputs` are absent from an older engine. */
  nodes: { id: string; type: string; max_attempts?: number; inputs?: GraphPortSummary[]; outputs?: GraphPortSummary[] }[]
  edges: { from: string; to: string }[]
  /** Absent from an older engine: bindings are then unavailable, never "none". */
  bindings?: GraphBindingSummary[]
}

export interface RunSummary {
  run_id: string
  graph_id: string
  started_at: string
  status: string
  event_count: number
  /** Semantic version of the executed graph; equals the document API's `version` for the same bytes. Absent in older stores. */
  graph_version?: string
  /** Timestamp of run_finished; absent while the run has none. */
  finished_at?: string
  /** Repository identity recorded in run_started (F2.9); absent for older runs or outside a Git work tree. Branch is absent on a detached HEAD. */
  repo_name?: string
  /** Hash of the work tree path that tells apart repositories with the same name; absent for older runs. */
  repo_id?: string
  repo_branch?: string
  repo_commit?: string
  /** Engine version that produced the run. */
  runtime_version?: string
  truncated?: boolean
  /** Last durable sequence of a run that has no terminal event and no live writer. */
  interrupted_at_sequence?: number
  /** Reason a run is listed as corrupt or unsupported. */
  error?: string
}

export interface PendingApproval {
  run_id: string
  node_id: string
  node_run_id: string
  prompt: string
  context: { name: string; value: string; truncated?: boolean }[]
  /** The engine's recorded level and reasons (F3.9d, ADR-0078); absent when not computed. Read with readBlastRadius, never trusted as typed. */
  blast_radius?: unknown
}

/** `node_info[id].workspace_state` of a granted validate (ADR-0073): counted, or unknown (never 0). No path or Git text. */
export type WorkspaceState = { status: 'counted'; modified: number; untracked: number } | { status: 'unknown'; reason: string }

/** The engine's answer to validating a granted graph; `node_info` is present only for Agent nodes sharing a working tree. */
export interface ValidationResult {
  status: string
  diagnostics: Diagnostic[]
  /** Semantic version of the validated bytes; absent when they do not parse. */
  version?: string
  node_info?: Record<string, { workspace_state?: WorkspaceState; [other: string]: unknown }>
}

export interface Diagnostic {
  severity: string
  code: string
  message: string
  suggestion?: string
  location?: { node_id?: string; edge_index?: number; graph_input_binding_index?: number; path?: string }
  /** 1-based source line, when the engine could resolve it (document API only). */
  line?: number
}

export interface ApiResponse<T = unknown> {
  status: number
  body: T | null
}

/** What the main process returns for a graph the person chose (ADR-0021). */
export type GraphGrantResult =
  | { ok: true; grant: string; label: string; exists: boolean }
  | { ok: false; code: string; message: string }
  | { canceled: true }

/** A graph file the person chose: the grant addresses it, the label is its file name. */
export interface ChosenGraph {
  grant: string
  label: string
}

export interface RecentGraph {
  id: string
  label: string
}

/**
 * "Record run values" (ADR-0023), "Record file diffs" (ADR-0026) and "Keep full
 * Shell logs" (ADR-0074). `enabled`, `diffs`, `shellLogs` and `redactEnv` are the
 * saved preference; `active`, `diffsActive`, `shellLogsActive` and `missing`
 * describe the running engine, which keeps its flags until the app restarts.
 * Environment values are never exposed.
 */
export interface RecordingSettings {
  enabled: boolean
  redactEnv: string[]
  diffs: boolean
  shellLogs: boolean
  /** "Make runs resumable" (F3.3a): saved preference, what this session does, and whether the platform can resume. */
  resumable: boolean
  resumableActive: boolean
  resumableSupported: boolean
  active: boolean
  diffsActive: boolean
  shellLogsActive: boolean
  missing: string[]
}

/** What the renderer saves; the main process validates it. */
export interface RecordingPreference {
  enabled: boolean
  redactEnv: string[]
  diffs: boolean
  shellLogs: boolean
  resumable: boolean
}

/** The state of a stored artifact's file (F3.5 requirement 9). `expired` is reserved and never sent in v1. */
export type ArtifactState = 'available' | 'missing' | 'corrupt'

/**
 * One `artifacts[]` entry of `GET /runs/{id}` (F3.5, ADR-0074): metadata of an
 * `artifact_recorded` fact and the state of its file, never content or a path.
 * `artifact_id` and `sha256` are absent for a record with no file.
 */
export interface RunArtifact {
  artifact_id?: string
  type: string
  media_type: string
  size_bytes: number
  sha256?: string
  stream?: string
  truncated: boolean
  omitted_bytes: number
  redactions_applied: boolean
  failure?: string
  node_id: string
  node_run_id: string
  /** Empty for a plain Shell node run (ADR-0074 amendment of 2026-12-20). */
  attempt_id: string
  sequence: number
  state: ArtifactState
}

/**
 * What `readArtifact` returns (main, `electron/artifacts.cjs`): at most the first
 * MiB as text, or why there is none. `unknown`: no event of the run names the id;
 * `invalid`: main refused the ids before any request; `unavailable`: the engine
 * did not answer or failed.
 */
export type ArtifactRead =
  | { state: 'available'; status: number; text: string; shownBytes: number; sizeBytes: number; truncated: boolean }
  | { state: 'missing' | 'corrupt' | 'unknown' | 'invalid' | 'unavailable'; status: number }

/** A format of the run export (F3.7, export format v1). */
export type ExportFormat = 'json' | 'csv'

/**
 * What `exportRun` returns (main, `electron/runExport.cjs`): the saved file's base
 * name, a cancelled save dialog, or why nothing was saved. No message holds a path.
 */
export type RunExportResult =
  | { ok: true; name: string }
  | { ok: false; canceled: true }
  | { ok: false; canceled?: false; code: string; message: string }

export type RecordingSaveResult = { ok: true; settings: RecordingSettings } | { ok: false; code: 'invalid' | 'save_failed'; name?: string }

/** Repository list (F2.13, ADR-0063). `unknown`: the engine has not answered; never shown as ready. */
export type RepositoryStatus = 'ready' | 'missing' | 'not_accessible' | 'not_git_repository' | 'not_repository_root' | 'no_commit' | 'git_unavailable' | 'unknown'

/** What a typed refusal adds (F2.13 requirement 3). Main drops either part when it could name a path. */
export interface RepositoryRefusalDetail {
  /** not_repository_root only: the base name of the working tree's root, one path element, never a path. */
  rootLabel?: string
  /** The engine's refusal message, shown as received, as text. */
  message?: string
}

export interface RepositoryEntry extends RepositoryRefusalDetail {
  id: string
  label: string
  status: RepositoryStatus
  /** The canonical root, display text only: no bridge method takes a path. */
  path: string
}

export interface RepositoryList {
  items: RepositoryEntry[]
  /** `reset`: the stored file was unreadable or corrupt and loaded as empty; cleared by the next successful write. */
  notice: 'reset' | null
}

export type RepositoryAddResult =
  | { ok: true; entry: RepositoryEntry }
  | ({ ok: false; reason: 'cancelled' | 'unknown' | 'too_many' | 'not_saved' | Exclude<RepositoryStatus, 'ready' | 'unknown'> } & RepositoryRefusalDetail)

export type RepositoryRemoveResult = { ok: true } | { ok: false; reason: 'not_found' | 'not_saved' }

/** Why main could not read the login shell (F2.14a, ADR-0080 decision 3). */
export type LoginShellReason = 'no_shell' | 'unsupported_shell' | 'timed_out' | 'exit_failed' | 'unreadable'

/** One agent environment name: set or not, never a value. */
export interface AgentEnvName {
  name: string
  set: boolean
  reason?: LoginShellReason
}

/**
 * Settings, Agents (F2.14, ADR-0060, ADR-0062). Rows are addressed by adapter id.
 * `file` is the binary's base name; no path and no environment value reaches the renderer.
 */
export interface AgentRow {
  id: string
  display: string
  file: string | null
  source: 'chosen' | 'none'
  option: { placeholder: string } | null
  model: string | null
  extraNames: string[]
  /** The provider's key names; any one of them signs the agent in. */
  providerNames?: string[]
  /** `reason`: why the login shell gave nothing for a name that is not set (ADR-0080 decision 3). */
  env: AgentEnvName[]
  /** The engine refused this row's configuration at the last start; it runs without it. */
  invalid: boolean
}

export interface AgentSettings {
  catalogue: 'unread' | 'ok' | 'failed'
  ignored: boolean
  pending: boolean
  adapters: AgentRow[]
}

export type AgentChangeResult =
  | { ok: true; applied: 'restarted' | 'pending' | 'failed'; settings: AgentSettings }
  | { ok: false; reason: 'unknown_adapter' | 'cancelled' | 'not_found' | 'invalid' | 'no_option' | 'not_saved' }

export type EngineRestartResult = ({ ok: true } | { ok: false; reason: 'busy' | 'runs_active' | 'unknown' | 'failed' }) & { settings: AgentSettings }

/**
 * Settings, Execution (F2.5i, ADR-0064 amendment of 2026-12-20): main's view of
 * the default max concurrency. `saved` is execution.json's value; `cores` the
 * logical-core bound (null: unknown); `used` what the running engine was started
 * with (null: no flag, the serve default 2); `clamped` the saved value is above
 * the bound and the engine uses the bound; `pending` a saved change waits for a restart.
 */
export interface ExecutionSettings {
  saved: number | null
  file: 'none' | 'ok' | 'invalid'
  cores: number | null
  used: number | null
  clamped: boolean
  pending: boolean
}

export type ExecutionSaveRefusal = 'invalid' | 'save_failed' | 'bound_unknown'

/** What `setMaxConcurrency` answers. `reason` says why a saved change is pending. */
export type ExecutionSaveResult =
  | { ok: true; applied: 'restarted' | 'failed'; settings: ExecutionSettings }
  | { ok: true; applied: 'pending'; reason: 'busy' | 'runs_active' | 'unknown' | 'stopped'; settings: ExecutionSettings }
  | { ok: false; code: ExecutionSaveRefusal }

/** The providers of main's billing table (`electron/billing.cjs`, ADR-0108). */
export type BillingProvider = 'openrouter' | 'deepseek' | 'xai' | 'anthropic' | 'openai' | 'gemini'

export type EngineStateName = 'running' | 'starting' | 'stopped'

declare global {
  interface Window {
    tarmind: {
      /** Desktop app version (Electron app.getVersion()); read-only, display only (F2.11). */
      readonly appVersion: string
      request: <T = unknown>(method: 'GET' | 'POST' | 'PUT', path: string, body?: unknown) => Promise<ApiResponse<T>>
      subscribe: (runId: string, onEvent: (e: ApEvent) => void, onEnd: (reason: string) => void) => () => void
      openGraph: () => Promise<GraphGrantResult>
      newGraph: () => Promise<GraphGrantResult>
      recentGraphs: () => Promise<RecentGraph[]>
      openRecentGraph: (id: string) => Promise<GraphGrantResult>
      touchRecent: (grant: string) => Promise<boolean>
      closeGraph: (grant: string) => Promise<boolean>
      /** Graph handles the restarted engine did not take back (#505); told before "running". */
      onGraphsLost: (listener: (grants: string[]) => void) => () => void
      /** Tells main whether something typed or edited is not in the file, so it can ask before leaving. */
      setUnsaved: (value: boolean) => void
      /** Registers the save main asks for, and the notice that it is asking the person; returns unregister. */
      onSaveBeforeLeave: (save: () => Promise<boolean>, asked: () => void) => () => void
      repositories: () => Promise<RepositoryList>
      addRepository: () => Promise<RepositoryAddResult>
      removeRepository: (id: string) => Promise<RepositoryRemoveResult>
      recheckRepositories: () => Promise<RepositoryList>
      recordingSettings: () => Promise<RecordingSettings>
      setRecordingSettings: (settings: RecordingPreference) => Promise<RecordingSaveResult>
      readArtifact: (runId: string, artifactId: string) => Promise<ArtifactRead>
      /** Saves one run as export format v1 (F3.7c): main asks for the file and writes it. */
      exportRun: (runId: string, format: ExportFormat) => Promise<RunExportResult>
      /** Opens the provider's billing page in the system browser (F3.10b); false when nothing was opened. */
      openBillingPage: (provider: BillingProvider) => Promise<boolean>
      agentSettings: () => Promise<AgentSettings>
      chooseAgentBinary: (id: string) => Promise<AgentChangeResult>
      /** Main finds the agent on PATH, the person confirms it in a native dialog (ADR-0088). */
      connectFoundAgent: (id: string) => Promise<AgentChangeResult>
      clearAgentBinary: (id: string) => Promise<AgentChangeResult>
      setAgentModel: (id: string, model: string | null) => Promise<AgentChangeResult>
      setAgentExtraNames: (id: string, names: string[]) => Promise<AgentChangeResult>
      restartEngine: () => Promise<EngineRestartResult>
      /** Whether the engine process is there (F2.5 requirement 11). Main knows; nothing else about it crosses. */
      engineState: () => Promise<EngineStateName | 'recovering'>
      /** Every change of that state, including planned restarts; returns unsubscribe. */
      onEngineState: (listener: (state: EngineStateName) => void) => () => void
      /** macOS only: called after a load and on every change of the window's full screen state. */
      onFullScreen: (listener: (full: boolean) => void) => () => void
      executionSettings: () => Promise<ExecutionSettings>
      setMaxConcurrency: (value: number) => Promise<ExecutionSaveResult>
    }
  }
}
