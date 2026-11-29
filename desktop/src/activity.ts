import { str } from './eventPayloads'
import type { ApEvent } from './types'

// F2.7 FR8: the observable activity of a node, reduced from the normalized
// progress events of ADR-0011. Text comes only from those events, which the
// engine has already bounded and redacted; no private model reasoning is ever
// recorded, so none can be shown. The activity is bounded in memory: oldest
// items go first and a counter keeps how many were dropped, so a long agent
// run never grows the renderer without limit and never looks complete when it
// is not.

/** Items kept per node. */
export const MAX_ACTIVITY_ITEMS = 200
/** Characters of assistant text kept per node. */
export const MAX_ACTIVITY_TEXT = 64 * 1024

/** The normalized progress event types (events.IsNormalized in the engine). */
export const NORMALIZED_PROGRESS = new Set(['text_delta', 'tool_call_started', 'tool_call_finished', 'command_started', 'command_finished', 'file_changed', 'status'])

interface ItemBase {
  /** Attempt the event belonged to; absent for a node without a loop. */
  attemptId?: string
  sequence: number
}

export type ActivityItem =
  | (ItemBase & { kind: 'text'; sourceId: string; text: string })
  | (ItemBase & { kind: 'tool'; callId: string; name: string; status: string })
  | (ItemBase & { kind: 'command'; commandId: string; status: string; exitCode?: number })
  /** A file change the provider reported. It is a claim, never evidence (FR7). */
  | (ItemBase & { kind: 'file'; path: string; action: string })
  | (ItemBase & { kind: 'status'; code: string })

/** The engine's progress_omitted marker: some progress was not recorded. */
export interface ProgressOmitted {
  retainedEvents: number
  retainedBytes: number
  liveEvents: number
  liveBytes: number
  liveStopped: boolean
}

export interface Activity {
  items: ActivityItem[]
  /** Characters of text currently held in text items. */
  textChars: number
  /** Items dropped by the renderer's own bound (oldest first). */
  droppedItems: number
  /** Characters cut from the head of a text item that alone exceeded the text bound. */
  droppedChars: number
}

export const emptyActivity = (): Activity => ({ items: [], textChars: 0, droppedItems: 0, droppedChars: 0 })


function sameAttempt(item: ActivityItem, attemptId: string | undefined): boolean {
  return item.attemptId === attemptId
}

function findItem<K extends ActivityItem['kind']>(activity: Activity, kind: K, attemptId: string | undefined, match: (item: Extract<ActivityItem, { kind: K }>) => boolean): Extract<ActivityItem, { kind: K }> | undefined {
  for (let i = activity.items.length - 1; i >= 0; i--) {
    const item = activity.items[i]!
    if (item.kind === kind && sameAttempt(item, attemptId) && match(item as Extract<ActivityItem, { kind: K }>)) return item as Extract<ActivityItem, { kind: K }>
  }
  return undefined
}

function textChars(item: ActivityItem): number {
  return item.kind === 'text' ? item.text.length : 0
}

// enforce keeps both bounds. The text bound only ever removes text: the
// oldest text items go first, then the head of the one text item left, so a
// long assistant message never pushes tool, command or status items out. The
// item bound then drops the oldest items of any kind.
function enforce(activity: Activity): void {
  while (activity.textChars > MAX_ACTIVITY_TEXT && activity.items.filter((item) => item.kind === 'text').length > 1) {
    const oldest = activity.items.findIndex((item) => item.kind === 'text')
    activity.textChars -= textChars(activity.items[oldest]!)
    activity.items.splice(oldest, 1)
    activity.droppedItems += 1
  }
  const text = activity.items.find((item) => item.kind === 'text')
  if (activity.textChars > MAX_ACTIVITY_TEXT && text?.kind === 'text') {
    let cut = text.text.length - MAX_ACTIVITY_TEXT
    // Never split a surrogate pair: start after the low half instead.
    if (/[\uDC00-\uDFFF]/.test(text.text.charAt(cut))) cut += 1
    text.text = text.text.slice(cut)
    activity.textChars -= cut
    activity.droppedChars += cut
  }
  while (activity.items.length > MAX_ACTIVITY_ITEMS) {
    activity.textChars -= textChars(activity.items.shift()!)
    activity.droppedItems += 1
  }
}

function addText(activity: Activity, event: ApEvent): void {
  const sourceId = str(event.payload.source_id)
  const text = str(event.payload.text)
  const existing = findItem(activity, 'text', event.attempt_id, (item) => item.sourceId === sourceId)
  if (existing) existing.text += text
  else activity.items.push({ kind: 'text', sourceId, text, attemptId: event.attempt_id, sequence: event.sequence })
  activity.textChars += text.length
}

function addTool(activity: Activity, event: ApEvent): void {
  const callId = str(event.payload.call_id)
  const status = str(event.payload.status)
  const existing = findItem(activity, 'tool', event.attempt_id, (item) => item.callId === callId)
  // A finish without a start (dropped by a bound, or never sent) becomes its own item.
  if (existing) existing.status = status
  else activity.items.push({ kind: 'tool', callId, name: str(event.payload.name), status, attemptId: event.attempt_id, sequence: event.sequence })
}

function addCommand(activity: Activity, event: ApEvent): void {
  const commandId = str(event.payload.command_id)
  const status = str(event.payload.status)
  const exitCode = typeof event.payload.exit_code === 'number' ? event.payload.exit_code : undefined
  const existing = findItem(activity, 'command', event.attempt_id, (item) => item.commandId === commandId)
  if (existing) {
    existing.status = status
    if (exitCode !== undefined) existing.exitCode = exitCode
  } else activity.items.push({ kind: 'command', commandId, status, exitCode, attemptId: event.attempt_id, sequence: event.sequence })
}

/** Applies one normalized progress event to a (cloned, writable) activity. Other events are ignored. */
export function applyActivity(activity: Activity, event: ApEvent): void {
  const p = event.payload
  switch (event.type) {
    case 'text_delta':
      addText(activity, event)
      break
    case 'tool_call_started':
    case 'tool_call_finished':
      addTool(activity, event)
      break
    case 'command_started':
    case 'command_finished':
      addCommand(activity, event)
      break
    case 'file_changed':
      activity.items.push({ kind: 'file', path: str(p.path), action: str(p.action), attemptId: event.attempt_id, sequence: event.sequence })
      break
    case 'status':
      activity.items.push({ kind: 'status', code: str(p.code), attemptId: event.attempt_id, sequence: event.sequence })
      break
    default:
      return
  }
  enforce(activity)
}

const count = (v: unknown): number => (typeof v === 'number' && v >= 0 ? v : 0)

/** The payload of a progress_omitted event. */
export function progressOmitted(payload: Record<string, unknown>): ProgressOmitted {
  return {
    retainedEvents: count(payload.retained_events),
    retainedBytes: count(payload.retained_bytes),
    liveEvents: count(payload.live_events),
    liveBytes: count(payload.live_bytes),
    liveStopped: payload.live_stopped === true,
  }
}

/** Provider-reported file changes of one attempt (or of the node when `attemptId` is undefined), oldest first. */
export function reportedFiles(activity: Activity | undefined, attemptId: string | undefined): Extract<ActivityItem, { kind: 'file' }>[] {
  if (!activity) return []
  return activity.items.filter((item): item is Extract<ActivityItem, { kind: 'file' }> => item.kind === 'file' && item.attemptId === attemptId)
}
