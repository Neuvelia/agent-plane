// @vitest-environment jsdom
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { expect, it } from 'vitest'
import { InboxDetail } from '../src/InboxDetail'
import { en } from '../src/i18n/en'
import { createBridge } from '../src/storybook/bridge'
import { fixIssueFailed, fixIssueGraph, summaryOf } from '../src/storybook/fixtures'

globalThis.IS_REACT_ACT_ENVIRONMENT = true

// F1.4b: the Inbox does not call a check that could not run an exhausted budget.

const broken = fixIssueFailed.map((e) => (e.type === 'node_finished' && e.node_id === 'implement' ? { ...e, payload: { ...e.payload, failure_kind: 'check_broken' } } : e))

it.each([
  ['an exhausted budget', fixIssueFailed, en['inbox.lede.attemptsUsed'].replace('{used}', '3').replace('{max}', '3')],
  ['[F1.4b-AC10] a check that could not run', broken, en['inbox.lede.nodeFailed'].replace('{node}', 'implement')],
])('the Inbox explains %s', async (_name, events, lede) => {
  const runId = events[0]!.run_id
  window.tarmind = createBridge({ runs: [{ summary: summaryOf(events, 'failed'), graph: fixIssueGraph, yaml: '', events, ending: 'end' }] })
  const host = document.createElement('div')
  document.body.append(host)
  const root = createRoot(host)
  const noop = () => undefined
  await act(async () => {
    root.render(<InboxDetail item={{ key: runId, kind: 'failed', group: 'stopped', runId, graphId: events[0]!.graph_id, at: '' }} age="" onOpenRun={noop} onDecided={noop} onSettled={noop} />)
  })
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
  expect(host.textContent).toContain(lede)
  act(() => root.unmount())
  host.remove()
})
