// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ApprovalBox } from '../src/approvalBox'
import { MAX_BLAST_REASONS, readBlastRadius, type BlastRadiusView } from '../src/blastRadius'
import { I18nProvider } from '../src/i18n/context'
import type { Locale } from '../src/i18n'
import { en } from '../src/i18n/en'
import { pl } from '../src/i18n/pl'
import type { InboxItem } from '../src/inbox'
import { InboxDetail } from '../src/InboxDetail'
import { nodeView, reduceAll } from '../src/reducer'
import { createBridge } from '../src/storybook/bridge'
import { agentDiffGraph, agentDiffWaiting, approvalsOf, blastAbsent, blastL1, blastL3Omitted, blastL3Permission, demoGraph, summaryOf, waitingForHuman, withBlastRadius } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'
import { Approvals } from '../src/views'
import { stepMarkup } from './inspectorHarness'

// F3.9d T4 (FR6, FR7; ADR-0078, ADR-0071): the approval panel and the Inbox show the blast
// radius the engine recorded and never compute one. Fixtures are recorded streams
// (src/storybook/fixtures.ts) with only approval_requested's blast_radius changed.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

const blastOf = (html: string) => /<div class="blast" data-testid="blast-radius"[^>]*>.*?<div class="mu">[^<]*<\/div><\/div>/.exec(html)?.[0] ?? ''
const levelOf = (html: string) => /data-testid="blast-radius" data-level="([^"]*)"/.exec(html)?.[1]
/** The inspector's detail of the waiting human node: the approval panel fed by the reducer. */
const panel = (events: ApEvent[], graph: GraphSummary, locale: Locale = 'en') => stepMarkup(reduceAll(events), graph, 'approve', locale)

describe('the recorded blast radius as read from the stream and the API', () => {
  it('[F3.9d-AC4] the reducer keeps the engine record as it is', () => {
    expect(nodeView(reduceAll(agentDiffWaiting), 'approve').approval?.blastRadius).toEqual({ level: 'L3', reasons: [{ code: 'scope_violation', nodeId: 'work', path: 'outside.go' }], omitted: 0 })
  })

  it('[F3.9d-AC3] a request without the field, or from a stream before schema 20, has no level', () => {
    expect(waitingForHuman[0]!.event_schema_version).toBeLessThan(20)
    expect(nodeView(reduceAll(waitingForHuman), 'approve').approval?.blastRadius).toBeUndefined()
    expect(nodeView(reduceAll(blastAbsent), 'approve').approval?.blastRadius).toBeUndefined()
    expect(approvalsOf(waitingForHuman)[0]).not.toHaveProperty('blast_radius')
  })

  it('reads untrusted values without changing a level or a code, and shows a path only on scope_violation', () => {
    expect(readBlastRadius({ level: 'L9', reasons: [{ code: 'later_code', node_id: 'n', path: 'p' }] })).toEqual({ level: 'L9', reasons: [{ code: 'later_code', nodeId: 'n' }], omitted: 0 })
    expect(readBlastRadius({ level: 'L2', reasons: [{ code: 'scope_violation', node_id: 'n', path: 'a/b' }] })!.reasons[0]!.path).toBe('a/b')
    for (const bad of [undefined, null, 'L3', [], { level: 'L3' }, { level: '', reasons: [] }, { level: 3, reasons: [] }]) expect(readBlastRadius(bad), JSON.stringify(bad)).toBeUndefined()
  })

  it('counts reasons it cannot read and reasons past the bound with the omitted ones', () => {
    const many = Array.from({ length: MAX_BLAST_REASONS + 2 }, (_, i) => ({ code: 'read_only', node_id: `n${i}` }))
    const view = readBlastRadius({ level: 'L1', reasons: [...many, { code: 1 }, 'x'], omitted_reasons: 3 })!
    expect(view.reasons).toHaveLength(MAX_BLAST_REASONS)
    expect(view.omitted).toBe(3 + 2 + 2)
    expect(readBlastRadius({ level: 'L1', reasons: [], omitted_reasons: -4 })!.omitted).toBe(0)
  })
})

