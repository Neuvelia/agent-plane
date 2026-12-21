// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import cancelledEvents from './fixtures/cancelled.json'
import { InboxDetail } from '../src/InboxDetail'
import { RunInspector } from '../src/inspector/RunInspector'
import { I18nProvider } from '../src/i18n/context'
import type { Locale } from '../src/i18n'
import { initialRun, reduceAll } from '../src/reducer'
import { cancelControl, cancelOutcome, type CancelOutcome } from '../src/cancelModel'
import { createBridge, type CancelStory } from '../src/storybook/bridge'
import { summaryOf } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'

// ADR-0079 task 3: the desktop Cancel action over POST /runs/{id}/cancel. The
// events are a real recording (fixtures/cancelled.yaml): a Shell step cancelled
// through the route, cancel_requested{run, user_cancel, api} then run_finished
// cancelled/user_cancel. The route's answers are the ADR-0079 response table.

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

const recorded = cancelledEvents as unknown as ApEvent[]
const runId = recorded[0]!.run_id
const at = (type: string) => recorded.findIndex((e) => e.type === type)
/** Up to the long step's start: the run is running and nothing asked it to stop. */
const running = recorded.slice(0, at('cancel_requested'))
/** cancel_requested onward: what the engine appends once the request is on disk. */
const afterCancel = recorded.slice(at('cancel_requested'))
/** Up to and including cancel_requested: the log a refresh reads while the run is stopping. */
const stopping = recorded.slice(0, at('cancel_requested') + 1)
const graph: GraphSummary = { nodes: [{ id: 'quick', type: 'shell' }, { id: 'long', type: 'shell' }], edges: [{ from: 'quick', to: 'long' }] }

let root: Root
let host: HTMLDivElement
let sent: { method: string; path: string; body: unknown; args: number }[]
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

/** The story bridge with every cancel request counted, as main's ap:request would receive it. */
function bridge(events: ApEvent[], cancel?: CancelStory) {
  const b = createBridge({ runs: [{ summary: summaryOf(events, 'running'), graph, yaml: '', events, ending: 'open', cancel }] })
  const request = b.request
  b.request = ((...args: Parameters<typeof request>) => {
    if (args[1].endsWith('/cancel')) sent.push({ method: args[0], path: args[1], body: args[2], args: args.length })
    return request(...args)
  }) as typeof request
  return b
}

async function settle() {
  // The stream coalesces events for a few milliseconds before rendering them.
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
}

async function inspector(events: ApEvent[], cancel?: CancelStory, locale?: Locale) {
  window.agentplane = bridge(events, cancel)
  await act(async () => {
    root.render(
      <I18nProvider locale={locale}>
        <RunInspector runId={runId} onBack={() => undefined} />
      </I18nProvider>,
    )
  })
  await settle()
}
const q = (sel: string) => host.querySelector<HTMLElement>(sel)
const click = async (sel: string) => {
  await act(async () => {
    q(sel)!.click()
  })
}
const state = () => q('[data-testid="run-cancel"]')?.dataset.state
const status = () => q('[data-testid="run-status"]')!.dataset.runStatus

async function stopFromBar() {
  await click('[data-testid="run-stop"]')
  expect(state()).toBe('confirm')
  await click('[data-testid="run-stop-confirm"]')
  await settle()
}

const err = (code: string, extra: object = {}) => ({ error: { code, message: `any text ${code}` }, ...extra })

describe('the engine answer to a cancel, by status and error.code (ADR-0079 decision 2)', () => {
  it('[F2.14-AC10] maps every row of the response table to its own outcome', () => {
    const cases: [number, unknown, CancelOutcome][] = [
      [202, { cancel: { run_id: 'r', reason: 'user_cancel', already_requested: false } }, { kind: 'requested', reason: 'user_cancel', alreadyRequested: false }],
      [202, { cancel: { run_id: 'r', reason: 'run_timeout', already_requested: true } }, { kind: 'requested', reason: 'run_timeout', alreadyRequested: true }],
      [409, err('run_finished', { run: { id: 'r', status: 'succeeded', reason: '' } }), { kind: 'finished', status: 'succeeded', reason: '' }],
      [409, err('run_not_active', { run: { id: 'r', status: 'interrupted' } }), { kind: 'not_active', status: 'interrupted' }],
      [404, err('not_found'), { kind: 'not_found' }],
      [422, err('unsupported_schema'), { kind: 'unsupported' }],
      [500, err('cancel_not_recorded'), { kind: 'not_recorded' }],
      [400, err('bad_request'), { kind: 'refused', code: 'bad_request' }],
      [500, err('internal'), { kind: 'refused', code: 'internal' }],
      [401, err('unauthorized'), { kind: 'refused', code: 'unauthorized' }],
      // An older engine without the route answers the router's plain 404.
      [404, null, { kind: 'refused', code: 'http_404' }],
    ]
    for (const [code, body, want] of cases) expect(cancelOutcome(code, body), `${code} ${JSON.stringify(body)}`).toEqual(want)
  })

  it('[F2.14-AC10] never reads the message: the code decides, and a code under another status is not trusted', () => {
    expect(cancelOutcome(409, { error: { code: 'run_finished', message: 'cancel_not_recorded run_not_active' }, run: { status: 'failed', reason: 'x' } })).toEqual({ kind: 'finished', status: 'failed', reason: 'x' })
    expect(cancelOutcome(500, { error: { message: 'cancel_not_recorded' } })).toEqual({ kind: 'refused', code: 'http_500' })
    expect(cancelOutcome(200, err('run_finished'))).toEqual({ kind: 'refused', code: 'run_finished' })
    expect(cancelOutcome(202, { cancel: { reason: 'user_cancel' } })).toEqual({ kind: 'refused', code: 'http_202' })
  })
})

