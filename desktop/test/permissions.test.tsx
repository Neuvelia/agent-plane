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
import { heldWord, permissionName, requestNote, requestWords, sourceWord, stateWord } from '../src/permissionsText'
import { PermissionsPanel, PermissionsSection } from '../src/permissionsView'
import { savedGraph, usePermissions } from '../src/usePermissions'
import { createBridge, type GraphStory } from '../src/storybook/bridge'
import { fromOpen, type DocState } from '../src/editor/doc'
import { SidePanel } from '../src/editor/SidePanel'
import type { Selection } from '../src/editor/selection'
import type { GraphDocument } from '../src/editor/useGraphDocument'
import type { ValuesPicker } from '../src/useRunValues'
import { en } from '../src/i18n/en'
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
  reread.mockClear()
  vi.useFakeTimers()
  host = document.body.appendChild(document.createElement('div'))
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
  vi.useRealTimers()
})

const settle = () => act(async () => void (await vi.advanceTimersByTimeAsync(0)))
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const said = (id: string) => q(id)?.textContent ?? ''
const click = (id: string) => act(async () => q(id)!.click())

const saved = (patch: Partial<DocState> = {}): DocState => ({ ...fromOpen('g1', permissionsOpen as unknown as OpenResponse), ...patch })
/** A recorded answer as it would be given for another version of the file. */
const about = (body: object, hash: string) => ({ ...body, hash })

function engine(permissions?: GraphStory['permissions']) {
  const bridge = createBridge({ runs: [], graph: { opened: permissionsOpen as unknown as OpenResponse, ...(permissions ? { permissions } : {}) }, validate: permissionsValidate as unknown as ValidateResponse, repositories: { items: [{ id: 'r1', label: 'repo', status: 'ready', path: '/work/repo' }] } })
  const states: ((state: 'running') => void)[] = []
  window.tarmind = { ...bridge, onEngineState: (on) => (states.push(on as (state: 'running') => void), () => undefined) }
  return { restarted: () => act(async () => states.forEach((on) => on('running'))) }
}
/** Every request for permissions waits until the test answers it. */
function held() {
  const asked: { grant: string; answer: (body: unknown, status?: number) => Promise<void> }[] = []
  const { restarted } = engine()
  const inner = window.tarmind.request
  window.tarmind.request = (<T,>(method: 'GET' | 'POST' | 'PUT', path: string, body?: unknown) => {
    if (path !== '/graphs/permissions') return inner<T>(method, path, body)
    return new Promise<{ status: number; body: T }>((resolve) => {
      asked.push({ grant: (body as { grant: string }).grant, answer: (b, status = 200) => act(async () => resolve({ status, body: b as T })) })
    })
  }) as typeof inner
  return { asked, restarted }
}
const reread = vi.fn()
/** The section over the hook, as SidePanel puts them together. */
function Section({ doc, node }: { doc: DocState; node: string }) {
  return <PermissionsSection doc={doc} nodeId={node} permissions={usePermissions(savedGraph(doc, true), reread)} />
}
const show = (doc: DocState = saved(), node = 'build') => act(async () => root.render(<Section doc={doc} node={node} />))
/** The editor's side panel with a selection. */
const select = (selection: Selection, doc: DocState = saved()) =>
  act(async () => root.render(<SidePanel g={{ reload: reread } as unknown as GraphDocument} doc={doc} selection={{ selection, select: () => undefined }} picker={{} as ValuesPicker} focusReq={null} readOnly={false} runInputs="" onRunInputs={() => undefined} />))
const step = (id: string): Selection => ({ kind: 'node', id })

