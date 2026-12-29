import { cancelOutcome, type CancelOutcome } from './cancelModel'
import { bridgeMessage } from './engine'
import { resumeOutcome, type ResumeAvailability, type ResumeOutcome } from './resumeModel'
import { permissionsOutcome, type PermissionsOutcome } from './permissionsModel'
import type { ApiResponse, Diagnostic, GraphSummary, PendingApproval, RunArtifact, RunSummary, ValidationResult } from './types'

// Thin typed wrappers over the preload bridge. Nothing here talks to the
// network: the main process owns the sidecar address and token.
const bridge = () => window.tarmind

/** A list endpoint answered with something other than a list. Callers show an error state, never an empty list. */
export class ApiError extends Error {
  constructor(readonly status: number, path: string) {
    super(`GET ${path} failed (${status})`)
  }
}

async function getList<K extends string, T>(path: string, key: K): Promise<T[]> {
  const r = await bridge().request<Record<K, T[]>>('GET', path)
  const list = r.body?.[key]
  if (r.status !== 200 || !Array.isArray(list)) throw new ApiError(r.status, path)
  return list
}

export const listRuns = (): Promise<RunSummary[]> => getList<'runs', RunSummary>('/runs', 'runs')

/** What the engine says about a run ID: found, unsupported (a newer event schema) or missing. */
export type RunLookup =
  | { kind: 'found'; summary: GraphSummary; graph: string; run: RunSummary; resume?: ResumeAvailability }
  | { kind: 'unsupported' }
  | { kind: 'missing' }

// The engine answers a run written by a newer build with a typed 422 whose code
// is stable (internal/api/readfailure.go); the message is English and not shown.
const UNSUPPORTED_SCHEMA = 'unsupported_schema'

export async function lookupRun(id: string): Promise<RunLookup> {
  const r = await bridge().request<{ run: RunSummary; graph: string; graph_summary: GraphSummary; resume?: ResumeAvailability } & ErrorBody>('GET', `/runs/${encodeURIComponent(id)}`)
  if (r.status === 422 && r.body?.error?.code === UNSUPPORTED_SCHEMA) return { kind: 'unsupported' }
  if (r.status !== 200 || !r.body || !('run' in r.body)) return { kind: 'missing' }
  return { kind: 'found', summary: r.body.graph_summary, graph: r.body.graph, run: r.body.run, ...(r.body.resume ? { resume: r.body.resume } : {}) }
}

export async function getRun(id: string): Promise<{ summary: GraphSummary; graph: string; run: RunSummary } | null> {
  const found = await lookupRun(id)
  return found.kind === 'found' ? { summary: found.summary, graph: found.graph, run: found.run } : null
}

/**
 * The artifacts of a run with the state of each file (F3.5 requirement 8), from
 * `GET /runs/{id}`. A run from an engine without artifacts reads as none; null
 * means the engine could not read the run.
 */
export async function listArtifacts(id: string): Promise<RunArtifact[] | null> {
  const r = await bridge().request<{ run: RunSummary; artifacts?: RunArtifact[] }>('GET', `/runs/${encodeURIComponent(id)}`)
  if (r.status !== 200 || !r.body || !('run' in r.body)) return null
  return Array.isArray(r.body.artifacts) ? r.body.artifacts : []
}

export const listApprovals = (): Promise<PendingApproval[]> => getList<'approvals', PendingApproval>('/approvals', 'approvals')

export interface ApiFailure {
  message: string
  diagnostics: Diagnostic[]
  /** The engine's stable error code (`error.code`) when it sent one; branch on this, never on `message`. */
  code?: string
  /** The node ids a refusal is about, as the engine sorted them (`nodes`, F2.14 ADR-0060 decision 4); never a path. */
  nodes?: string[]
}
type ErrorBody = { error?: { code?: string; message?: string }; diagnostics?: Diagnostic[]; nodes?: unknown }

// Only a list of strings is a node list; anything else is dropped rather than shown.
const nodeIds = (v: unknown): string[] | undefined => (Array.isArray(v) && v.every((n) => typeof n === 'string') ? v : undefined)