describe('the Cancel control is derived from the run events and the view phase', () => {
  const live = reduceAll(running)
  it('[F2.14-AC10] offers Stop only on a running run, and shows a recorded request as pending whatever the phase', () => {
    expect(cancelControl(live, { kind: 'idle' })).toEqual({ kind: 'offer' })
    expect(cancelControl(reduceAll(recorded), { kind: 'idle' })).toEqual({ kind: 'hidden' })
    expect(cancelControl(initialRun(), { kind: 'idle' })).toEqual({ kind: 'offer' })
    const fromLog = reduceAll(stopping)
    for (const phase of [{ kind: 'idle' }, { kind: 'confirming' }, { kind: 'answered', outcome: { kind: 'not_recorded' } }] as const) {
      expect(cancelControl(fromLog, phase)).toEqual({ kind: 'pending', reason: 'user_cancel' })
    }
  })

  it('[F2.14-AC10] keeps a 202 as "requested" only; a retryable answer offers Stop again, the others block it', () => {
    expect(cancelControl(live, { kind: 'answered', outcome: { kind: 'requested', reason: 'user_cancel', alreadyRequested: false } })).toEqual({ kind: 'pending', reason: 'user_cancel' })
    for (const outcome of [{ kind: 'not_recorded' }, { kind: 'unreachable' }, { kind: 'refused', code: 'bad_request' }] as CancelOutcome[]) {
      expect(cancelControl(live, { kind: 'answered', outcome })).toEqual({ kind: 'offer', problem: outcome })
    }
    for (const outcome of [{ kind: 'finished', status: 'succeeded', reason: '' }, { kind: 'not_active', status: 'interrupted' }, { kind: 'not_found' }, { kind: 'unsupported' }] as CancelOutcome[]) {
      expect(cancelControl(live, { kind: 'answered', outcome })).toEqual({ kind: 'blocked', outcome })
    }
  })

  it('[F2.14-AC10] reduces the first run-scoped cancel_requested and the reason run_finished recorded', () => {
    const nodeScoped: ApEvent = { ...afterCancel[0]!, sequence: 100, payload: { scope: 'node', reason: 'node_timeout', source: 'deadline' } }
    const repeat: ApEvent = { ...afterCancel[0]!, sequence: 101, payload: { scope: 'run', reason: 'interrupt', source: 'signal' } }
    const view = reduceAll([...running, nodeScoped, afterCancel[0]!, repeat].map((e, i) => ({ ...e, sequence: i + 1 })))
    expect(view.cancelRequested).toEqual({ reason: 'user_cancel', source: 'api' })
    expect(view.status).toBe('running')
    const done = reduceAll(recorded)
    expect([done.status, done.finishReason]).toEqual(['cancelled', 'user_cancel'])
  })
})

