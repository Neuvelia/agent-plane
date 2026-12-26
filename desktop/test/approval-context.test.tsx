import { describe, expect, it } from 'vitest'
import approveEvents from './fixtures/demo-approve.json'
import { MAX_CONTEXT_FILES, approvalContext } from '../src/approvalContext'
import { stepMarkup } from './inspectorHarness'
import { reduceAll } from '../src/reducer'
import { demoGraph } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'
import { en } from '../src/i18n/en'
import { pl } from '../src/i18n/pl'

// demo-approve.json: recorded `agentplane run .agents/graphs/demo-vertical.yaml --approve approve --json`.
// "fast" and "flaky" feed the human node "approve"; "flaky" is a Shell loop, red then green.
const recorded = approveEvents as unknown as ApEvent[]
const waiting = recorded.slice(0, recorded.findIndex((e) => e.type === 'approval_requested') + 1)
const attemptStarts = waiting.filter((e) => e.type === 'attempt_started' && e.node_id === 'flaky')
const lastAttemptStarted = attemptStarts[attemptStarts.length - 1]!

// The inspector takes the human node's upstream nodes from the graph summary's edges.
function graphWith(upstream: string[]): GraphSummary {
  return { nodes: demoGraph.nodes, edges: [...upstream.map((from) => ({ from, to: 'approve' })), { from: 'approve', to: 'apply' }] }
}

function panel(events: ApEvent[], locale: 'en' | 'pl', opts: { upstream?: string[]; onOpenNode?: (id: string) => void } = { upstream: ['fast', 'flaky'] }) {
  return stepMarkup(reduceAll(events), graphWith(opts.upstream ?? []), 'approve', locale, opts.onOpenNode)
}

describe('approval context model', () => {
  it('reports the latest check of an upstream loop and leaves a node without one empty', () => {
    const [fast, flaky] = approvalContext(reduceAll(waiting), ['fast', 'flaky', 'fast'])
    expect(approvalContext(reduceAll(waiting), ['fast', 'flaky', 'fast'])).toHaveLength(2)
    expect(fast!.nodeId).toBe('fast')
    expect(fast!.check).toBeUndefined()
    expect(flaky!.check?.verdict).toBe('green')
  })

  it('keeps unobserved changed files unknown instead of an empty list', () => {
    for (const u of approvalContext(reduceAll(waiting), ['fast', 'flaky'])) {
      expect(u.files).toBeUndefined()
      expect(u.moreFiles).toBe(0)
    }
  })

  it('bounds the changed files and counts the rest, from the last attempt', () => {
    const paths = Array.from({ length: MAX_CONTEXT_FILES + 3 }, (_, i) => `src/f${String(i).padStart(2, '0')}.go`)
    const evidence = {
      ...lastAttemptStarted,
      type: 'node_evidence',
      sequence: 1000,
      payload: { changed_files: paths.map((path) => ({ path })) },
    } as unknown as ApEvent
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), evidence]), ['flaky'])
    expect(u!.files).toEqual(paths.slice(0, MAX_CONTEXT_FILES))
    expect(u!.moreFiles).toBe(3)
  })

  it('sorts the observed paths before bounding so the listed files are deterministic', () => {
    const paths = Array.from({ length: MAX_CONTEXT_FILES + 2 }, (_, i) => `src/f${String(i).padStart(2, '0')}.go`)
    const shuffled = [...paths].reverse()
    const evidence = {
      ...lastAttemptStarted,
      type: 'node_evidence',
      sequence: 1000,
      payload: { changed_files: shuffled.map((path) => ({ path })) },
    } as unknown as ApEvent
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), evidence]), ['flaky'])
    expect(u!.files).toEqual(paths.slice(0, MAX_CONTEXT_FILES))
    expect(u!.moreFiles).toBe(2)
  })

  it('shows the node-level changed files of an upstream node without attempts', () => {
    const fastStarted = waiting.find((e) => e.type === 'node_started' && e.node_id === 'fast')!
    const evidence = {
      ...fastStarted,
      type: 'node_evidence',
      sequence: 1000,
      payload: { changed_files: [{ path: 'b.go' }, { path: 'a.go' }] },
    } as unknown as ApEvent
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), evidence]), ['fast'])
    expect(u!.files).toEqual(['a.go', 'b.go'])
  })

  const observedBy = (start: ApEvent, sequence: number, ...paths: string[]) =>
    ({ ...start, type: 'node_evidence', sequence, payload: { changed_files: paths.map((path) => ({ path })) } }) as unknown as ApEvent

  it('[F3.9d-AC7] lists the changed files of every attempt beside the accepted check', () => {
    const earlier = observedBy(attemptStarts[0]!, 1000, 'other/a.yml', 'src/b.go')
    const later = observedBy(lastAttemptStarted, 1001, 'src/b.go', 'src/c.go')
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), earlier, later]), ['flaky'])
    expect(u!.check?.verdict).toBe('green')
    expect(u!.files).toEqual(['other/a.yml', 'src/b.go', 'src/c.go'])
    expect(u!.moreFiles).toBe(0)
  })

  it('keeps the files of an earlier attempt when the last one was not observed', () => {
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), observedBy(attemptStarts[0]!, 1000, 'a.go')]), ['flaky'])
    expect(u!.files).toEqual(['a.go'])
  })

  it('does not call an empty list complete while an attempt was not observed', () => {
    const [u] = approvalContext(reduceAll([...waiting.slice(0, -1), observedBy(lastAttemptStarted, 1000)]), ['flaky'])
    expect(u!.files).toBeUndefined()
  })
})

describe('approval context in the inspector step detail', () => {
  it('shows the reason, upstream checks and the unobserved-files notice in both languages', () => {
    for (const locale of ['en', 'pl'] as const) {
      const html = panel(waiting, locale)
      expect(html).toContain('data-testid="approval-context"')
      expect(html).toContain((locale === 'en' ? en : pl)['approval.reason'])
      expect(html).toContain((locale === 'en' ? en : pl)['approval.context.noCheck'])
      expect(html).toContain((locale === 'en' ? en : pl)['approval.context.noFiles'])
      expect(html).toContain('data-testid="approval-check"')
    }
  })

  it('offers an open-node action only when the caller can navigate', () => {
    expect(panel(waiting, 'en', { upstream: ['flaky'], onOpenNode: () => undefined })).toContain('Open flaky for attempts and details')
    expect(panel(waiting, 'en', { upstream: ['flaky'] })).not.toContain('Open flaky')
  })

  it('shows no context section without upstream nodes', () => {
    expect(panel(waiting, 'en', {})).not.toContain('data-testid="approval-context"')
  })
})