describe('the approval panel', () => {
  it('[F3.9d-AC4] shows a level the renderer could not derive: L3 permission_declared on a request whose context lists no changes', () => {
    const html = panel(blastL3Permission, demoGraph)
    expect(html).toContain(en['approval.context.noFiles'])
    const blast = blastOf(html)
    expect(levelOf(html)).toBe('L3')
    expect(blast).toContain(en['blast.level.L3'])
    expect(blast).toContain(`data-code="permission_declared"><span>${en['blast.reason.permission_declared']}</span><span class="mono mu">flaky</span></li>`)
    expect(blast).not.toContain('blast-path')
  })

  it('[F3.9d-AC4] shows L1 over an upstream attempt that changed a file outside its scope: the record wins', () => {
    const html = panel(blastL1, agentDiffGraph)
    expect(html).toContain('outside.go')
    expect(levelOf(html)).toBe('L1')
    expect(blastOf(html)).toContain(en['blast.reason.contained'])
    expect(blastOf(html)).not.toContain('outside.go')
  })

  it('[F3.9d-AC4] shows the path of a scope violation and the reasons the engine did not list', () => {
    const blast = blastOf(panel(blastL3Omitted, agentDiffGraph, 'pl'))
    expect(blast.match(/data-testid="blast-reason"/g)).toHaveLength(8)
    expect(blast).toContain('<span class="mono" data-testid="blast-path">scripts/release.sh</span>')
    expect(blast).toContain(pl['blast.omitted'].replace('{count}', '4'))
  })

  it('[F3.9d-AC3] renders "not computed" for a stream before schema 20 and for a request without the field', () => {
    for (const html of [panel(waitingForHuman, demoGraph), panel(blastAbsent, agentDiffGraph)]) {
      expect(levelOf(html)).toBe('not-computed')
      expect(blastOf(html)).toContain(en['blast.notComputed'])
      expect(blastOf(html)).not.toContain('blast-level')
    }
  })

  it('renders every recorded value as text, never as markup', () => {
    const hostile = '<img src=x onerror=alert(1)>'
    const html = panel(withBlastRadius(agentDiffWaiting, { level: hostile, reasons: [{ code: hostile, node_id: hostile }, { code: 'scope_violation', node_id: 'work', path: hostile }] }), agentDiffGraph)
    expect(html).not.toContain('<img')
    expect(levelOf(html)).toBe('unknown')
    expect(html).toContain('&lt;img src=x onerror=alert(1)&gt;')
  })
})

let root: Root
let host: HTMLDivElement
let sent: { method: string; path: string; body: unknown }[]
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
  sent = []
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

/** The story bridge over one waiting run, listing its approval as GET /approvals would, with every decision request kept. */
function serve(events: ApEvent[], graph: GraphSummary) {
  const b = createBridge({ runs: [{ summary: summaryOf(events, 'running'), graph, yaml: '', events, ending: 'open' }], approvals: approvalsOf(events) })
  const request = b.request
  b.request = ((...args: Parameters<typeof request>) => {
    if (args[1].includes('/decisions/')) sent.push({ method: args[0], path: args[1], body: args[2] })
    return request(...args)
  }) as typeof request
  window.agentplane = b
}

async function show(node: React.ReactNode) {
  await act(async () => {
    root.render(<I18nProvider locale="en">{node}</I18nProvider>)
  })
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
}

const itemOf = (events: ApEvent[]): InboxItem => {
  const approval = approvalsOf(events)[0]!
  return { key: approval.node_run_id, kind: 'approval', group: 'waiting', runId: approval.run_id, graphId: events[0]!.graph_id, at: events[0]!.timestamp, approval }
}
const inboxDetail = (events: ApEvent[]) => <InboxDetail item={itemOf(events)} age="" onOpenRun={() => undefined} onDecided={() => undefined} onSettled={() => undefined} />
const shown = () => host.querySelector<HTMLElement>('[data-testid="blast-radius"]')