describe('Stop run in the run inspector (ADR-0079 decision 6)', () => {
  it('[F2.14-AC10] asks once, sends one request without a body and shows it pending until the events end the run', async () => {
    await inspector(running, { after: [] })
    expect(status()).toBe('running')
    // Keep running steps back without sending anything.
    await click('[data-testid="run-stop"]')
    await click('[data-testid="run-stop-keep"]')
    expect([state(), sent.length]).toEqual(['offer', 0])
    await click('[data-testid="run-stop"]')
    // Two clicks on the confirmation (a double click) send one request.
    await act(async () => {
      q('[data-testid="run-stop-confirm"]')!.click()
      q('[data-testid="run-stop-confirm"]')?.click()
    })
    await settle()
    expect(sent).toEqual([{ method: 'POST', path: `/runs/${runId}/cancel`, body: undefined, args: 2 }])
    // The engine accepted; its events have not arrived: requested, never cancelled.
    expect(state()).toBe('pending')
    expect(q('[data-testid="run-stop-pending"]')!.hasAttribute('disabled')).toBe(true)
    expect(q('[data-testid="run-cancel-status"]')!.textContent).toBe('Stop requested (user_cancel). The run ends when the engine has stopped its steps.')
    expect(status()).toBe('running')
    expect(q('[data-testid="run-stop"]')).toBeNull()
  })

  it('[F2.14-AC10] moves focus to the confirmation and back to Stop on Escape, sending nothing', async () => {
    await inspector(running)
    await click('[data-testid="run-stop"]')
    expect(document.activeElement).toBe(q('[data-testid="run-stop-confirm"]'))
    await act(async () => {
      q('[data-testid="run-stop-confirm"]')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    })
    expect(state()).toBe('offer')
    expect(document.activeElement).toBe(q('[data-testid="run-stop"]'))
    expect(sent).toEqual([])
  })

  it('[F2.14-AC10] ends cancelled with reason user_cancel only when run_finished arrives on the stream', async () => {
    await inspector(running, { after: afterCancel })
    await stopFromBar()
    expect(status()).toBe('cancelled')
    expect(q('[data-testid="run-status"]')!.textContent).toBe('The run was cancelled')
    expect(q('[data-testid="ri-why-code"]')!.textContent).toBe('user_cancel')
    expect(q('[data-testid="run-cancel"]')).toBeNull()
    expect(q('[data-testid="ri-step-long"]')!.dataset.status).toBe('cancelled')
  })

  it('[F2.14-AC10] after a refresh reads the recorded request from the log: stopping, nothing to send', async () => {
    await inspector(stopping)
    expect(status()).toBe('running')
    expect(q('[data-testid="run-status"]')!.textContent).toBe('Stopping: the run was asked to stop')
    expect(q('[data-testid="ri-why-code"]')!.textContent).toBe('user_cancel')
    expect(state()).toBe('pending')
    expect(q('[data-testid="run-stop"]')).toBeNull()
    expect(sent).toEqual([])
  })

  it('[F2.14-AC10] keeps a request in flight as sending, with no second request', async () => {
    await inspector(running, { hang: true })
    await stopFromBar()
    expect(state()).toBe('sending')
    expect(q('[data-testid="run-stop-pending"]')!.hasAttribute('disabled')).toBe(true)
    expect(sent.length).toBe(1)
  })

  const answers: [string, CancelStory, string, string][] = [
    ['finished', { status: 409, body: err('run_finished', { run: { id: runId, status: 'succeeded', reason: '' } }) }, 'blocked', 'The run had already finished (succeeded, -), so nothing was stopped.'],
    ['not_active', { status: 409, body: err('run_not_active', { run: { id: runId, status: 'interrupted' } }) }, 'blocked', 'This engine does not run this run (interrupted), so it cannot stop it.'],
    ['not_found', { status: 404, body: err('not_found') }, 'blocked', 'The engine does not know this run.'],
    ['unsupported', { status: 422, body: err('unsupported_schema') }, 'blocked', 'A newer version of the engine wrote this run, so this one cannot stop it.'],
    ['not_recorded', { status: 500, body: err('cancel_not_recorded') }, 'offer', 'The engine could not record the stop request, so the run was not stopped. Try again.'],
    ['refused', { status: 400, body: err('bad_request') }, 'offer', 'The engine refused the stop request (bad_request).'],
  ]
  for (const [kind, story, want, text] of answers) {
    it(`[F2.14-AC10] renders ${kind} as its own message and leaves the run status to the events`, async () => {
      await inspector(running, story)
      await stopFromBar()
      expect(state()).toBe(want)
      expect(q('[data-testid="run-cancel-problem"]')!.dataset.outcome).toBe(kind)
      expect(q('[data-testid="run-cancel-problem"]')!.textContent).toBe(text)
      expect(status()).toBe('running')
      expect(q('[data-testid="run-stop"]') !== null).toBe(want === 'offer')
    })
  }

  it('[F2.14-AC10] says when the engine cannot be reached, and lets the person try again', async () => {
    await inspector(running, undefined, 'pl')
    // The sidecar is gone after the run was shown: the bridge rejects.
    window.agentplane.request = (() => Promise.reject(new Error('the agentplane sidecar is not running'))) as typeof window.agentplane.request
    await stopFromBar()
    expect(q('[data-testid="run-cancel-problem"]')!.dataset.outcome).toBe('unreachable')
    expect(q('[data-testid="run-cancel-problem"]')!.textContent).toBe('Nie udało się połączyć z silnikiem, więc uruchomienie nie zostało zatrzymane. Spróbuj ponownie.')
    expect(q('[data-testid="run-stop"]')!.textContent).toBe('Zatrzymaj…')
    // Focus is back on Stop run…, not lost with the replaced confirmation.
    expect(document.activeElement).toBe(q('[data-testid="run-stop"]'))
  })
})

describe('Cancel in the Inbox (ADR-0079 decision 6)', () => {
  it('[F2.14-AC10] offers Stop on a running item and shows the cancelled run from its events', async () => {
    window.agentplane = bridge(running, { after: afterCancel })
    const item = { key: runId, kind: 'running' as const, group: 'running' as const, runId, graphId: 'cancel-demo', at: running[0]!.timestamp }
    await act(async () => {
      root.render(
        <I18nProvider>
          <InboxDetail item={item} age="" onOpenRun={() => undefined} onDecided={() => undefined} onSettled={() => undefined} />
        </I18nProvider>,
      )
    })
    await settle()
    expect(q('[data-testid="run-stop"]')!.className).toBe('ib-btn bad')
    await stopFromBar()
    expect(sent.length).toBe(1)
    // run_finished arrived: the run is no longer running, so the control is gone.
    expect(q('[data-testid="run-cancel"]')).toBeNull()
  })
})
