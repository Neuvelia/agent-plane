import type { MessageKey } from './i18n'

// Resume of an interrupted run through POST /runs/{id}/resume (F3.3a). Pure: it
// turns the engine's answer into a typed outcome, matched on the status and
// `error.code` and never on the message text. Whether a run can be resumed, and
// what a resume refuses, is decided by the engine only.

/** The `resume` member of GET /runs/{id}; absent for a run that is not interrupted. */
export interface ResumeAvailability {
  available: boolean
  reason?: 'not_resumable' | 'unreadable' | 'unsupported_platform'
}

export type ResumeOutcome =
  /** 202: run_resumed is on disk. */
  | { kind: 'accepted'; warnings: string[] }
  /** E_RESUME_UNCERTAIN_NODES: the steps the person may ask to run again. */
  | ({ kind: 'uncertain' } & UncertainQuestion)
  /** Any other refusal. `message` and `details` are the engine's text, shown as data. */
  | { kind: 'refused'; code: string; message: string; details: string[] }
  /** The request did not reach the engine, or its answer did not come back. */
  | { kind: 'unreachable' }

/** What the person is asked about, as the engine said it. */
export interface UncertainQuestion {
  nodes: string[]
  steps: UncertainStep[]
}

/** What running one uncertain step again does besides running it (`steps` of the refusal). */
export interface UncertainStep {
  node: string
  /** The worktree, with all the unfinished work in it, that is deleted. */
  deletesWorktree?: string
  /** The recorded decision of a step that asks again. */
  decision?: string
}

/** Both name the same steps with the same effects. A path the engine hides cannot be told from another hidden one. */
export function sameQuestion(a: UncertainQuestion, b: UncertainQuestion): boolean {
  const said = (q: UncertainQuestion) => JSON.stringify([q.nodes, q.steps.map((s) => [s.node, s.deletesWorktree ?? '', s.decision ?? ''])])
  return said(a) === said(b)
}

const UNCERTAIN = 'E_RESUME_UNCERTAIN_NODES'

/** Every code this app explains; any other gets the general sentence. */
export const EXPLAINED_CODES = [
  'E_RESUME_LOCKED',
  'E_RESUME_TERMINAL',
  'E_RESUME_GRAPH_CHANGED',
  'E_RESUME_VALUES_MISSING',
  'E_RESUME_VALUE_CORRUPT',
  'E_RESUME_WORKSPACE_MISSING',
  'E_RESUME_UNCERTAIN_NODES',
  'E_RESUME_RUNNER_ALIVE',
  'E_RESUME_ORPHAN_ALIVE',
  'E_RESUME_SCOPE_VIOLATION',
  'E_RESUME_STORE_IN_WORKSPACE',
  'E_RESUME_POLICY_BLOCKED',
  'E_RESUME_WORKSPACE_VIEW',
  'E_RESUME_SECRET_SEARCH',
  'resume_other_workspace',
  'resume_refused',
  'adapter_not_registered',
  'adapter_mismatch',
  'adapter_unavailable',
  'redaction_variable_unset',
  'redaction_variable_invalid',
  'agent_environment_not_redacted',
  'cannot_start',
  'engine_restarting',
  'shutting_down',
  'unsupported_schema',
  'not_found',
] as const

/** Refusals whose engine message gives a command that needs the store of this app. */
export const STORE_COMMAND_CODES: readonly string[] = ['resume_other_workspace', 'E_RESUME_ORPHAN_ALIVE']

/** The sentence for a refusal code: what it means and what to do next. */
export function refusalKey(code: string): MessageKey {
  return (EXPLAINED_CODES as readonly string[]).includes(code) ? (`resume.code.${code}` as MessageKey) : 'resume.code.other'
}

type Body = {
  run_id?: unknown
  warnings?: unknown
  error?: { code?: unknown; message?: unknown }
  nodes?: unknown
  values?: unknown
  paths?: unknown
  diagnostics?: unknown
  steps?: unknown
} | null

const text = (v: unknown): string => (typeof v === 'string' ? v : '')
const records = (v: unknown): Record<string, unknown>[] => (Array.isArray(v) ? v.filter((x): x is Record<string, unknown> => x !== null && typeof x === 'object') : [])
const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])

function uncertainSteps(v: unknown): UncertainStep[] {
  return records(v).map((s) => ({ node: text(s.node_id), deletesWorktree: text(s.deletes_worktree) || undefined, decision: text(s.decision) || undefined }))
}

// What a refusal names besides its message: steps, values, files and diagnostics.
function details(body: Body): string[] {
  return [
    ...strings(body?.nodes),
    ...records(body?.values).map((v) => [text(v.node_id), text(v.port)].filter(Boolean).join('.')),
    ...records(body?.paths).map((p) => `${text(p.node_id)}: ${text(p.path)}`),
    ...records(body?.diagnostics).map((d) => text(d.message)),
  ].filter((line) => line !== '')
}

/** The typed outcome of the engine's answer. */
export function resumeOutcome(status: number, raw: unknown): ResumeOutcome {
  const body = (raw !== null && typeof raw === 'object' ? raw : null) as Body
  if (status === 202 && typeof body?.run_id === 'string') return { kind: 'accepted', warnings: records(body.warnings).map((w) => text(w.text)).filter(Boolean) }
  const code = text(body?.error?.code) || `http_${status}`
  const nodes = strings(body?.nodes)
  if (code === UNCERTAIN && nodes.length > 0) return { kind: 'uncertain', nodes, steps: uncertainSteps(body?.steps) }
  return { kind: 'refused', code, message: text(body?.error?.message), details: details(body) }
}