describe('[F3.9c-AC2] the answer as received', () => {
  it('reads a missing route as unsupported, an invalid graph as invalid and anything else unread as failed', () => {
    expect(permissionsOutcome(404, null).kind).toBe('unsupported')
    expect(permissionsOutcome(405, null).kind).toBe('unsupported')
    expect(permissionsOutcome(404, { error: { code: 'unknown_grant' } }).kind).toBe('failed')
    expect(permissionsOutcome(200, { status: 'invalid', diagnostics: [] }).kind).toBe('invalid')
    expect(permissionsOutcome(500, {}).kind).toBe('failed')
    expect(permissionsOutcome(200, { status: 'valid' }).kind).toBe('failed')
  })

  it('shows an unknown state, source and permission as received', () => {
    for (const word of [stateWord, sourceWord, (name: string) => permissionName(name, 'shell')]) {
      expect(word('quarantined')).toEqual({ raw: 'quarantined' })
      expect(word('toString')).toEqual({ raw: 'toString' })
    }
  })

  it('[F3.9-AC2] never words an audit-mode permission as enforced, even if it says applied', () => {
    const permission = { name: 'network', request: 'requested', value: ['off'], state: 'prevented', applied: true }
    expect(heldWord(permission, 'audit')).toEqual({ key: 'permissions.held.audit' })
    expect(heldWord(permission, 'enforce')).toEqual({ key: 'permissions.held.enforced' })
  })

  it('never words containment as enforcement, a step switched off as running, or a command limit as covering what it starts', () => {
    const contained = { name: 'paths_write', request: 'requested', value: ['src/'], state: 'contained', applied: true }
    expect(heldWord(contained, 'enforce')).toEqual({ key: 'permissions.held.contained' })
    for (const key of ['permissions.held.contained', 'permissions.state.contained'] as const) expect(en[key]).not.toMatch(/enforce|sandbox|prevent/i)
    expect(en['permissions.state.contained']).toContain('writing elsewhere is not blocked')
    const off = { name: 'shell', request: 'requested', value: ['off'], state: 'prevented', applied: true }
    expect(requestWords(off, 'enforce', 'shell').word).toEqual({ key: 'permissions.request.shellOff' })
    expect(requestWords(off, 'audit', 'shell').word).toEqual({ key: 'permissions.request.shellOffAudit' })
    expect(en['permissions.request.shellOff']).toBe('Off: this step cannot start its command')
  })

  it('[F3.9-AC15] says how far network: off reaches, only on a Shell step that is held to it', () => {
    const off = { name: 'network', request: 'requested', value: ['off'], state: 'prevented', applied: true }
    expect(requestNote(off, 'shell')).toEqual({ key: 'permissions.note.network' })
    expect(requestNote({ ...off, state: 'unenforceable' }, 'shell')).toBeNull()
    expect(requestNote(off, 'agent')).toBeNull()
    expect(requestNote({ ...off, request: 'unrestricted (declared)' }, 'shell')).toBeNull()
    expect(en['permissions.note.network']).toBe('A service reached through a socket file is not limited.')
  })

  it('says that a step cannot start its command only where the engine prevents it', () => {
    const off = { name: 'shell', request: 'requested', value: ['off'], state: 'unenforceable', applied: false }
    const plain = { key: 'permissions.request.off' }
    for (const mode of ['audit', 'enforce', 'other']) {
      expect(requestWords(off, mode, 'shell').word).toEqual(plain)
      expect(requestWords({ ...off, state: 'prevented' }, mode, 'agent').word).toEqual(plain)
    }
    expect(requestWords({ ...off, state: 'prevented' }, 'enforce', 'shell').word).toEqual(plain)
    expect(requestWords({ ...off, state: 'prevented' }, 'other', 'shell').word).toEqual(plain)
  })
})

