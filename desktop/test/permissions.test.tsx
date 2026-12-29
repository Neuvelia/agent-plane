// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import permissionsOpen from './fixtures/graph-open-permissions.json'
import permissionsValidate from './fixtures/graph-validate-permissions.json'
import audit from './fixtures/permissions-audit.json'
import enforce from './fixtures/permissions-enforce.json'
import quiet from './fixtures/permissions-quiet.json'
import { NewRun } from '../src/NewRun'
import { permissionsOutcome, type PermissionsReady } from '../src/permissionsModel'
import { heldWord, permissionName, sourceWord, stateWord } from '../src/permissionsText'
import { PermissionsPanel, PermissionsSection } from '../src/permissionsView'
import { createBridge, type GraphStory } from '../src/storybook/bridge'
import { PERMISSIONS_DELAY_MS } from '../src/usePermissions'
import type { OpenResponse, ValidateResponse } from '../src/editor/types'

// F3.9c (ADR-0039): the Permissions section and the panel before a run, over answers recorded
// from the real route (desktop/scripts/record-graph-fixtures.cjs, AP_RECORD=permissions).

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const ready = (body: unknown): PermissionsReady => {
  const outcome = permissionsOutcome(200, body)
  if (outcome.kind !== 'ready') throw new Error(outcome.kind)
  return outcome
}

let host: HTMLDivElement
let root: Root
beforeEach(() => {
  vi.useFakeTimers()
  host = document.body.appendChild(document.createElement('div'))
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
  vi.useRealTimers()
})

const settle = (ms = PERMISSIONS_DELAY_MS) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const said = (id: string) => q(id)?.textContent ?? ''

function engine(permissions?: GraphStory['permissions']) {
  window.agentplane = createBridge({ runs: [], graph: { opened: permissionsOpen as unknown as OpenResponse, ...(permissions ? { permissions } : {}) }, validate: permissionsValidate as unknown as ValidateResponse })
}
/** Every request for permissions waits until the test answers it. */
function held() {
  const asked: { text: string; answer: (body: unknown, status?: number) => Promise<void> }[] = []
  engine()
  const inner = window.agentplane.request
  window.agentplane.request = (<T,>(method: 'GET' | 'POST' | 'PUT', path: string, body?: unknown) => {
    if (path !== '/graphs/permissions') return inner<T>(method, path, body)
    return new Promise<{ status: number; body: T }>((resolve) => {
      asked.push({ text: (body as { text: string }).text, answer: (b, status = 200) => act(async () => resolve({ status, body: b as T })) })
    })
  }) as typeof inner
  return asked
}
const show = (text: string, node = 'build') => act(async () => root.render(<PermissionsSection text={text} nodeId={node} />))

describe('[F3.9c-AC2] the answer as received', () => {
  it('reads a missing route as unsupported, an invalid graph as invalid and anything else unread as failed', () => {
    expect(permissionsOutcome(404, null).kind).toBe('unsupported')
    expect(permissionsOutcome(405, null).kind).toBe('unsupported')
    expect(permissionsOutcome(200, { status: 'invalid', diagnostics: [] }).kind).toBe('invalid')
    expect(permissionsOutcome(500, {}).kind).toBe('failed')
    expect(permissionsOutcome(200, { status: 'valid' }).kind).toBe('failed')
  })

  it('shows an unknown state, source and permission as received', () => {
    for (const word of [stateWord, sourceWord, permissionName]) {
      expect(word('quarantined')).toEqual({ raw: 'quarantined' })
      expect(word('toString')).toEqual({ raw: 'toString' })
    }
  })

  it('[F3.9-AC2] never words an audit-mode permission as enforced, even if it says applied', () => {
    const permission = { name: 'network', request: 'requested', value: ['off'], state: 'prevented', applied: true }
    expect(heldWord(permission, 'audit')).toEqual({ key: 'permissions.held.audit' })
    expect(heldWord(permission, 'enforce')).toEqual({ key: 'permissions.held.enforced' })
  })
})

