import { describe, expect, it } from 'vitest'
import fixIssueOpen from './fixtures/graph-open-fix-issue.json'
import type { Definition } from '../src/editor/types'
import { en } from '../src/i18n/en'
import { translate } from '../src/i18n'
import { preflightChecks, workspaceCountChecks, type PreflightFacts } from '../src/newRunModel'
import { canStart, preflightState } from '../src/preflight'
import type { ValidationResult, WorkspaceState } from '../src/types'

// F2.5e / #211 (desktop half): the uncommitted-file count of shared Agent workspaces (ADR-0073).

const answer = (nodeInfo: Record<string, { workspace_state?: WorkspaceState }> | undefined, status = 'valid'): ValidationResult => ({ status, diagnostics: [], ...(nodeInfo ? { node_info: nodeInfo } : {}) })
const counted = (modified: number, untracked: number): WorkspaceState => ({ status: 'counted', modified, untracked })
const REASONS = ['invalid_workspace', 'missing', 'not_a_repository', 'git_unavailable', 'timeout', 'filter_driver', 'too_large', 'git_failed']

describe('workspaceCountChecks [F2.5e-AC2]', () => {
  it('counted files warn and say how many', () => {
    expect(workspaceCountChecks(answer({ fix: { workspace_state: counted(3, 2) } }))).toEqual([{ id: 'count:fix', tone: 'warn', title: 'newrun.check.count.counted', titleParams: { node: 'fix', modified: 3, untracked: 2 } }])
  })

  it('a clean tree is neutral, not a warning', () => {
    expect(workspaceCountChecks(answer({ fix: { workspace_state: counted(0, 0) } }))).toMatchObject([{ tone: 'idle', title: 'newrun.check.count.clean' }])
  })

  it.each(REASONS)('unknown (%s) is neutral, names the reason and carries no number', (reason) => {
    const [row] = workspaceCountChecks(answer({ fix: { workspace_state: { status: 'unknown', reason } } }))
    expect(row).toMatchObject({ tone: 'idle', title: 'newrun.check.count.unknown', detail: { key: `newrun.check.count.reason.${reason}` } })
    expect(row?.titleParams).toEqual({ node: 'fix' })
    expect(en[`newrun.check.count.reason.${reason}` as keyof typeof en]).not.toMatch(/\d/)
  })

  it('a reason this version does not know is still unknown, never a count', () => {
    const [row] = workspaceCountChecks(answer({ fix: { workspace_state: { status: 'unknown', reason: 'constructor' } } }))
    expect(row).toMatchObject({ tone: 'idle', detail: { key: 'newrun.check.count.reason.other' } })
    const [odd] = workspaceCountChecks(answer({ fix: { workspace_state: { status: 'counted', modified: -1, untracked: 'x' } as unknown as WorkspaceState } }))
    expect(odd).toMatchObject({ tone: 'idle', title: 'newrun.check.count.unknown' })
  })

  it('shows nothing when the field is absent (older engine, isolated or non-Agent node)', () => {
    expect(workspaceCountChecks(null)).toEqual([])
    expect(workspaceCountChecks(answer(undefined))).toEqual([])
    expect(workspaceCountChecks(answer({ review: {}, other: { workspace_state: undefined } }))).toEqual([])
  })

  it('several nodes on one working tree get one row each, in the engine order', () => {
    const rows = workspaceCountChecks(answer({ a: { workspace_state: counted(1, 0) }, b: { workspace_state: counted(1, 0) }, c: { workspace_state: { status: 'unknown', reason: 'timeout' } } }))
    expect(rows.map((r) => r.id)).toEqual(['count:a', 'count:b', 'count:c'])
  })
})

describe('advisory only [F2.5e-AC2]', () => {
  it('a count never changes whether a run may start', () => {
    const v = answer({ fix: { workspace_state: counted(40, 9) } })
    expect(preflightState(v)).toBe('ready')
    expect(canStart(preflightState(v))).toBe(true)
    expect(preflightState(answer({ fix: { workspace_state: counted(40, 9) } }, 'invalid'))).toBe('blocked')
  })
})

describe('preflightChecks wiring [F2.5e-AC2]', () => {
  const def = fixIssueOpen.definition as unknown as Definition
  const facts = (over: Partial<PreflightFacts>): PreflightFacts => ({ chosen: true, validating: false, validation: answer({ fix: { workspace_state: counted(2, 1) } }), validationError: null, def, capabilities: null, values: {}, ...over })

  it('puts the count row after the workspace row once the engine accepts the graph', () => {
    const ids = preflightChecks(facts({})).map((c) => c.id)
    expect(ids.at(-1)).toBe('count:fix')
    expect(ids.at(-2)).toBe('workspace')
  })

  it('shows no count row for an invalid graph or while checking', () => {
    expect(preflightChecks(facts({ validation: answer({ fix: { workspace_state: counted(2, 1) } }, 'invalid') })).map((c) => c.id)).not.toContain('count:fix')
    expect(preflightChecks(facts({ validating: true })).map((c) => c.id)).toEqual(['graph'])
  })
})

describe('copy', () => {
  it('renders the counts as label and value, in Polish too', () => {
    const params = { node: 'fix', modified: 2, untracked: 1 }
    expect(translate('en', 'newrun.check.count.counted', params)).toBe('fix: uncommitted files the agent can change (2 modified, 1 untracked)')
    expect(translate('pl', 'newrun.check.count.counted', params)).toBe('fix: niezacommitowane pliki, które agent może zmienić (zmodyfikowane: 2, nieśledzone: 1)')
  })
})