describe('[F3.9-AC2] the inspector section', () => {
  it('shows request, source, state and secret names of a step', async () => {
    engine(() => audit)
    await show()
    await settle()
    expect(said('permission-paths_write')).toContain('Only bin/')
    expect(said('permission-paths_write')).toContain('From: this step')
    expect(said('permission-network')).toContain('From: the graph default')
    expect(said('permission-network')).toContain('Not enforced (audit mode)')
    expect(said('permission-commands')).toContain('The step’s own command')
    expect(said('permission-commands')).toContain('Programs that this command starts are not limited.')
    expect(said('permission-secrets')).toContain('token')
    expect(q('section-permissions')!.textContent).not.toMatch(/Enforced in enforce mode|applied/)
  })

  it('shows no source or state for an undeclared permission', async () => {
    engine(() => audit)
    await show()
    await settle()
    expect(said('permission-shell').trim()).toBe('Start any programNot declared, so not restricted')
  })

  it('shows the engine state that cannot be enforced, with the blocker of that step, message first', async () => {
    engine(() => enforce)
    await show()
    await settle()
    expect(said('permission-paths_write')).toContain('On this computer: cannot be enforced')
    expect(said('permission-commands')).toContain('Enforced in enforce mode')
    expect(said('permission-blocker')).toMatch(/permission paths_write cannot be enforced on this machine.*policy_unenforceable/)
    expect(said('permission-blocker')).not.toContain('node "build"')
  })

  it.each([['audit', audit, 'Not enforced (audit mode)'], ['enforce', enforce, 'Not enforced']])('says of an Agent step in %s mode only that its limits cannot be enforced', async (_mode, answer, heldText) => {
    engine(() => answer)
    await select(step('polish'))
    await settle()
    expect(said('permission-shell')).toBe(`Start any programOff From: this step · On this computer: cannot be enforced · ${heldText}`)
    expect(said('permission-commands')).toBe(`Run commandsOnly gitFrom: this step · On this computer: cannot be enforced · ${heldText}`)
  })

  it.each([['audit', audit, 'Off: in enforce mode this step could not start its command'], ['enforce', enforce, 'Off: this step cannot start its command']])('says of a Shell step switched off in %s mode what the launcher does', async (_mode, answer, text) => {
    engine(() => answer)
    await select(step('notes'))
    await settle()
    expect(said('permission-shell')).toContain(text)
  })

  it('asks once for an unchanged file, whichever steps are selected', async () => {
    const { asked } = held()
    await select(null)
    expect(asked).toHaveLength(0) // the graph itself shows no permissions
    await select(step('build'))
    await asked[0]!.answer(audit)
    for (const id of ['notes', 'polish', 'review']) {
      await select(step(id))
      expect(q('permissions-unread'), id).toBeNull()
      expect(q('section-permissions'), id).not.toBeNull()
    }
    await select(null)
    await select(step('build'))
    await select(step('build'), saved({ draft: 'typed' }))
    await select(step('build'))
    expect(said('permission-network')).toContain('audit mode')
    expect(asked).toHaveLength(1)
  })

  it('keeps a request under way while another selection is shown', async () => {
    const { asked } = held()
    await select(step('build'))
    await select(null)
    await asked[0]!.answer(audit)
    await select(step('notes'))
    expect(asked).toHaveLength(1)
    expect(q('permission-shell')).not.toBeNull()
  })

  it('asks nothing for an unsaved file, and an engine without the route once until it runs again', async () => {
    const { asked, restarted } = held()
    await select(step('build'), saved({ draft: 'typed' }))
    expect(asked).toHaveLength(0)
    await select(step('build'))
    await asked[0]!.answer(null, 404)
    await select(step('build'), saved({ savedHash: 'h2' }))
    await select(step('notes'), saved({ savedHash: 'h3' }))
    expect(asked).toHaveLength(1)
    expect(q('section-permissions')).toBeNull()
    await restarted()
    expect(asked).toHaveLength(2)
  })

  it('says that a Human step has no configurable permissions', async () => {
    engine(() => audit)
    await show(saved(), 'review')
    await settle()
    expect(said('section-permissions')).toContain('no configurable permissions')
  })

  it('[F3.9c-AC2] is not there at all on an engine without the route', async () => {
    engine()
    await show()
    await settle()
    expect(host.innerHTML).toBe('')
    await show(saved({ draft: 'typed' }))
    await settle()
    expect(host.innerHTML).toBe('')
  })

  it('asks by grant for the saved file only: typing asks nothing and shows one sentence', async () => {
    const { asked } = held()
    await show()
    await asked[0]!.answer(audit)
    await show(saved({ draft: 'typed' }))
    await show(saved({ draft: 'typed more' }))
    await settle()
    expect(asked.map((a) => a.grant)).toEqual(['g1'])
    expect(said('section-permissions')).toBe('PermissionsSave the graph to see its permissions.')
  })

  it('asks again after a save and never shows the answer for the older save', async () => {
    const { asked } = held()
    await show()
    await show(saved({ savedHash: 'h2' }))
    await show(saved({ savedHash: 'h3' }))
    expect(asked).toHaveLength(3)
    await asked[2]!.answer(about(audit, 'h3'))
    await asked[1]!.answer(about(enforce, 'h2'))
    expect(said('permission-network')).toContain('audit mode')

    await show(saved({ savedHash: 'h4' }))
    expect(q('permission-network')).toBeNull()
    expect(said('permissions-unread')).toContain('Reading')
  })

  it('shows nothing of a file that changed on disk, and asks again after a retry or an engine restart', async () => {
    const { asked, restarted } = held()
    await show()
    await asked[0]!.answer(about(audit, 'changed on disk'))
    expect(q('permission-network')).toBeNull()
    expect(said('permissions-unread')).toContain('changed on disk')
    await click('permissions-retry')
    expect(reread).toHaveBeenCalledTimes(1) // asking again alone would find the same other version
    await asked[1]!.answer({}, 500)
    expect(said('permissions-unread')).toContain('could not be read')
    await click('permissions-retry')
    expect(reread).toHaveBeenCalledTimes(1)
    await asked[2]!.answer(audit)
    expect(q('permission-network')).not.toBeNull()
    await restarted()
    expect(asked).toHaveLength(4)

    await show(saved({ conflict: { kind: 'gone' } }))
    expect(q('permission-network')).toBeNull()
    expect(said('permissions-unread')).toContain('changed on disk')
    expect(q('permissions-retry')).toBeNull() // the conflict banner has the choices
  })
})

