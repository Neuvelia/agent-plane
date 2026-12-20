import { agentRefusal } from './agentRefusal'
import type { ApiFailure } from './api'
import type { CapabilityResult } from './capabilities'
import { CONCURRENCY_ABOVE_LIMIT, concurrencyBounds, keptConcurrency, requestedConcurrency, steppedConcurrency } from './concurrency'
import type { EditOutcome } from './editor/api'
import type { Definition, Op, SaveOutcome } from './editor/types'
import { agentRepoRows, agentWorkspace, hasPending, inputFields, inputLines, pendingChanges, pendingOps, prunePending } from './newRunModel'
import type { AgentSettings, ChosenGraph, GraphGrantResult, RecentGraph, RepositoryEntry, ValidationResult } from './types'

// F2.5e: the state behind New run, without React so its ordering rules are
// testable. The graph is addressed by grant only; its path stays in the main
// process (ADR-0021). Rules:
// - only the newest pick counts; a grant from an older pick, or one that arrives
//   after the screen was left, is released at once;
// - answers for a graph that is no longer chosen are dropped;
// - the previous graph's grant is released when another is adopted, and the
//   chosen one when the screen is left;
// - the graph cannot change while a run is being started;
// - a repository picked for an Agent node is only pending: the file is written by
//   savePending alone, with the hash last seen, and Run waits while any is pending;
// - the chosen max concurrency stays within the bounds of the newest capability read
//   (ADR-0064); a start the engine refuses as above its limit reads the report again;
// - a graph with an Agent node starts only from the confirmation summary (F2.14
//   requirement 11): `review` opens it and reads the report and main's agent settings
//   again, `back` closes it, and `run` sends POST /runs only while it is open. A refused
//   Agent start reads the report, the agent settings and the repository list again.

/** What the session needs from the engine and the main process. */
export interface NewRunPorts {
  openGraph(): Promise<GraphGrantResult>
  openRecentGraph(id: string): Promise<GraphGrantResult>
  recentGraphs(): Promise<RecentGraph[]>
  closeGraph(grant: string): Promise<unknown>
  validate(grant: string): Promise<ValidationResult | ApiFailure>
  /** The granted file as the engine reads it (text, hash, definition), or null when it cannot be read. */
  document(grant: string): Promise<GraphDocument | null>
  /** The listed repositories (F2.13); null when the list cannot be read. */
  repositories(): Promise<RepositoryEntry[] | null>
  /** Applies operations to text; never writes the file. */
  edit(grant: string, text: string, ops: Op[]): Promise<EditOutcome>
  /** Writes the file if it still has `baseHash`. */
  save(grant: string, baseHash: string, text: string): Promise<SaveOutcome>
  /** `maxConcurrency` is absent for the engine default (ADR-0064). */
  start(grant: string, inputs: string[], maxConcurrency?: number): Promise<{ runId: string } | ApiFailure>
  capabilities(): Promise<CapabilityResult>
  /** Main's agent settings: adapter rows with `{name, set}` pairs, never a path or value (ADR-0062). */
  agentSettings(): Promise<AgentSettings>
}

/** The text and hash of the granted file when it was last read, and its parsed definition. */
export interface GraphDocument {
  text: string
  hash: string
  definition: Definition | null
}

/** Why a save of the pending changes did not happen. Nothing was written in any of these cases. */
export type SaveProblem = { kind: 'conflict' } | { kind: 'gone' } | { kind: 'failed'; message: string }

/** Which option of the graph list is chosen: a recent graph by id, or a file chosen with the dialog. */
export type GraphSource = { kind: 'recent'; id: string } | { kind: 'file' }

export interface NewRunState {
  graph: ChosenGraph | null
  source: GraphSource | null
  recent: RecentGraph[]
  def: Definition | null
  values: Readonly<Record<string, string>>
  validation: ValidationResult | null
  validationError: string | null
  validating: boolean
  /** Choosing a graph failed (dialog or recent entry); not a refused start. */
  pickError: string | null
  startError: ApiFailure | null
  busy: boolean
  capabilities: CapabilityResult | 'loading' | null
  /** The max concurrency chosen for this run; null means the engine default. Never outside the report's bounds. */
  concurrency: number | null
  /** The listed repositories; null until one read has succeeded (never shown as a match). */
  repositories: RepositoryEntry[] | null
  /** Repository roots picked per Agent node, not yet saved. The file and `def` are unchanged. */
  pending: Readonly<Record<string, string>>
  saving: boolean
  saveProblem: SaveProblem | null
  /** Main's agent settings as last read; null until one read has succeeded. */
  agents: AgentSettings | null
  /** The confirmation summary of an Agent graph is open (F2.14 requirement 11). */
  reviewing: boolean
}

