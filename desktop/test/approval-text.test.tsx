// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act, type ReactElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApprovalBox } from '../src/approvalBox'
import { MAX_CONTEXT_FILES, approvalContext } from '../src/approvalContext'
import { I18nProvider } from '../src/i18n/context'
import type { Locale } from '../src/i18n'
import { en } from '../src/i18n/en'
import { pl } from '../src/i18n/pl'
import type { InboxItem } from '../src/inbox'
import { InboxDetail } from '../src/InboxDetail'
import { reduceAll } from '../src/reducer'
import { createBridge } from '../src/storybook/bridge'
import { agentDiffGraph, agentDiffUntrustedText, agentDiffWaiting, approvalsOf, summaryOf, untrustedFileCount } from '../src/storybook/fixtures'
import { Approvals } from '../src/views'
import { stepMarkup } from './inspectorHarness'

// What the approver reads (F2.10): hidden characters show as marks, line breaks
// stay, a value the engine cut says so, and every changed file can be listed,
// those outside the allowed paths first.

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

const RLO = '\u202e'
const MARK = '\\u202E'
const OUTSIDE = 'tools/deploy.sh'
const events = agentDiffUntrustedText
const pending = approvalsOf(events)
const item: InboxItem = { key: pending[0]!.node_run_id, kind: 'approval', group: 'waiting', runId: pending[0]!.run_id, graphId: 'g', at: '', approval: pending[0]! }
const bridge = () => createBridge({ runs: [{ summary: summaryOf(events, 'running'), events, graph: agentDiffGraph, yaml: '', ending: 'open' }], approvals: pending })
const noop = () => undefined
const views: [string, ReactElement][] = [
  ['Approvals', <Approvals onOpen={noop} />],
  ['Inbox', <InboxDetail item={item} age="" onOpenRun={noop} onDecided={noop} onSettled={noop} />],
]

describe('the changed files of the approval context', () => {
  it('[F2.10-AC4] keeps every file, those outside the allowed paths first', () => {
    const [u] = approvalContext(reduceAll(events), ['work'])
    expect(u!.files).toHaveLength(untrustedFileCount)
    expect(u!.files!.slice(0, 2)).toEqual(['outside.go', OUTSIDE])
    expect(u!.outside).toBe(2)
  })
})

describe('files of earlier attempts', () => {
  const [first, second] = agentDiffWaiting.filter((e) => e.type === 'attempt_started').map((e) => e.attempt_id)
  /** Attempt 1 writes outside the allowed paths, attempt 2 is clean. */
  const outsideThenClean = agentDiffWaiting.map((e) =>
    e.type === 'node_evidence' && e.attempt_id === second ? { ...e, payload: { ...e.payload, changed_files: [{ path: 'src/a.go' }] } } : e,
  )
  const firstUnobserved = outsideThenClean.filter((e) => !(e.type === 'node_evidence' && e.attempt_id === first))

  it('[F2.10-AC4] leads with and labels a file only an earlier attempt wrote outside the allowed paths', () => {
    const [u] = approvalContext(reduceAll(outsideThenClean), ['work'])
    expect(u).toMatchObject({ files: ['outside.go', 'src/a.go'], outside: 1, incomplete: false })
    const html = stepMarkup(reduceAll(outsideThenClean), agentDiffGraph, 'approve')
    expect(html).toMatch(new RegExp(`data-testid="context-file">outside.go <span[^>]*>${en['approval.context.outside']}<`))
    expect(html).not.toContain(en['approval.context.incomplete'])
  })

  it.each([
    ['en', en],
    ['pl', pl],
  ] as const)('[F2.10-AC4] says the list may be incomplete when an attempt was not observed (%s)', (locale, text) => {
    const [u] = approvalContext(reduceAll(firstUnobserved), ['work'])
    expect(u).toMatchObject({ files: ['outside.go', 'src/a.go'], outside: 1, incomplete: true })
    expect(stepMarkup(reduceAll(firstUnobserved), agentDiffGraph, 'approve', locale)).toContain(text['approval.context.incomplete'])
  })
})

