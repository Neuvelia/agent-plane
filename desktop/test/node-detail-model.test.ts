import { describe, expect, it } from 'vitest'
import agentEvents from './fixtures/agent-scope-retry.json'
import progressEvents from './fixtures/agent-progress.json'
import { MAX_ACTIVITY_ITEMS, MAX_ACTIVITY_TEXT } from '../src/activity'
import { compareModel, defaultPair } from '../src/compare'
import { MAX_EVENT_ROWS, nodeView, reduce, reduceAll, type RunView } from '../src/reducer'
import type { ApEvent } from '../src/types'

// F2.7 reducer and model contracts: activity bounds, the EventLog without
// normalized progress, replay equality and the Compare "Task input" row.

const scoped = agentEvents as unknown as ApEvent[]
const progress = progressEvents as unknown as ApEvent[]
const NORMALIZED = ['text_delta', 'tool_call_started', 'tool_call_finished', 'command_started', 'command_finished', 'file_changed', 'status']

const template = progress.find((e) => e.type === 'text_delta')!
const delta = (sequence: number, sourceId: string, text: string): ApEvent => ({ ...template, sequence, payload: { source_id: sourceId, text } })

describe('activity bounds [F2.7 FR8]', () => {
  it('keeps at most 200 items and 64 KiB of text from 10,000 text_delta events, counting the dropped', () => {
    const events: ApEvent[] = []
    for (let i = 1; i <= 10_000; i++) events.push(delta(i, `s${i}`, 'x'.repeat(100)))
    const last = events[events.length - 1]!
    events.push({ ...last, node_id: undefined, sequence: 10_001, type: 'progress_omitted', payload: { retained_events: 1, retained_bytes: 1, live_events: 0, live_bytes: 0, live_stopped: false } })
    const run = reduceAll(events)
    const activity = run.nodes.work!.activity!
    expect(activity.items.length).toBeLessThanOrEqual(MAX_ACTIVITY_ITEMS)
    expect(activity.textChars).toBeLessThanOrEqual(MAX_ACTIVITY_TEXT)
    expect(activity.textChars).toBe(activity.items.reduce((sum, item) => sum + (item.kind === 'text' ? item.text.length : 0), 0))
    expect(activity.droppedItems).toBe(10_000 - activity.items.length)
    // The newest items are the ones kept.
    expect(activity.items[activity.items.length - 1]!.sequence).toBe(10_000)
    expect(run.tail.some((row) => NORMALIZED.includes(row.type))).toBe(false)
    expect(run.tail.some((row) => row.type === 'progress_omitted')).toBe(true)
    expect(run.eventCount).toBe(10_001)
  })

  it('keeps the newest 64 KiB of a single text source', () => {
    const events = Array.from({ length: 100 }, (_, i) => delta(i + 1, 'one', String(i % 10).repeat(1024)))
    const activity = reduceAll(events).nodes.work!.activity!
    expect(activity.items).toHaveLength(1)
    expect(activity.textChars).toBe(MAX_ACTIVITY_TEXT)
    expect(activity.droppedChars).toBe(100 * 1024 - MAX_ACTIVITY_TEXT)
    expect(activity.items[0]!.kind === 'text' && activity.items[0]!.text.endsWith('9'.repeat(1024))).toBe(true)
  })

  it('the text bound removes only text: tool, command and status items survive a long message', () => {
    const command = progress.find((e) => e.type === 'command_finished')!
    const commands = Array.from({ length: 50 }, (_, k): ApEvent => ({ ...command, sequence: k + 1, payload: { command_id: `c${k}`, status: 'completed', exit_code: k } }))
    const activity = reduceAll([...commands, delta(100, 'long', 'y'.repeat(70 * 1024))]).nodes.work!.activity!
    expect(activity.items.filter((item) => item.kind === 'command')).toHaveLength(50)
    expect(activity.droppedItems).toBe(0)
    expect(activity.textChars).toBe(MAX_ACTIVITY_TEXT)
    expect(activity.droppedChars).toBe(70 * 1024 - MAX_ACTIVITY_TEXT)
  })

  it('drops the oldest text item first when several exceed the text bound', () => {
    const activity = reduceAll([delta(1, 'a', 'a'.repeat(40 * 1024)), delta(2, 'b', 'b'.repeat(40 * 1024))]).nodes.work!.activity!
    expect(activity.items.map((item) => item.kind === 'text' && item.sourceId)).toEqual(['b'])
    expect(activity.droppedItems).toBe(1)
  })

  it('never splits a surrogate pair when cutting text', () => {
    const emoji = '\u{1F600}'
    const text = 'x' + emoji.repeat(MAX_ACTIVITY_TEXT / 2)
    const item = reduceAll([delta(1, 'e', text)]).nodes.work!.activity!.items[0]!
    expect(item.kind === 'text' && /^[\uDC00-\uDFFF]/.test(item.text)).toBe(false)
  })

  it('turns a tool_call_finished without a start into its own item', () => {
    const finished = progress.find((e) => e.type === 'tool_call_finished')!
    const items = reduceAll([finished]).nodes.work!.activity!.items
    expect(items).toEqual([{ kind: 'tool', callId: 'call-1', name: 'read_file', status: 'completed', attemptId: undefined, sequence: finished.sequence }])
  })
})