const message = (e: unknown, fallback: string) => (e instanceof Error ? e.message : fallback)
const unreachable = (e: unknown): ApiFailure => ({ message: message(e, 'the engine could not be reached'), diagnostics: [] })

export class NewRunSession {
  private state: NewRunState
  private readonly listeners = new Set<() => void>()
  private pick = 0
  private inspection = 0
  private disposed = false
  private started = false
  private document: { text: string; hash: string } | null = null
  private repositoryRead = 0
  private capabilityRead = 0
  private agentRead = 0

  constructor(
    private readonly ports: NewRunPorts,
    private readonly initial?: ChosenGraph,
  ) {
    // A graph passed in is checked as soon as the screen starts: its first frame already says so.
    this.state = { graph: initial ?? null, source: initial ? { kind: 'file' } : null, recent: [], def: null, values: {}, validation: null, validationError: null, validating: initial !== undefined, pickError: null, startError: null, busy: false, capabilities: null, concurrency: null, repositories: null, pending: {}, saving: false, saveProblem: null, agents: null, reviewing: false }
  }

  readonly snapshot = (): NewRunState => this.state

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  /** Reads the recent list and the capability report, and checks a graph passed in (Inbox "Open graph"). Runs once. */
  start(): void {
    if (this.started) return
    this.started = true
    void this.refreshRecent()
    // The report carries the engine's max concurrency (ADR-0064) shown with or without a graph.
    void this.readCapabilities()
    void this.refreshRepositories()
    if (this.initial) void this.inspect(this.initial, false)
  }

  /** Leaving the screen: late answers are dropped and the chosen grant is released. */
  dispose(): void {
    if (this.disposed) return
    this.disposed = true
    if (this.state.graph) this.release(this.state.graph.grant)
  }

  setValue(name: string, value: string): void {
    this.set({ values: { ...this.state.values, [name]: value } })
  }

  /** One step down (-1) or up (+1), from 1 to the engine's limit. Nothing happens while the bounds are unknown or a run is starting. */
  stepConcurrency(delta: 1 | -1): void {
    if (this.state.busy || this.disposed) return
    const next = steppedConcurrency(this.state.concurrency, concurrencyBounds(this.state.capabilities), delta)
    if (next !== null) this.set({ concurrency: next })
  }

  /** Picks a listed root for an Agent node. Changes nothing on disk and nothing in the open document. */
  pickRepository(node: string, root: string): void {
    if (this.state.saving || this.state.busy || this.state.reviewing || this.disposed) return
    this.set({ pending: { ...this.state.pending, [node]: root }, saveProblem: null })
  }

  /** Discards every pending change. */
  cancelPending(): void {
    if (!this.state.saving) this.set({ pending: {}, saveProblem: null })
  }

  /** The one place a pending change is applied: one edit batch, then one save with the last-seen hash. */
  async savePending(): Promise<void> {
    const g = this.state.graph
    const doc = this.document
    const rows = agentRepoRows(this.state.def, this.state.repositories ?? [])
    const changes = pendingChanges(rows, this.state.pending)
    if (!g || !doc || changes.length === 0 || this.state.saving || this.state.busy || this.disposed) return
    this.set({ saving: true, saveProblem: null })
    const problem = await this.writePending(g, doc, pendingOps(changes))
    if (!this.isCurrent(g)) return
    if (problem?.kind === 'conflict') return this.afterConflict(g)
    this.set(problem ? { saving: false, saveProblem: problem } : { saving: false, pending: {} })
    if (!problem) void this.inspect(g, false)
  }

  chooseFile(): Promise<void> {
    return this.choose(() => this.ports.openGraph(), () => ({ kind: 'file' }))
  }