describe('a scope check that recorded only some of the paths outside', () => {
  const limited = events.map((e) => {
    if (e.type !== 'gate_check' || e.payload.kind !== 'changed_files_scope') return e
    const evidence = [...(e.payload.evidence as unknown[]), { kind: 'changed_files_scope', source: 'git', omitted: 5, reference: { kind: 'diff', state: 'unavailable', reason: 'paths_exceed_evidence_limit' } }]
    return { ...e, payload: { ...e.payload, evidence } }
  }) as typeof events

  it.each([
    ['en', en],
    ['pl', pl],
  ] as const)('[F2.10-AC4] says that some files have no label (%s)', (locale, text) => {
    expect(approvalContext(reduceAll(limited), ['work'])[0]).toMatchObject({ outside: 2, unlabelled: true })
    expect(stepMarkup(reduceAll(limited), agentDiffGraph, 'approve', locale)).toContain(text['approval.context.unlabelled'])
    expect(stepMarkup(reduceAll(events), agentDiffGraph, 'approve', locale)).not.toContain(text['approval.context.unlabelled'])
  })

  it('[F2.10-AC4] says so in the Inbox', async () => {
    window.agentplane = createBridge({ runs: [{ summary: summaryOf(limited, 'running'), events: limited, graph: agentDiffGraph, yaml: '', ending: 'open' }], approvals: pending })
    const host = document.createElement('div')
    const root = createRoot(host)
    await act(async () => root.render(<I18nProvider locale="en">{views[1]![1]}</I18nProvider>))
    await vi.waitFor(async () => {
      await act(async () => {})
      expect(host.querySelector('[data-testid="context-files-unlabelled"]')?.textContent).toBe(en['approval.context.unlabelled'])
    })
    act(() => root.unmount())
  })
})

describe('the approval panel of the run inspector', () => {
  const panel = (locale: Locale) => stepMarkup(reduceAll(events), agentDiffGraph, 'approve', locale)

  it.each([
    ['en', en],
    ['pl', pl],
  ] as const)('[F2.10-AC4] marks hidden characters and a cut value (%s)', (locale, text) => {
    const html = panel(locale)
    expect(html).not.toContain(RLO)
    expect(html).toContain(`>${MARK}</span>`)
    expect(html).toContain(text['approval.context.cut'])
    expect(html).toContain(text['approval.context.outside'])
    expect(html).toContain('second line')
  })

  it('[F2.10-AC4] says nothing about cutting a whole value', () => {
    const html = renderToStaticMarkup(
      <I18nProvider locale="en">
        <ApprovalBox runId="r" nodeRunId="n" prompt="p" context={[{ name: 'a', value: 'b' }]} />
      </I18nProvider>,
    )
    expect(html).not.toContain('context-cut')
  })

  it('[F2.10-AC4] keeps line breaks of untrusted text visible', () => {
    const css = readFileSync(join(__dirname, '..', 'src', 'styles.css'), 'utf8')
    const rule = css.split('\n').find((l) => l.endsWith('{white-space:pre-wrap}') && l.startsWith('.approval>p'))
    for (const selector of ['.approval .kv dd', '.approval-context li', '.inbox-item h2', '.inbox-line-value']) expect(rule).toContain(selector)
  })
})

describe.each(views)('the %s screen', (_name, view) => {
  let host: HTMLDivElement
  let root: Root
  beforeEach(() => {
    window.agentplane = bridge()
    host = document.createElement('div')
    root = createRoot(host)
  })
  afterEach(() => act(() => root.unmount()))

  async function open(locale: Locale) {
    await act(async () => {
      root.render(<I18nProvider locale={locale}>{view}</I18nProvider>)
    })
    await vi.waitFor(async () => {
      await act(async () => {})
      expect(host.querySelector('[data-testid="context-cut"]')).not.toBeNull()
    })
  }

  it.each([
    ['en', en],
    ['pl', pl],
  ] as const)('[F2.10-AC4] marks hidden characters and a cut value (%s)', async (locale, text) => {
    await open(locale)
    expect(host.textContent).toContain(MARK)
    expect(host.innerHTML).not.toContain(RLO)
    expect(host.querySelector('[data-testid="context-cut"]')?.textContent).toBe(text['approval.context.cut'])
  })
})

describe('the Inbox file list', () => {
  let host: HTMLDivElement
  let root: Root
  beforeEach(() => {
    window.agentplane = bridge()
    host = document.createElement('div')
    root = createRoot(host)
  })
  afterEach(() => act(() => root.unmount()))

  it('[F2.10-AC4] expands to every changed file and back', async () => {
    await act(async () => {
      root.render(<I18nProvider locale="en">{views[1]![1]}</I18nProvider>)
    })
    await vi.waitFor(async () => {
      await act(async () => {})
      expect(host.querySelector('[data-testid="context-files-toggle"]')).not.toBeNull()
    })
    const listed = () => [...host.querySelectorAll('[data-testid="context-file"]')].map((e) => e.textContent!)
    const toggle = () => host.querySelector<HTMLButtonElement>('[data-testid="context-files-toggle"]')!
    expect(listed()).toHaveLength(MAX_CONTEXT_FILES)
    expect(listed()[1]).toContain(OUTSIDE)
    await act(async () => toggle().click())
    expect(listed()).toHaveLength(untrustedFileCount)
    expect(toggle().getAttribute('aria-expanded')).toBe('true')
    await act(async () => toggle().click())
    expect(listed()).toHaveLength(MAX_CONTEXT_FILES)
  })
})