function failure(r: ApiResponse<ErrorBody>): ApiFailure {
  const code = r.body?.error?.code
  const nodes = nodeIds(r.body?.nodes)
  return { message: r.body?.error?.message ?? `request failed (${r.status})`, diagnostics: r.body?.diagnostics ?? [], ...(typeof code === 'string' ? { code } : {}), ...(nodes ? { nodes } : {}) }
}

/** Validates the granted file as it is on disk. */
export async function validateGraph(grant: string): Promise<ValidationResult | ApiFailure> {
  const r = await bridge().request<ValidationResult & ErrorBody>('POST', '/graphs/validate', { grant })
  if (r.status === 200 && r.body) return { status: r.body.status, diagnostics: r.body.diagnostics, ...(r.body.version ? { version: r.body.version } : {}), ...(r.body.node_info ? { node_info: r.body.node_info } : {}) }
  return failure(r as ApiResponse<ErrorBody>)
}

/** The requested permissions of the saved graph behind a grant (F3.9c). Read-only; it starts and writes nothing. */
export async function graphPermissions(grant: string): Promise<PermissionsOutcome> {
  try {
    const r = await bridge().request<unknown>('POST', '/graphs/permissions', { grant })
    return permissionsOutcome(r.status, r.body)
  } catch {
    return { kind: 'failed' }
  }
}

/**
 * Starts a run from the saved bytes of the granted file. `graphVersion` is the reviewed version:
 * the engine answers 409 `graph_changed` when the file holds another graph. `maxConcurrency` is sent only when given
 * (ADR-0064: absent means the engine default); the engine refuses a value above its limit with a
 * 422 whose `code` is `max_concurrency_above_limit`.
 */
export async function startRun(grant: string, inputs: string[], maxConcurrency?: number, graphVersion?: string): Promise<{ runId: string } | ApiFailure> {
  const body = { graph_grant: grant, inputs, ...(maxConcurrency === undefined ? {} : { max_concurrency: maxConcurrency }), ...(graphVersion === undefined ? {} : { graph_version: graphVersion }) }
  const r = await bridge().request<{ run_id: string } & ErrorBody>('POST', '/runs', body)
  if (r.status === 202 && r.body && 'run_id' in r.body) return { runId: r.body.run_id }
  return failure(r as ApiResponse<ErrorBody>)
}

export async function decide(runId: string, nodeRunId: string, approve: boolean, comment: string): Promise<ApiFailure | null> {
  try {
    const r = await bridge().request<ErrorBody>('POST', `/runs/${encodeURIComponent(runId)}/decisions/${encodeURIComponent(nodeRunId)}`, {
      decision: approve ? 'approved' : 'rejected',
      comment,
    })
    // 409 means somebody decided first: not an error for the person clicking.
    return r.status === 200 || r.status === 409 ? null : failure(r)
  } catch (e) {
    return { message: bridgeMessage(e), diagnostics: [] }
  }
}

/**
 * Asks the engine to cancel one run (ADR-0079). The request has no body; the
 * answer is a typed outcome. A 202 means the request is recorded, not that the
 * run has stopped: that arrives as run_finished on the event stream.
 */
export async function cancelRun(runId: string): Promise<CancelOutcome> {
  try {
    const r = await bridge().request<unknown>('POST', `/runs/${encodeURIComponent(runId)}/cancel`)
    return cancelOutcome(r.status, r.body)
  } catch {
    return { kind: 'unreachable' }
  }
}

/**
 * Asks the engine to resume an interrupted run (F3.3a). `retry` names the steps
 * with an unknown result that the person chose to run again; approvals are never
 * decided here.
 */
export async function resumeRun(id: string, retry: string[]): Promise<ResumeOutcome> {
  try {
    const r = await bridge().request<unknown>('POST', `/runs/${encodeURIComponent(id)}/resume`, { retry })
    return resumeOutcome(r.status, r.body)
  } catch {
    return { kind: 'unreachable' }
  }
}
