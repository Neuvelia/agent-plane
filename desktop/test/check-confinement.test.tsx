import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { rowText, type CapabilityReport, type CapabilityTool } from '../src/capabilities'
import { plainDiagnostic } from '../src/diagnosticText'
import { en } from '../src/i18n/en'
import { declaringSteps, permissionsOutcome, type CheckConfinement, type PermissionsReady } from '../src/permissionsModel'
import { checkLines } from '../src/permissionsText'
import { PermissionsPanel } from '../src/permissionsView'
import { DiagnosticRow } from '../src/NewRun'
import { OutcomeCard } from '../src/overview'
import { reduceAll } from '../src/reducer'
import type { ApEvent } from '../src/types'
import rejectEvents from './fixtures/demo-reject.json'
import { EngineGroup } from '../src/settings/groups'

const noop = () => undefined
const check = (patch: Partial<CheckConfinement> = {}): CheckConfinement => ({ required: true, held: true, network: true, writes: true, credentials: true, localhost: 'private', ...patch })

const ready = (c: CheckConfinement | undefined, blockers: unknown[] = []): PermissionsReady => {
  const node = { id: 'work', type: 'shell', secrets: [], check: c, permissions: [{ name: 'network', request: 'unrestricted (not declared)', value: [], state: 'unobserved', applied: false }] }
  const outcome = permissionsOutcome(200, { status: 'valid', hash: 'h', report: { version: 1, mode: 'audit', nodes: [node] }, blockers, sources: {} })
  if (outcome.kind !== 'ready') throw new Error(outcome.kind)
  return outcome
}
const panel = (view: PermissionsReady) => renderToStaticMarkup(<PermissionsPanel view={view} />)

describe('[F3.9f-AC12] the protected test command in the permissions report', () => {
  it('words the engine’s typed answer and nothing else', () => {
    expect(checkLines(check())).toEqual({
      asked: 'permissions.check.required',
      state: 'permissions.check.held',
      limits: ['permissions.check.network', 'permissions.check.writes', 'permissions.check.credentials', 'permissions.check.localhostPrivate'],
      note: 'permissions.note.network',
    })
    expect(checkLines(check({ required: false, credentials: false, localhost: 'unavailable' }))).toMatchObject({
      asked: 'permissions.check.policy',
      limits: ['permissions.check.network', 'permissions.check.writesPolicy', 'diagnostic.W_CONFINEMENT_LOCALHOST'],
    })
    const missing = checkLines(check({ held: false, localhost: undefined, code: 'E_CONFINEMENT_UNAVAILABLE', message: 'localhost: private' }))
    expect(missing).toMatchObject({ state: 'permissions.check.unavailable', limits: ['permissions.check.network', 'permissions.check.writes', 'permissions.check.credentials'] })
    expect(missing.note).toBeUndefined()
    expect(checkLines(check({ held: false, localhost: undefined })).state).toBe('permissions.check.refused')
    expect(checkLines(check({ held: false, localhost: undefined, code: 'W_CONFINEMENT_NOT_CHECKED' })).state).toBe('permissions.check.notChecked')
  })

  it('shows each limit as an item of a list, apart from the sentences before it', () => {
    const html = panel(ready(check()))
    for (const key of ['permissions.check.network', 'permissions.check.writes', 'permissions.check.credentials'] as const) expect(html).toContain(`<li>${en[key]}</li>`)
    expect(html).toContain(`<p>${en['permissions.check.required']}</p><p>${en['permissions.check.held']}</p><ul>`)
  })

  it('counts a protected check as a limit, so that the graph is not said to set none', () => {
    const view = ready(check())
    expect(declaringSteps(view.report)).toBe(1)
    const html = panel(view)
    expect(html).not.toContain(en['permissions.quiet'])
    expect(html).toContain(en['permissions.check.title'])
    expect(html).toContain('data-held="true"')
    expect(panel(ready(undefined))).toContain(en['permissions.quiet'])
  })

  it('says a check is held only where the engine says so', () => {
    const html = panel(ready(check({ held: false, localhost: undefined, code: 'E_CONFINEMENT_UNAVAILABLE' })))
    expect(html).toContain('data-held="false"')
    expect(html).not.toContain(en['permissions.check.held'])
  })

  it('puts plain words beside the engine’s finding', () => {
    const blocker = { code: 'E_CONFINEMENT_UNAVAILABLE', node: 'work', path: 'p', message: 'node "work": no Landlock', suggestion: '' }
    const html = panel(ready(check({ held: false }), [blocker]))
    expect(html).toContain(en['diagnostic.E_CONFINEMENT_UNAVAILABLE'])
    expect(html).toContain('no Landlock')
    for (const code of ['E_CONFINEMENT_UNAVAILABLE', 'E_CONFINEMENT_FAILED', 'W_CONFINEMENT_LOCALHOST']) expect(en[plainDiagnostic(code)!]).toBeTruthy()
    expect(plainDiagnostic('toString')).toBeUndefined()
  })
})

