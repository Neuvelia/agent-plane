import type { MessageKey } from './i18n'
import type { ArtifactRead, ArtifactState, RunArtifact } from './types'

// Stored Shell logs of a run (F3.5, ADR-0074), as the engine lists them in
// `artifacts[]` of GET /runs/{id}. Pure: which artifacts a step shows and what
// each state tells the person. Content is never parsed here.

/**
 * The `log` artifacts of one step in event order. With an attempt, only that
 * attempt's; without one, every log of the node (a plain Shell node run has no
 * attempt, ADR-0074 amendment of 2026-12-20).
 */
export function logArtifactsOf(list: readonly RunArtifact[], nodeId: string, attemptId?: string): RunArtifact[] {
  return list.filter((a) => a.type === 'log' && a.node_id === nodeId && (attemptId === undefined || a.attempt_id === attemptId))
}

/**
 * The `test_output` artifacts of one step in event order (F3.5a, ADR-0099): the
 * complete output of its test command checks. One without an attempt is of the
 * check that ran before attempt 1.
 */
export function checkOutputArtifactsOf(list: readonly RunArtifact[], nodeId: string, attemptId?: string): RunArtifact[] {
  return list.filter((a) => a.type === 'test_output' && a.node_id === nodeId && (attemptId === undefined || a.attempt_id === attemptId))
}

/** A state this build does not know (a later `expired`) reads as missing: there is nothing it can open. */
export function stateOf(a: RunArtifact): ArtifactState {
  return a.state === 'available' || a.state === 'corrupt' ? a.state : 'missing'
}

/** True when the file can be asked for: listed as available and named by an id. */
export function canOpen(a: RunArtifact): boolean {
  return stateOf(a) === 'available' && typeof a.artifact_id === 'string' && a.artifact_id !== ''
}

export const STATE_TAGS: Record<ArtifactState, { key: MessageKey; tone: 'ok' | 'warn' | 'bad' }> = {
  available: { key: 'ri.fullLog.state.available', tone: 'ok' },
  missing: { key: 'ri.fullLog.state.missing', tone: 'warn' },
  corrupt: { key: 'ri.fullLog.state.corrupt', tone: 'bad' },
}

/** Why a listed log cannot be opened, or null when it can. */
export function listedNotice(a: RunArtifact): MessageKey | null {
  if (a.failure === 'write_failed') return 'ri.fullLog.writeFailed'
  const state = stateOf(a)
  if (state === 'corrupt') return 'ri.fullLog.corruptText'
  if (state === 'missing') return 'ri.fullLog.missingText'
  return null
}

/** A read that returned no text: every state but `available`. */
export type ReadRefusal = Exclude<ArtifactRead['state'], 'available'>

const READ_NOTICES: Record<ReadRefusal, MessageKey> = {
  missing: 'ri.fullLog.missingText',
  corrupt: 'ri.fullLog.corruptText',
  unknown: 'ri.fullLog.unknownText',
  invalid: 'ri.fullLog.unknownText',
  unavailable: 'ri.fullLog.unavailableText',
}

/** What a read that returned no text tells the person. */
export function readNotice(state: ReadRefusal): MessageKey {
  return READ_NOTICES[state] ?? 'ri.fullLog.unavailableText'
}
