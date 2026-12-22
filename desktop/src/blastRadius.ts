// F3.9d (ADR-0078): the blast radius the engine recorded for an approval request,
// read from approval_requested (event schema 20) or from GET /approvals. The
// desktop never computes, fills in or changes a level (ADR-0071, R6): it reads
// what was recorded and shows it, and a request without the field is "not
// computed". The value is untrusted text; it is only ever rendered as text.

/** The levels of F3.9d FR1, L1 < L2 < L3. */
export const BLAST_LEVELS = ['L1', 'L2', 'L3'] as const
export type BlastLevel = (typeof BLAST_LEVELS)[number]

/** The closed reason codes of F3.9d FR6. */
export const BLAST_CODES = [
  'read_only',
  'contained',
  'writes_in_scope',
  'scope_violation',
  'scope_undeclared',
  'secret_assigned',
  'environment_ref',
  'permission_declared',
  'permission_unknown',
  'facts_missing',
  'computation_failed',
] as const
export type BlastCode = (typeof BLAST_CODES)[number]

/** The engine records at most this many reasons (events.MaxBlastRadiusReasons); a longer list is shown up to it and the rest counted. */
export const MAX_BLAST_REASONS = 8

export interface BlastReasonView {
  /** As recorded. A code outside BLAST_CODES is shown as its own text, never mapped to another. */
  code: string
  nodeId: string
  /** Only on scope_violation (FR6); a path on any other code is not shown. */
  path?: string
}

export interface BlastRadiusView {
  /** As recorded. A value outside BLAST_LEVELS is shown as its own text, never mapped to a level. */
  level: string
  reasons: BlastReasonView[]
  /** Reasons the engine counted but did not list, plus any listed that could not be read or lie past MAX_BLAST_REASONS. */
  omitted: number
}

export const isBlastLevel = (level: string): level is BlastLevel => (BLAST_LEVELS as readonly string[]).includes(level)
export const isBlastCode = (code: string): code is BlastCode => (BLAST_CODES as readonly string[]).includes(code)

const record = (v: unknown): Record<string, unknown> | undefined => (v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined)

function readReason(raw: unknown): BlastReasonView | undefined {
  const r = record(raw)
  if (!r || typeof r.code !== 'string' || typeof r.node_id !== 'string') return undefined
  const path = r.code === 'scope_violation' && typeof r.path === 'string' && r.path !== '' ? r.path : undefined
  return { code: r.code, nodeId: r.node_id, ...(path === undefined ? {} : { path }) }
}

/**
 * The recorded `blast_radius` of an approval request, or undefined when it is
 * absent or not the recorded shape: the request then renders "not computed".
 */
export function readBlastRadius(raw: unknown): BlastRadiusView | undefined {
  const b = record(raw)
  if (!b || typeof b.level !== 'string' || b.level === '' || !Array.isArray(b.reasons)) return undefined
  const reasons = b.reasons.map(readReason).filter((r): r is BlastReasonView => r !== undefined)
  const counted = typeof b.omitted_reasons === 'number' && Number.isSafeInteger(b.omitted_reasons) && b.omitted_reasons > 0 ? b.omitted_reasons : 0
  const unread = b.reasons.length - reasons.length
  return {
    level: b.level,
    reasons: reasons.slice(0, MAX_BLAST_REASONS),
    omitted: counted + unread + Math.max(0, reasons.length - MAX_BLAST_REASONS),
  }
}