  chooseRecent(r: RecentGraph): Promise<void> {
    return this.choose(() => this.ports.openRecentGraph(r.id), () => ({ kind: 'recent', id: r.id }))
  }

  /** Checks the chosen graph again (the file may have been saved meanwhile), keeping what is on screen until the answer arrives. */
  recheck(): void {
    void this.refreshRepositories()
    if (this.hasAgents()) void this.refreshAgentSettings()
    const g = this.state.graph
    if (g && !this.state.validating && !this.state.busy && !this.disposed) void this.inspect(g, true)
  }

  /** Opens the confirmation summary of an Agent graph and reads what it shows again. Nothing starts. */
  review(): void {
    if (!this.mayStart() || !this.hasAgents() || this.state.reviewing) return
    this.set({ reviewing: true, startError: null })
    void this.rereadCapabilities()
    void this.refreshAgentSettings()
  }

  /** Back to New run from the summary, without starting. */
  back(): void {
    if (!this.state.busy) this.set({ reviewing: false })
  }

  /** Sends POST /runs. A graph with an Agent node starts only while its summary is open. */
  async run(onStarted: (runId: string) => void): Promise<void> {
    const g = this.state.graph
    if (!g || !this.mayStart() || (this.hasAgents() && !this.state.reviewing)) return
    this.set({ busy: true, startError: null })
    const maxConcurrency = requestedConcurrency(this.state.concurrency, concurrencyBounds(this.state.capabilities))
    const r = await this.ports.start(g.grant, inputLines(inputFields(this.state.def), this.state.values), maxConcurrency).catch(unreachable)
    if (this.disposed) return
    this.set({ busy: false, reviewing: false })
    if (!('message' in r)) return onStarted(r.runId)
    this.set({ startError: r })
    // The engine's limit is lower than the report this screen read (the engine restarted): read it again.
    if (r.code === CONCURRENCY_ABOVE_LIMIT) void this.rereadCapabilities()
    // What the engine refused on may have changed since the screen read it: read it all again.
    if (agentRefusal(r)) this.afterAgentRefusal()
  }

  private mayStart(): boolean {
    return !this.state.busy && !this.state.saving && !this.disposed && !hasPending(this.state.def, this.state.pending)
  }

  private hasAgents(): boolean {
    return agentWorkspace(this.state.def).agents > 0
  }

  private afterAgentRefusal(): void {
    void this.rereadCapabilities()
    void this.refreshAgentSettings()
    void this.refreshRepositories()
  }

  // As the repository list: only the newest answer counts, and a failed read keeps the last view.
  private async refreshAgentSettings(): Promise<void> {
    const read = ++this.agentRead
    const agents = await this.ports.agentSettings().catch(() => null)
    if (this.disposed || read !== this.agentRead || agents === null) return
    this.set({ agents })
  }

  private set(patch: Partial<NewRunState>): void {
    this.state = { ...this.state, ...patch }
    for (const l of this.listeners) l()
  }

  private release(grant: string): void {
    void this.ports.closeGraph(grant).catch(() => undefined)
  }

  private isCurrent(g: ChosenGraph): boolean {
    return !this.disposed && this.state.graph?.grant === g.grant
  }

  // Nothing was written. The hash that just conflicted is forgotten at once, so a Save clicked
  // before the file has been read again sends nothing rather than a second stale write; the
  // quiet re-read restores the fresh hash and the pick stays. The conflict is shown and the
  // save ends now, whether that read answers, fails or never answers.
  private afterConflict(g: ChosenGraph): void {
    this.document = null
    this.set({ saving: false, saveProblem: { kind: 'conflict' } })
    void this.inspect(g, true)
  }

  private async writePending(g: ChosenGraph, doc: { text: string; hash: string }, ops: Op[]): Promise<SaveProblem | null> {
    const edited = await this.ports.edit(g.grant, doc.text, ops).catch((e): EditOutcome => ({ ok: false, code: 'unavailable', message: message(e, 'the engine could not be reached') }))
    if (!edited.ok) return { kind: 'failed', message: edited.message }
    const saved = await this.ports.save(g.grant, doc.hash, edited.doc.text).catch((e): SaveOutcome => ({ kind: 'failed', code: 'unavailable', message: message(e, 'the engine could not be reached') }))
    switch (saved.kind) {
      case 'saved':
        return null
      case 'conflict':
        return { kind: 'conflict' }
      case 'gone':
        return { kind: 'gone' }
      case 'exists':
        return { kind: 'failed', message: '' }
      default:
        return { kind: 'failed', message: saved.message }
    }
  }

