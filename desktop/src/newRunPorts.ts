import type { ApiFailure } from './api'
import type { CapabilityResult } from './capabilities'
import type { EditOutcome } from './editor/api'
import type { Definition, Op, SaveOutcome } from './editor/types'
import type { AgentSettings, ChosenGraph, GraphGrantResult, RecentGraph, RepositoryEntry, ValidationResult } from './types'

// F2.5e: the ports and the state of New run's session (newRunSession.ts), apart from its
// ordering rules so each file has one reason to change.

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
  /** `maxConcurrency` is absent for the engine default (ADR-0064); `graphVersion` is the reviewed graph. */
  start(grant: string, inputs: string[], maxConcurrency?: number, graphVersion?: string): Promise<{ runId: string } | ApiFailure>
  capabilities(): Promise<CapabilityResult>
  /** Main's agent settings: adapter rows with `{name, set}` pairs, never a path or value (ADR-0062). */
  agentSettings(): Promise<AgentSettings>
}

/** The text and hash of the granted file when it was last read, and its parsed definition. */
export interface GraphDocument {
  text: string
  hash: string
  definition: Definition | null
  /** Semantic version of `definition`; absent when the text does not parse. */
  version?: string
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
  /** The graph text `def` was read from; what the permissions panel asks about (F3.9c). */
  text: string | null
  values: Readonly<Record<string, string>>
  validation: ValidationResult | null
  validationError: string | null
  validating: boolean
  /** Choosing a graph failed (dialog or recent entry); not a refused start. */
  pickError: string | null
  /** A restarted engine did not take this graph back: it must be chosen again (#505). */
  disconnected?: boolean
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

/** An error's message, or `fallback` for anything that is not an Error. */
export const errorMessage = (e: unknown, fallback: string): string => (e instanceof Error && !e.message.startsWith('Error invoking remote method') ? e.message : fallback)

const unreachableText = 'the engine could not be reached'

/** One edit batch on the last-read text, then one save with its hash. Null when the file was written; nothing is written otherwise. */
export async function writePending(ports: Pick<NewRunPorts, 'edit' | 'save'>, grant: string, doc: { text: string; hash: string }, ops: Op[]): Promise<SaveProblem | null> {
  const edited = await ports.edit(grant, doc.text, ops).catch((e): EditOutcome => ({ ok: false, code: 'unavailable', message: errorMessage(e, unreachableText) }))
  if (!edited.ok) return { kind: 'failed', message: edited.message }
  const saved = await ports.save(grant, doc.hash, edited.doc.text).catch((e): SaveOutcome => ({ kind: 'failed', code: 'unavailable', message: errorMessage(e, unreachableText) }))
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
