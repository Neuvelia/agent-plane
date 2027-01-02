// @vitest-environment jsdom
import { act, type ReactElement } from 'react'
import { createRoot } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import audit from './fixtures/permissions-audit.json'
import { AttemptCompare } from '../src/AttemptCompare'
import { en } from '../src/i18n/en'
import { InboxDetail } from '../src/InboxDetail'
import { RunOverview } from '../src/inspector/Overview'
import { permissionsOutcome, type PermissionsReady } from '../src/permissionsModel'
import { PermissionsPanel } from '../src/permissionsView'
import { reduceAll, type CheckView } from '../src/reducer'
import { unfinishedSearch } from '../src/secretSearch'
import { createBridge } from '../src/storybook/bridge'
import { approvalsOf, demoApprove, demoGraph, secretsNotSearched, secretsSearchedInPart, summaryOf, withSecretSearch } from '../src/storybook/fixtures'
import type { ApEvent } from '../src/types'
import { stepMarkup } from './inspectorHarness'

// ADR-0029, "secrets on Windows", S5: the verdict of a secret search that was not done, or was
// done in part, is green in the event. No view shows that verdict or a success mark for it.

globalThis.IS_REACT_ACT_ENVIRONMENT = true
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver

const NOT_DONE = 'Not searched for secrets'
const PARTIAL = 'Searched in part'
const clean = withSecretSearch(demoApprove, 'no_secret_in_changed_files', 'x')
const untilApproval = (events: ApEvent[]) => events.slice(0, events.findIndex((e) => e.type === 'approval_requested') + 1)
const searches: [string, ApEvent[], string][] = [
  ['secret_scan_unobserved', secretsNotSearched, NOT_DONE],
  ['secret_scan_incomplete', secretsSearchedInPart, PARTIAL],
]

function dom(node: ReactElement): HTMLElement {
  const host = document.createElement('div')
  host.innerHTML = renderToStaticMarkup(<>{node}</>)
  return host
}
const within = (host: HTMLElement, id: string) => [...host.querySelectorAll<HTMLElement>(`[data-testid="${id}"]`)]
/** What tells a success: the word and colour of a green verdict, or the check mark. */
const success = (el: HTMLElement) => /green/i.test(el.textContent ?? '') || /--ok\b|aria-label="Green"/.test(el.innerHTML)

async function inbox(events: ApEvent[]): Promise<HTMLElement> {
  const waiting = untilApproval(events)
  const pending = approvalsOf(waiting)
  const approval = pending[0]!
  window.tarmind = createBridge({ runs: [{ summary: summaryOf(waiting, 'running'), events: waiting, graph: demoGraph, yaml: '', ending: 'open' }], approvals: pending })
  const host = document.body.appendChild(document.createElement('div'))
  const root = createRoot(host)
  const noop = () => undefined
  await act(async () => root.render(<InboxDetail item={{ key: approval.node_run_id, kind: 'approval', group: 'waiting', runId: approval.run_id, graphId: 'g', at: '', approval }} age="" onOpenRun={noop} onDecided={noop} onSettled={noop} />))
  await act(async () => void (await new Promise((r) => setTimeout(r, 80))))
  const line = [...host.querySelectorAll<HTMLElement>('[data-testid="inbox-evidence"] li')].find((li) => li.textContent?.includes('fast'))!.cloneNode(true) as HTMLElement
  act(() => root.unmount())
  host.remove()
  return line
}

describe.each(searches)('[F3.8-AC12] a secret search recorded as %s', (reason, events, words) => {
  it('is named in the step detail', () => {
    const [card] = within(dom(<div dangerouslySetInnerHTML={{ __html: stepMarkup(reduceAll(events), demoGraph, 'fast') }} />), 'ri-check')
    expect(card!.textContent).toContain(words)
    expect(card!.textContent).toContain(reason)
    expect(success(card!)).toBe(false)
  })

  it('is named in the approval panel', () => {
    const [fast] = within(dom(<div dangerouslySetInnerHTML={{ __html: stepMarkup(reduceAll(untilApproval(events)), demoGraph, 'approve') }} />), 'approval-check')
    expect(fast!.textContent).toContain(words)
    expect(success(fast!)).toBe(false)
  })

  it('is named in the Inbox', async () => {
    const line = await inbox(events)
    expect(line.textContent).toContain(`${words} · ${reason}`)
    expect(success(line)).toBe(false)
  })

  it('is named in the event log of the overview', () => {
    const host = dom(<RunOverview run={reduceAll(events)} graph={demoGraph} yaml="" lost={false} focus={null} onOpenNode={() => undefined} />)
    const log = within(host, 'run-events')[0]!
    expect(log.textContent).toContain(`fast · ${words}`)
    expect(log.textContent).not.toContain('fast · green')
  })

  // The engine gives this check no attempt ID, so it is put on the attempts by hand: the table must not depend on that.
  it('is named in the verdicts of Attempt Compare', () => {
    const run = reduceAll(events)
    const node = run.nodes.flaky!
    const attempts = node.attempts.map((a) => ({ ...a, check: run.nodes.fast!.check! }))
    const host = dom(<AttemptCompare run={run} node={{ ...node, attempts }} kind="shell" from={attempts[0]!.id} to={attempts[1]!.id} onChange={() => undefined} />)
    const [row] = within(host, 'cmp-verdict')
    expect(row!.textContent!.split(words)).toHaveLength(3)
    expect(success(row!)).toBe(false)
  })
})

describe('every other check keeps its verdict', () => {
  it('a finished search is green with its mark', async () => {
    const [card] = within(dom(<div dangerouslySetInnerHTML={{ __html: stepMarkup(reduceAll(clean), demoGraph, 'fast') }} />), 'ri-check')
    expect(success(card!)).toBe(true)
    expect(success(await inbox(clean))).toBe(true)
  })

  it.each([
    ['a finding', { kind: 'secret_in_workspace', verdict: 'red', reason: 'secret_found_in_workspace' }],
    ['another kind of check', { kind: 'test_command', verdict: 'green', reason: 'secret_scan_unobserved' }],
    ['a reason named like an object member', { kind: 'secret_in_workspace', verdict: 'green', reason: 'toString' }],
  ])('%s', (_name, check: Pick<CheckView, 'kind' | 'verdict' | 'reason'>) => expect(unfinishedSearch(check)).toBeUndefined())
})

it('[F3.8-AC12] the permissions panel shows the warning of the engine before the run', () => {
  const host = dom(<PermissionsPanel view={permissionsOutcome(200, audit) as PermissionsReady} />)
  const [warning] = within(host, 'permission-warning')
  expect(warning!.textContent).toContain(en['permissions.warning'])
  expect(warning!.textContent).toContain('holds a secret and the files it changes cannot be searched for it')
  expect(host.querySelector('details')!.open).toBe(true)
})