  // As the inspector's picker: an answer overtaken by a later read is dropped, and a failed
  // read keeps the last list that was read (null only until one has been read).
  private async refreshRepositories(): Promise<void> {
    const read = ++this.repositoryRead
    const repositories = await this.ports.repositories().catch(() => null)
    if (this.disposed || read !== this.repositoryRead || repositories === null) return
    this.set({ repositories })
  }

  private async refreshRecent(): Promise<void> {
    const recent = await this.ports.recentGraphs().catch(() => [])
    if (!this.disposed) this.set({ recent })
  }

  private async choose(ask: () => Promise<GraphGrantResult>, source: () => GraphSource): Promise<void> {
    if (this.state.busy || this.state.reviewing || this.disposed) return
    const pick = ++this.pick
    let picked: GraphGrantResult
    try {
      picked = await ask()
    } catch (e) {
      if (pick === this.pick && !this.disposed) this.set({ pickError: message(e, 'the graph could not be opened') })
      return
    }
    if ('canceled' in picked) return
    // An older pick, the screen is gone, or a run started (or its summary opened) while the dialog was open: the graph stays.
    if (pick !== this.pick || this.disposed || this.state.busy || this.state.reviewing) {
      if (picked.ok) this.release(picked.grant)
      return
    }
    if (!picked.ok) {
      this.set({ pickError: picked.message })
      void this.refreshRecent() // the main process drops a recent entry it cannot open
      return
    }
    this.adopt({ grant: picked.grant, label: picked.label }, source())
  }

  private adopt(chosen: ChosenGraph, source: GraphSource): void {
    const previous = this.state.graph
    this.document = null
    this.set({ graph: chosen, source, values: {}, pickError: null, pending: {}, saveProblem: null, saving: false })
    if (previous && previous.grant !== chosen.grant) this.release(previous.grant)
    void this.inspect(chosen, false)
  }

  private async inspect(g: ChosenGraph, quiet: boolean): Promise<void> {
    const inspection = ++this.inspection
    if (!quiet) this.set({ validation: null, validationError: null, startError: null, def: null, validating: true })
    const [checked, doc] = await Promise.all([this.ports.validate(g.grant).catch(unreachable), this.ports.document(g.grant).catch(() => null)])
    const def = doc?.definition ?? null
    // Another graph was chosen meanwhile, the screen was left, or a newer check of this graph is under way.
    if (!this.isCurrent(g) || inspection !== this.inspection) return
    this.document = doc ? { text: doc.text, hash: doc.hash } : null
    this.set({ validating: false, validation: 'message' in checked ? null : checked, validationError: 'message' in checked ? checked.message : null, def, pending: prunePending(def, this.state.pending) })
    if (agentWorkspace(def).agents === 0) return
    void this.readCapabilities()
    if (!quiet) void this.refreshAgentSettings()
  }

  // Read once per session: on start, or for an Agent graph inspected before it.
  private async readCapabilities(): Promise<void> {
    if (this.state.capabilities !== null || this.disposed) return
    this.set({ capabilities: 'loading' })
    await this.applyCapabilities()
  }

  // After a refused start: the shown report stays until the new one arrives.
  private async rereadCapabilities(): Promise<void> {
    if (!this.disposed) await this.applyCapabilities()
  }

  // Only the newest read is applied; the chosen value is dropped when the new bounds no longer hold it.
  private async applyCapabilities(): Promise<void> {
    const read = ++this.capabilityRead
    const r = await this.ports.capabilities().catch((): CapabilityResult => ({ kind: 'unreachable' }))
    if (this.disposed || read !== this.capabilityRead) return
    this.set({ capabilities: r, concurrency: keptConcurrency(this.state.concurrency, concurrencyBounds(r)) })
  }
}