describe('[F3.9-AC2] the inspector section', () => {
  it('shows request, source, state and secret names of a step', async () => {
    engine(() => audit)
    await show('t')
    await settle()
    expect(said('permission-paths_write')).toContain('Only bin/')
    expect(said('permission-paths_write')).toContain('From: this step')
    expect(said('permission-network')).toContain('From: the graph default')
    expect(said('permission-network')).toContain('Not enforced (audit mode)')
    expect(said('permission-secrets')).toContain('token')
    expect(q('section-permissions')!.textContent).not.toMatch(/Enforced|applied/)
  })

  it('shows the engine state that cannot be enforced, with the blocker of that step', async () => {
    engine(() => enforce)
    await show('t')
    await settle()
    expect(said('permission-paths_write')).toContain('On this computer: cannot be enforced')
    expect(said('permission-shell')).toContain('Enforced for this run')
    expect(said('permission-blocker')).toContain('paths_write is unenforceable')
  })

  it('says that a Human step has no configurable permissions', async () => {
    engine(() => audit)
    await show('t', 'review')
    await settle()
    expect(said('section-permissions')).toContain('no configurable permissions')
  })

  it('[F3.9c-AC2] is not there at all on an engine without the route', async () => {
    engine()
    await show('t')
    await settle()
    expect(host.innerHTML).toBe('')
  })

  it('waits for a pause, never shows an older answer over a newer one and keeps no state of other text', async () => {
    const asked = held()
    await show('one')
    await settle(PERMISSIONS_DELAY_MS - 1)
    expect(asked).toHaveLength(0)
    await settle(1)
    await asked[0]!.answer(audit)
    expect(said('permission-network')).toContain('audit mode')

    await show('two')
    expect(q('permission-network')).toBeNull()
    expect(said('permissions-unread')).toContain('Reading')
    await settle()
    await show('three')
    await settle()
    expect(asked.map((a) => a.text)).toEqual(['one', 'two', 'three'])
    await asked[2]!.answer({ status: 'invalid', diagnostics: [] })
    await asked[1]!.answer(enforce)
    expect(q('permission-network')).toBeNull()
    expect(said('permissions-unread')).toContain('once the graph is valid')
  })
})

describe('[F3.9-AC2] the panel before a run', () => {
  const panel = (body: unknown) => act(async () => root.render(<PermissionsPanel view={ready(body)} />))

  it('lists every step, the secret names and the blockers the engine predicts', async () => {
    await panel(enforce)
    for (const node of ['build', 'notes', 'review']) expect(q(`permissions-step-${node}`), node).not.toBeNull()
    expect(said('permissions-summary')).toContain('2 steps declare permissions or hold secrets.')
    expect(said('permission-blockers')).toContain('secret "token" is not delivered')
    expect(host.querySelector('details')!.open).toBe(true)
  })

  it('stays calm when nothing is declared: one sentence, details closed', async () => {
    await panel(quiet)
    expect(said('permissions-summary')).toBe('This graph declares no permissions and assigns no secrets.')
    expect(host.querySelector('details')!.open).toBe(false)
    expect(host.querySelector('[role="alert"]')).toBeNull()
  })

  it('renders graph text with its hidden characters marked, as text', async () => {
    const body = structuredClone(audit)
    body.report.nodes[0]!.permissions[0]!.value = ['<b>x</b>‮']
    await panel(body)
    expect(host.querySelector('b')).toBeNull()
    expect(said('permission-paths_write')).toContain('<b>x</b>\\u202E')
  })

  it('is on New run for the chosen graph, and Run stays enabled despite blockers', async () => {
    const texts: string[] = []
    engine((text) => (texts.push(text), enforce))
    await act(async () => root.render(<NewRun onStarted={() => undefined} />))
    await act(async () => q('choose')!.click())
    await settle()
    expect(texts).toEqual([permissionsOpen.text])
    expect(q('permission-blockers')).not.toBeNull()
    expect(q('run')!.hasAttribute('disabled')).toBe(false)
  })
})