describe('EventLog [F2.7 FR9]', () => {
  it('holds no normalized progress rows but counts every event', () => {
    const run = reduceAll(progress)
    expect(run.tail.map((row) => row.type)).not.toEqual(expect.arrayContaining(NORMALIZED))
    expect(run.tail.length).toBeLessThanOrEqual(MAX_EVENT_ROWS)
    expect(run.eventCount).toBe(progress.length)
  })
})

describe('replay equality [F2.7]', () => {
  const detail = (run: RunView, id: string) => {
    const n = nodeView(run, id)
    return { activity: n.activity, changedFiles: n.changedFiles, check: n.check, adapter: n.adapter, attempts: n.attempts.map((a) => ({ files: a.changedFiles, check: a.check, input: a.input })) }
  }

  it('stored replay, batched live delivery and duplicated delivery give equal node detail', () => {
    for (const [events, id] of [[progress, 'work'], [scoped, 'work']] as const) {
      const stored = reduceAll(events)
      let live = reduceAll(events.slice(0, 5))
      live = reduceAll(events.slice(3, 11), live)
      live = reduceAll(events.slice(9), live)
      const duplicated = events.flatMap((e) => [e, e]).reduce(reduce, reduceAll([]))
      expect(detail(live, id)).toEqual(detail(stored, id))
      expect(detail(duplicated, id)).toEqual(detail(stored, id))
    }
  })
})

describe('Compare task input (F2.7 FR15)', () => {
  const pairOf = (events: ApEvent[]) => {
    const run = reduceAll(events)
    const n = nodeView(run, 'work')
    const pair = defaultPair(n)!
    return compareModel(run, n, pair.from, pair.to, 'agent')!
  }

  it('says same when both attempts recorded equal fingerprints [F2.7-AC2]', () => {
    expect(pairOf(scoped).taskInput).toBe('same')
  })

  it('says different when the fingerprints differ [F2.7-AC2]', () => {
    let second = false
    const events = scoped.map((e) => {
      if (e.type !== 'attempt_input') return e
      const changed = second ? { ...e, payload: { ...e.payload, task_fingerprint: 'f'.repeat(64) } } : e
      second = true
      return changed
    })
    expect(pairOf(events).taskInput).toBe('different')
  })

  it('says unknown when an attempt has no attempt_input', () => {
    const first = scoped.find((e) => e.type === 'attempt_input')!
    expect(pairOf(scoped.filter((e) => e !== first)).taskInput).toBe('unknown')
  })
})