describe('the Inbox and the Approvals screen read the level from GET /approvals', () => {
  it('[F3.9d-AC4] the Inbox shows the listed L3 permission_declared, with no changes in its context', async () => {
    serve(blastL3Permission, demoGraph)
    await show(inboxDetail(blastL3Permission))
    expect(host.querySelector('[data-testid="inbox-changed"]')).toBeNull()
    expect(shown()?.dataset.level).toBe('L3')
    expect([...shown()!.querySelectorAll<HTMLElement>('[data-testid="blast-reason"]')].map((r) => [r.dataset.code, r.textContent])).toEqual([['permission_declared', `${en['blast.reason.permission_declared']}flaky`]])
  })

  it('[F3.9d-AC4] the Approvals screen shows the listed level', async () => {
    serve(blastL1, agentDiffGraph)
    await show(<Approvals onOpen={() => undefined} />)
    expect(shown()?.dataset.level).toBe('L1')
  })

  it('[F3.9d-AC3] the Inbox renders "not computed" for an approval listed without the field, from an older engine or not', async () => {
    for (const events of [waitingForHuman, blastAbsent]) {
      serve(events, events === waitingForHuman ? demoGraph : agentDiffGraph)
      await show(inboxDetail(events))
      expect(shown()?.dataset.level).toBe('not-computed')
      expect(shown()?.textContent).toContain(en['blast.notComputed'])
      await act(async () => root.render(<></>))
    }
  })
})

describe('the level adds attention only (F3.9d FR7)', () => {
  const l1 = withBlastRadius(agentDiffWaiting, { level: 'L1', reasons: [{ code: 'read_only', node_id: 'work' }] })
  const views: [string, BlastRadiusView | undefined][] = [
    ['L1', readBlastRadius({ level: 'L1', reasons: [{ code: 'read_only', node_id: 'work' }] })],
    ['L3', readBlastRadius({ level: 'L3', reasons: [{ code: 'scope_violation', node_id: 'work', path: 'outside.go' }] })],
    ['not computed', undefined],
  ]

  async function decideInPanel(blastRadius: BlastRadiusView | undefined, button: string) {
    sent = []
    serve(agentDiffWaiting, agentDiffGraph)
    await show(<ApprovalBox runId="r1" nodeRunId="nr1" prompt="Ship?" context={[]} blastRadius={blastRadius} />)
    const controls = [...host.querySelectorAll('button')].map((b) => [b.textContent, b.disabled])
    await act(async () => [...host.querySelectorAll('button')].find((b) => b.textContent === button)!.click())
    return { controls, sent: [...sent] }
  }

  it('[F3.9d-AC4] Approve and Reject in the panel send the same request and look the same for every level', async () => {
    for (const button of [en['approval.approve'], en['approval.reject']]) {
      const results = []
      for (const [, view] of views) results.push(await decideInPanel(view, button))
      expect(results[0]!.sent).toHaveLength(1)
      for (const r of results) expect(r).toEqual(results[0])
    }
  })

  async function decideInInbox(events: ApEvent[], testId: string) {
    sent = []
    serve(events, agentDiffGraph)
    await show(inboxDetail(events))
    const bar = host.querySelector('[data-testid="inbox-decide"]')!.innerHTML
    await act(async () => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)!.click())
    await act(async () => root.render(<></>))
    return { bar, sent: [...sent] }
  }

  it('[F3.9d-AC4] Approve and Reject in the Inbox send the same request and look the same for L1 and L3', async () => {
    for (const testId of ['inbox-approve', 'inbox-reject']) {
      const low = await decideInInbox(l1, testId)
      const high = await decideInInbox(agentDiffWaiting, testId)
      expect(low.sent).toHaveLength(1)
      expect(high).toEqual(low)
    }
  })
})

describe('wording', () => {
  it('has EN and PL text for every level and reason code', () => {
    const keys = [...['L1', 'L2', 'L3'].flatMap((l) => [`blast.level.${l}`, `blast.levelHint.${l}`]), ...['read_only', 'contained', 'writes_in_scope', 'scope_violation', 'scope_undeclared', 'secret_assigned', 'environment_ref', 'permission_declared', 'permission_unknown', 'facts_missing', 'computation_failed'].map((c) => `blast.reason.${c}`)]
    for (const key of keys) for (const catalogue of [en, pl] as Record<string, string>[]) expect(catalogue[key], key).toBeTruthy()
  })

  it('[F3.9d-AC3] a panel given no blast radius says "not computed" in Polish too', () => {
    expect(renderToStaticMarkup(<I18nProvider locale="pl"><ApprovalBox runId="r" nodeRunId="n" prompt="" context={[]} /></I18nProvider>)).toContain(pl['blast.notComputed'])
  })
})