describe('[F3.9f-AC12] a check that could not be protected at its start', () => {
  it('is worded from the node’s typed diagnostic code', () => {
    const events = (rejectEvents as ApEvent[]).map((e) => (e.type === 'node_finished' && (e.payload as { status?: string }).status === 'failed' ? { ...e, payload: { ...(e.payload as object), diagnostic_codes: ['E_CONFINEMENT_FAILED'] } } : e))
    const html = renderToStaticMarkup(<OutcomeCard run={reduceAll(events)} onOpen={noop} />)
    expect(html).toContain('E_CONFINEMENT_FAILED')
    expect(html).toContain(en['diagnostic.E_CONFINEMENT_FAILED'])
  })
})

describe('[F3.9f-AC12] a preflight diagnostic of a protected check', () => {
  it.each(['E_CONFINEMENT_UNAVAILABLE', 'W_CONFINEMENT_LOCALHOST'] as const)('%s has plain words beside the engine’s message', (code) => {
    const html = renderToStaticMarkup(<DiagnosticRow d={{ severity: 'warning', code, message: 'engine words' } as Parameters<typeof DiagnosticRow>[0]['d']} />)
    expect(html).toContain(en[`diagnostic.${code}`])
    expect(html).toContain('engine words')
  })
})

const tool = (status: string, reason = ''): CapabilityTool => ({ id: 'check_confinement', kind: 'tool', status, version: '', reason })

describe('[F3.9f-AC5] the check_confinement row', () => {
  it('has words for each answer, and says a missing localhost apart', () => {
    expect(rowText(tool('available')).meaning).toBe('cap.meaning.check_confinement.available')
    expect(rowText(tool('available', 'localhost_unavailable')).meaning).toBe('cap.reason.localhost_unavailable')
    expect(rowText(tool('unsupported_platform', 'platform_not_supported')).meaning).toBe('cap.meaning.check_confinement.platform')
    for (const reason of ['no_write_limit', 'no_network_limit', 'no_credential_limit']) expect(rowText(tool('error', reason)).meaning).toBe(`cap.reason.${reason}`)
    expect(rowText(tool('error', 'probe_timeout'))).toMatchObject({ meaning: 'cap.meaning.check_confinement.error', still: 'cap.still.noProtected' })
    expect(rowText(tool('later')).meaning).toBe('cap.meaning.unknown')
  })

  it('is a row of Settings, Engine, only when the engine reports it', () => {
    const recorded = JSON.parse(readFileSync(join(__dirname, 'fixtures/capabilities-linux.json'), 'utf8')) as CapabilityReport
    const engine = (tools: CapabilityTool[], lost = false) => renderToStaticMarkup(<EngineGroup view={{ state: 'loaded', report: { ...recorded, tools }, refreshing: false }} lost={lost} ring={null} onRingEnd={noop} />)
    const html = engine([tool('error', 'no_network_limit')])
    expect(html).toContain(en['cap.tool.check_confinement'])
    expect(html).toContain('data-status="error"')
    expect(html).toContain(en['cap.status.error'])
    expect(html).toContain('class="st-pill bad" data-testid="protected-checks-status"')
    expect(engine([tool('available')])).toContain('class="st-pill ok" data-testid="protected-checks-status"')
    expect(engine([])).not.toContain('settings-protected-checks')
    expect(engine([tool('available')], true)).not.toContain('settings-protected-checks')
  })
})
