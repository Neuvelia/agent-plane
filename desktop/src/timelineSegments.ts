import { eventTimeMs } from './eventTime'
import type { NodeView, RunView } from './reducer'

// Attempt-aware timeline segments (F2.6 requirement 6): for one node, the
// non-overlapping intervals it spent queued, in each attempt, waiting for the
// other nodes of its batch, waiting for a human, or otherwise running. Pure
// function of the node's recorded timestamps and attempt durations.

export type SegmentKind = 'queued' | 'attempt' | 'waiting' | 'human' | 'running'

/**
 * The shortest wait or gap of a loop node that is drawn. Accepting a finished
 * attempt takes a few milliseconds of bookkeeping; 100 ms is well above that and
 * a tenth of the smallest dot, so a shorter interval says nothing about a batch.
 */
export const MIN_WAIT_MS = 100

export interface TimelineSegment {
  kind: SegmentKind
  /** Offsets from the run start, in seconds (fractional: the exact event timestamps). */
  startSeconds: number
  endSeconds: number
  /** Attempt number and the outcome the engine recorded; undefined while the attempt is unfinished. */
  attempt?: number
  outcome?: string
  /** The segment ends at the newest event because no event ended it. */
  provisional: boolean
}

interface Piece {
  kind: SegmentKind
  from: number
  to: number
  attempt?: number
  outcome?: string
  provisional: boolean
}

/** Cuts every piece that starts before the previous one ended, so the result never overlaps. */
function withoutOverlap(pieces: Piece[]): Piece[] {
  const sorted = [...pieces].sort((a, b) => a.from - b.from || a.to - b.to)
  const kept: Piece[] = []
  let cursor = -Infinity
  for (const piece of sorted) {
    const from = Math.max(piece.from, cursor)
    // An instant (an attempt that took less than a millisecond) is still a fact and stays.
    if (piece.to < from) continue
    kept.push({ ...piece, from })
    cursor = piece.to
  }
  return kept
}

/** The parts of [from, to] that no taken piece covers, as running pieces; bookkeeping slivers between attempts are left out. */
function gaps(from: number, to: number, taken: Piece[], provisional: boolean): Piece[] {
  const out: Piece[] = []
  const shortest = taken.some((p) => p.kind === 'attempt') ? MIN_WAIT_MS : 0
  const drawn = (start: number, end: number, open: boolean) => end > start && (open || end - start >= shortest)
  let cursor = from
  for (const piece of taken) {
    const end = Math.min(piece.from, to)
    if (drawn(cursor, end, false)) out.push({ kind: 'running', from: cursor, to: end, provisional: false })
    cursor = Math.max(cursor, piece.to)
  }
  if (drawn(cursor, to, provisional)) out.push({ kind: 'running', from: cursor, to, provisional })
  return out
}

function pieces(n: NodeView, nodeStart: number, nodeEnd: number, provisional: boolean): Piece[] {
  const out: Piece[] = []
  for (const a of n.attempts) {
    const from = eventTimeMs(a.startedAt)
    if (from === undefined) continue
    // attempt_finished is recorded after the whole batch; the attempt ended when its own time did.
    const recorded = eventTimeMs(a.finishedAt)
    const to = a.durationMs !== undefined ? from + a.durationMs : (recorded ?? nodeEnd)
    out.push({ kind: 'attempt', from, to, attempt: a.number, outcome: a.outcome, provisional: a.finishedAt === undefined && provisional })
    if (recorded !== undefined && recorded - to >= MIN_WAIT_MS) out.push({ kind: 'waiting', from: to, to: recorded, provisional: false })
  }
  const asked = eventTimeMs(n.approvalRequestedAt)
  if (asked !== undefined) {
    const decided = eventTimeMs(n.approvalDecidedAt)
    out.push({ kind: 'human', from: asked, to: decided ?? nodeEnd, provisional: decided === undefined && provisional })
  }
  return out.filter((p) => p.from >= nodeStart)
}

/**
 * nodeSegments returns the node's segments in time order, as offsets from `runStartMs`.
 * `endMs` is the run's end or its newest event; an unfinished node is measured to it.
 */
export function nodeSegments(run: RunView, n: NodeView, runStartMs: number, endMs: number): TimelineSegment[] {
  const started = eventTimeMs(n.startedAt)
  if (started === undefined) return []
  const finished = eventTimeMs(n.finishedAt)
  const nodeEnd = Math.max(started, finished ?? endMs)
  const provisional = finished === undefined && (run.status === 'running' || run.status === 'interrupted')
  const ready = eventTimeMs(n.readyAt)
  const queued: Piece[] = ready !== undefined && ready < started ? [{ kind: 'queued', from: ready, to: started, provisional: false }] : []
  const taken = withoutOverlap(pieces(n, started, nodeEnd, provisional))
  const all = [...queued, ...taken, ...gaps(started, nodeEnd, taken, provisional)].sort((a, b) => a.from - b.from)
  return all.map((p) => ({
    kind: p.kind,
    startSeconds: Math.max(0, p.from - runStartMs) / 1000,
    endSeconds: Math.max(0, p.to - runStartMs) / 1000,
    attempt: p.attempt,
    outcome: p.outcome,
    provisional: p.provisional,
  }))
}

/** What a dot column shows. A retry attempt (number above 1) has its own tone. */
export type CellTone = 'queued' | 'running' | 'attempt' | 'retry' | 'waiting' | 'human'

export function toneOf(s: TimelineSegment): CellTone {
  if (s.kind === 'attempt') return (s.attempt ?? 1) > 1 ? 'retry' : 'attempt'
  return s.kind
}

/** The latest attempt that ran in [from, to), however briefly. */
function attemptIn(segments: TimelineSegment[], from: number, to: number): TimelineSegment | undefined {
  return segments.filter((s) => s.kind === 'attempt' && s.startSeconds < to && (s.startSeconds >= from || s.endSeconds > from)).pop()
}

/**
 * One tone per column: the segment overlapping the column's bucket the most, the
 * earlier one on a tie. A wait never hides an attempt of the same bucket, so a
 * short retry keeps its ring.
 */
export function cellsOf(segments: TimelineSegment[], columns: number, bucketSeconds: number): (CellTone | undefined)[] {
  return Array.from({ length: columns }, (_, c) => {
    const from = c * bucketSeconds
    const to = from + bucketSeconds
    let best: TimelineSegment | undefined
    let bestOverlap = 0
    for (const s of segments) {
      const overlap = Math.min(s.endSeconds, to) - Math.max(s.startSeconds, from)
      if (overlap > bestOverlap) {
        best = s
        bestOverlap = overlap
      }
    }
    if (best?.kind === 'waiting') best = attemptIn(segments, from, to) ?? best
    return best ? toneOf(best) : undefined
  })
}
