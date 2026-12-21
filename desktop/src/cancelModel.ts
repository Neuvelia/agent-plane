import type { RunView } from './reducer'

// Cancel of one run through POST /runs/{id}/cancel (ADR-0079). This module is
// pure: it turns the engine's answer into a typed outcome, matched on the
// status and `error.code` and never on the message text, and decides what the
// Cancel control shows. The run's state still comes only from its events: a
// 202 means "requested", never "cancelled"; cancel_requested and run_finished
// on the stream say the rest (ADR-0019: the UI never decides state).

/** What the engine answered to one cancel request. */
export type CancelOutcome =
  /** 202: the request is on disk, or one was already (`alreadyRequested`, `reason` is the first recorded cause). */
  | { kind: 'requested'; reason: string; alreadyRequested: boolean }
  /** 409 run_finished: the run had ended; status and reason as its run_finished recorded them. */
  | { kind: 'finished'; status: string; reason: string }
  /** 409 run_not_active: the run is stored but this engine does not execute it. */
  | { kind: 'not_active'; status: string }
  /** 404 not_found: the engine does not know the run. */
  | { kind: 'not_found' }
  /** 422 unsupported_schema: a newer engine wrote the run. */
  | { kind: 'unsupported' }
  /** 500 cancel_not_recorded: the request could not be stored, so nothing was cancelled by it. */
  | { kind: 'not_recorded' }
  /** Any other answer (400 bad_request, 401, 500 internal, an older engine's plain 404): the code as received. */
  | { kind: 'refused'; code: string }
  /** The request did not reach the engine (no sidecar). */
  | { kind: 'unreachable' }

type Body = {
  cancel?: { run_id?: unknown; reason?: unknown; already_requested?: unknown }
  error?: { code?: unknown }
  run?: { status?: unknown; reason?: unknown }
} | null

const text = (v: unknown): string => (typeof v === 'string' ? v : '')

/** The typed outcome of the engine's answer (ADR-0079 decision 2). */
export function cancelOutcome(status: number, raw: unknown): CancelOutcome {
  const body = (raw !== null && typeof raw === 'object' ? raw : null) as Body
  const accepted = body?.cancel
  if (status === 202 && accepted && typeof accepted.run_id === 'string' && typeof accepted.reason === 'string') {
    return { kind: 'requested', reason: accepted.reason, alreadyRequested: accepted.already_requested === true }
  }
  const code = text(body?.error?.code)
  const known = `${status} ${code}`
  switch (known) {
    case '409 run_finished':
      return { kind: 'finished', status: text(body?.run?.status), reason: text(body?.run?.reason) }
    case '409 run_not_active':
      return { kind: 'not_active', status: text(body?.run?.status) }
    case '404 not_found':
      return { kind: 'not_found' }
    case '422 unsupported_schema':
      return { kind: 'unsupported' }
    case '500 cancel_not_recorded':
      return { kind: 'not_recorded' }
    default:
      return { kind: 'refused', code: code || `http_${status}` }
  }
}

/** Where the person is in one cancel: view state only, never run state. */
export type CancelPhase =
  | { kind: 'idle' }
  | { kind: 'confirming' }
  | { kind: 'sending' }
  | { kind: 'answered'; outcome: CancelOutcome }

/** What the Cancel control shows. */
export type CancelControl =
  /** Nothing: the run is not running (its events say how it ended). */
  | { kind: 'hidden' }
  /** "Stop run…"; `problem` is the previous attempt's answer when it may be tried again. */
  | { kind: 'offer'; problem?: CancelOutcome }
  | { kind: 'confirm' }
  | { kind: 'sending' }
  /** Stop requested: from the run's cancel_requested, or from this engine's 202 until that event arrives. */
  | { kind: 'pending'; reason: string }
  /** The engine said this run cannot be stopped here; trying again would not change that. */
  | { kind: 'blocked'; outcome: CancelOutcome }

// Answers after which a new request could succeed; the others describe the run itself.
const RETRYABLE = new Set<CancelOutcome['kind']>(['not_recorded', 'refused', 'unreachable'])

/** The control for a run as its events reduce it and the person's phase. */
export function cancelControl(run: RunView, phase: CancelPhase): CancelControl {
  if (run.status !== 'running') return { kind: 'hidden' }
  if (run.cancelRequested) return { kind: 'pending', reason: run.cancelRequested.reason }
  switch (phase.kind) {
    case 'idle':
      return { kind: 'offer' }
    case 'confirming':
      return { kind: 'confirm' }
    case 'sending':
      return { kind: 'sending' }
    default: {
      const outcome = phase.outcome
      if (outcome.kind === 'requested') return { kind: 'pending', reason: outcome.reason }
      return RETRYABLE.has(outcome.kind) ? { kind: 'offer', problem: outcome } : { kind: 'blocked', outcome }
    }
  }
}
