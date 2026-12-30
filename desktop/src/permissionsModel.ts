import type { Diagnostic } from './types'

// F3.9c (ADR-0039): the answer of POST /graphs/permissions, as received. The
// engine decides every permission, source, state and blocker; this module only
// reads the answer and derives nothing about what a permission may do.

export interface Permission {
  name: string
  request: string
  value: string[]
  state: string
  applied: boolean
}

/** The code of a check the engine had no answer about in time; it is held by nobody's word. */
export const NOT_CHECKED = 'W_CONFINEMENT_NOT_CHECKED'

/** What the step's test command is held to (F3.9f requirement 12). */
export interface CheckConfinement {
  required: boolean
  held: boolean
  network: boolean
  writes: boolean
  credentials: boolean
  localhost?: string
  code?: string
  message?: string
}

export interface NodePermissions {
  id: string
  type: string
  permissions: Permission[]
  secrets: string[]
  warnings?: { code: string; message: string }[]
  check?: CheckConfinement
}

export interface PermissionsReport {
  version: number
  mode: string
  nodes: NodePermissions[]
}

export interface Blocker {
  code: string
  node: string
  path: string
  message: string
  suggestion: string
}

export type Sources = Record<string, Record<string, string>>

export interface PermissionsReady {
  kind: 'ready'
  /** Hash of the saved file the engine answered for. */
  hash: string
  report: PermissionsReport
  blockers: Blocker[]
  sources: Sources
}

/** `unsupported`: an engine without the route. Both views are then hidden. */
export type PermissionsOutcome = PermissionsReady | { kind: 'invalid' } | { kind: 'failed' } | { kind: 'unsupported' }

interface Body {
  status?: string
  hash?: string
  error?: { code?: string }
  report?: PermissionsReport
  blockers?: Blocker[]
  sources?: Sources
  diagnostics?: Diagnostic[]
}

export function permissionsOutcome(status: number, body: unknown): PermissionsOutcome {
  const b = body as Body | null
  // An unknown route answers without an error code; an unknown grant is also 404 and is a failure.
  if (status === 405 || (status === 404 && !b?.error?.code)) return { kind: 'unsupported' }
  if (status !== 200 || !b) return { kind: 'failed' }
  if (b.status === 'invalid') return { kind: 'invalid' }
  if (!Array.isArray(b.report?.nodes) || typeof b.hash !== 'string') return { kind: 'failed' }
  return { kind: 'ready', hash: b.hash, report: b.report, blockers: b.blockers ?? [], sources: b.sources ?? {} }
}

// The F3.9 report's word for a permission the graph says nothing about.
export const NOT_DECLARED = 'unrestricted (not declared)'

/** How many steps say something about their permissions, hold a secret or a warning, or protect their test command. */
export function declaringSteps(report: PermissionsReport): number {
  return report.nodes.filter((n) => n.check !== undefined || n.secrets.length > 0 || (n.warnings?.length ?? 0) > 0 || n.permissions.some((p) => p.request !== NOT_DECLARED)).length
}
