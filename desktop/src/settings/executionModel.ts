import type { MessageKey } from '../i18n'
import type { EngineRestartResult, ExecutionSaveRefusal, ExecutionSaveResult, ExecutionSettings } from '../types'
import { RESTART_TEXT } from './agentConfig'

// Settings, Execution, "Default max concurrency" (F2.5i requirements 7 and 8): the
// pure rules behind the stepper and its notices. Main validates and keeps the value
// (execution.json) and decides nothing here; the renderer only shows main's view.

/** Why a saved change waits for a restart (the restart gate's refusal). */
export type PendingReason = 'busy' | 'runs_active' | 'unknown' | 'stopped'

/** What the last save or Restart engine told the person. */
export type ExecutionOutcome =
  | { kind: 'restarted' }
  | { kind: 'pending'; reason: PendingReason }
  | { kind: 'failed' }
  | { kind: 'refused'; code: ExecutionSaveRefusal | 'not_answered' }

/** The value the stepper shows: the saved one, else the engine's reported default (F2.5e-AC3). */
export function shownDefault(settings: ExecutionSettings | null, engineDefault: number): number {
  return settings?.saved ?? engineDefault
}

/** The stepper's enabled buttons: inside 1..cores, never while busy or with an unknown bound. */
export function stepperBounds(shown: number, cores: number | null, busy: boolean): { down: boolean; up: boolean } {
  if (busy || cores === null) return { down: false, up: false }
  return { down: shown > 1, up: shown < cores }
}

/** One step from the shown value, kept from 1 to the bound (a value above it steps into the bound). */
export function steppedDefault(shown: number, cores: number, delta: 1 | -1): number {
  return Math.min(cores, Math.max(1, shown + delta))
}

/** Maps main's save answer; a call that threw did not save as far as the person can tell. */
export function saveOutcome(result: ExecutionSaveResult | null): ExecutionOutcome {
  if (!result) return { kind: 'refused', code: 'not_answered' }
  if (!result.ok) return { kind: 'refused', code: result.code }
  if (result.applied === 'pending') return { kind: 'pending', reason: result.reason }
  return { kind: result.applied }
}

/** Maps a Restart engine answer; a call that threw is a failed restart. */
export function restartEngineOutcome(result: EngineRestartResult | null): ExecutionOutcome {
  if (!result) return { kind: 'failed' }
  if (result.ok) return { kind: 'restarted' }
  return result.reason === 'failed' ? { kind: 'failed' } : { kind: 'pending', reason: result.reason }
}

/** One notice under the row: its stable test id, tone, text and parameters. */
export interface ExecutionNotice {
  id: 'restarted' | 'pending' | 'failed' | 'clamped' | 'file-invalid' | 'bound-unknown' | 'refused' | 'load-failed'
  tone: 'status' | 'warning' | 'alert'
  text: MessageKey
  /** The restart gate's reason, shown after the pending text. */
  reason?: MessageKey
  params?: Record<string, number>
}

const notice = (id: ExecutionNotice['id'], tone: ExecutionNotice['tone'], text: MessageKey, extra: Partial<ExecutionNotice> = {}): ExecutionNotice => ({ id, tone, text, ...extra })

/** The outcome's notice; pending also shows from main's view alone, as after a reload. */
function outcomeNotices(settings: ExecutionSettings | null, outcome: ExecutionOutcome | null, stopped: boolean): ExecutionNotice[] {
  const waits = outcome?.kind === 'pending' || (!outcome && settings?.pending === true)
  // With the engine stopped nothing is restarted and no run is going: say when the value is used.
  if (waits && (stopped || (outcome?.kind === 'pending' && outcome.reason === 'stopped'))) return [notice('pending', 'status', 'settings.restart.stopped')]
  if (outcome?.kind === 'restarted') return [notice('restarted', 'status', 'settings.concurrency.restarted')]
  if (outcome?.kind === 'failed') return [notice('failed', 'alert', 'settings.agents.restart.failed')]
  if (outcome?.kind === 'refused') return [notice('refused', 'alert', 'settings.concurrency.refused')]
  if (outcome?.kind === 'pending') return [notice('pending', 'status', 'settings.concurrency.pending', { reason: outcome.reason === 'stopped' ? undefined : RESTART_TEXT[outcome.reason] })]
  return settings?.pending ? [notice('pending', 'status', 'settings.concurrency.pending')] : []
}

/** Every notice of the row, in order: the last action's, then the standing warnings of main's view. */
export function executionNotices(settings: ExecutionSettings | null, outcome: ExecutionOutcome | null, loadFailed: boolean, stopped = false): ExecutionNotice[] {
  const out = loadFailed ? [notice('load-failed', 'alert', 'settings.concurrency.loadFailed')] : []
  out.push(...outcomeNotices(settings, outcome, stopped))
  if (!settings) return out
  if (settings.clamped && settings.saved !== null && settings.used !== null) out.push(notice('clamped', 'warning', 'settings.concurrency.clamped', { params: { saved: settings.saved, cores: settings.used } }))
  if (settings.file === 'invalid') out.push(notice('file-invalid', 'warning', 'settings.concurrency.fileInvalid'))
  if (settings.cores === null) out.push(notice('bound-unknown', 'warning', 'settings.concurrency.boundUnknown'))
  return out
}

/** Restart engine is offered while a saved change waits for a restart. */
export function offersRestart(settings: ExecutionSettings | null, outcome: ExecutionOutcome | null): boolean {
  return outcome?.kind === 'pending' || (outcome?.kind !== 'restarted' && settings?.pending === true)
}