describe('[F3.9-AC2] the panel before a run', () => {
  const panel = (body: unknown) => act(async () => root.render(<PermissionsPanel view={ready(body)} retry={() => undefined} />))

  it('lists every step, the secret names and the predicted blockers, grouped by step', async () => {
    await panel(enforce)
    for (const node of ['build', 'notes', 'polish', 'review']) expect(q(`permissions-step-${node}`), node).not.toBeNull()
    expect(said('permissions-summary')).toContain('3 steps declare permissions or hold secrets.')
    expect(said('permission-blockers')).toContain('secret "token" is not delivered')
    expect(said('permission-blockers')).not.toContain('node "')
    expect(said('permission-blockers').match(/build/g)).toHaveLength(1)
    expect(said('permission-notes') + said('permissions-step-notes')).toContain('Off: this step cannot start its command')
    expect(q('permission-blockers')!.getAttribute('role')).toBe('status')
    expect(host.querySelector('details')!.open).toBe(true)
  })

  it('stays calm when nothing is declared: one sentence, details closed', async () => {
    await panel(quiet)
    expect(said('permissions-summary')).toBe('This graph sets no limits: its steps run with your normal access. No secrets are assigned.')
    expect(host.querySelector('details')!.open).toBe(false)
    expect(q('permission-blockers')).toBeNull()
  })

  it('shows no secret value, in a recorded answer or in a field the view does not know', async () => {
    const sentinel = 'sentinel-release-token-value'
    expect(JSON.stringify([permissionsOpen, permissionsValidate, audit, enforce, quiet])).not.toContain(sentinel)
    const body = structuredClone(enforce) as unknown as { report: { nodes: Record<string, unknown>[] } }
    body.report.nodes[0]!.secret_values = [sentinel]
    await panel(body)
    expect(said('permission-secrets')).toContain('token')
    expect(host.innerHTML).not.toContain(sentinel)
  })

  it('renders graph text with its hidden characters marked, as text', async () => {
    const body = structuredClone(audit)
    body.report.nodes[0]!.permissions[0]!.value = ['<b>x</b>\u202E']
    await panel(body)
    expect(host.querySelector('.perm-value b')).toBeNull()
    expect(said('permission-paths_write')).toContain('<b>x</b>\\u202E')
  })

  it('is on New run for the chosen graph; the headline does not say ready and Run stays enabled', async () => {
    const grants: string[] = []
    engine((grant) => (grants.push(grant), enforce))
    await act(async () => root.render(<NewRun onStarted={() => undefined} />))
    await click('choose')
    await settle()
    expect(grants).toHaveLength(1)
    expect(q('permission-blockers')).not.toBeNull()
    expect(said('preflight-status')).toContain('The engine would refuse this run')
    expect(q('preflight-status')!.dataset.state).toBe('predicted')
    expect(q('run')!.hasAttribute('disabled')).toBe(false)
  })

  it('does not say ready for a file that changed on disk; Retry reads the file again and Run stays enabled', async () => {
    const { asked } = held()
    await act(async () => root.render(<NewRun onStarted={() => undefined} />))
    await click('choose')
    await settle()
    await asked[0]!.answer(about(audit, 'h2'))
    expect(said('preflight-status')).toBe('The file changed on disk: see Permissions below')
    expect(q('preflight-status')!.dataset.state).toBe('changed')
    expect(q('run')!.hasAttribute('disabled')).toBe(false)

    const inner = window.tarmind.request
    window.tarmind.request = ((method: 'POST', path: string, body?: unknown) => (path === '/graphs/open' ? Promise.resolve({ status: 200, body: { ...permissionsOpen, hash: 'h2' } }) : inner(method, path, body))) as typeof inner
    await click('permissions-retry')
    await settle()
    await asked.at(-1)!.answer(about(audit, 'h2'))
    expect(said('preflight-status')).toContain('Ready')
    expect(q('permissions-step-build')).not.toBeNull()
  })

  it('does not say ready while the permissions are still awaited', async () => {
    const { asked } = held()
    await act(async () => root.render(<NewRun onStarted={() => undefined} />))
    await click('choose')
    await settle()
    expect(said('preflight-status')).toContain('Checking')
    await asked[0]!.answer(audit)
    expect(said('preflight-status')).toContain('Ready')
  })
})
