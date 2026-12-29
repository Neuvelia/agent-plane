// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { isAllowed, isBodyAllowed, startsRun } from '../electron/allowlist.cjs'
import { serveFlags, createRecordingSettings } from '../electron/recording.cjs'
import { streamErrorReason } from '../electron/streamEnd.cjs'
import { en } from '../src/i18n/en'
import { InboxDetail } from '../src/InboxDetail'
import { RunInspector } from '../src/inspector/RunInspector'
import { EXPLAINED_CODES, refusalKey, resumeOutcome, type ResumeAvailability } from '../src/resumeModel'
import { createBridge } from '../src/storybook/bridge'
import { summaryOf } from '../src/storybook/fixtures'
import type { ApEvent, GraphSummary } from '../src/types'

// F3.3a: resume of an interrupted run from the desktop, over POST /runs/{id}/resume.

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

const runId = 'run-1'
const event = (sequence: number, type: string, payload: Record<string, unknown> = {}, node?: string): ApEvent =>
  ({ event_schema_version: 26, sequence, type, run_id: runId, graph_id: 'g', graph_version: 'v', timestamp: `2026-12-29T10:00:0${sequence}Z`, node_id: node, node_run_id: node && `${node}-1`, payload }) as unknown as ApEvent
/** A log without a terminal event: the run is interrupted while `build` ran. */
const cut = [event(1, 'run_started', { node_count: 1 }), event(2, 'node_started', {}, 'build')]
const resumed = [event(3, 'run_resumed', { kept: [], pending: [], uncertain: ['build'], retried: ['build'], waiting: [] })]
const graph: GraphSummary = { nodes: [{ id: 'build', type: 'shell' }], edges: [] }

type Answer = { status: number; body: unknown }
const accepted: Answer = { status: 202, body: { run_id: runId, warnings: [] } }
const uncertain: Answer = { status: 409, body: { error: { code: 'E_RESUME_UNCERTAIN_NODES', message: 'uncertain' }, nodes: ['build', 'ship'] } }
const refused = (code: string): Answer => ({ status: 409, body: { error: { code, message: `${code}: engine words` } } })

/** The story bridge with an interrupted run, counting every resume request main would receive. */
function engine(answers: (Answer | 'hang' | 'unreachable')[], availability: ResumeAvailability | null = { available: true }, error?: string) {
  const state: { sent: unknown[] } = { sent: [] }
  const real = answers.filter((x): x is Answer => typeof x !== 'string')
  const b = createBridge({
    runs: [{ summary: { ...summaryOf(cut, 'interrupted'), error }, graph, yaml: '', events: [...cut], ending: 'end', resume: { availability: availability ?? undefined, answers: real, after: resumed } }],
  })
  const request = b.request
  b.request = (async (...args: Parameters<typeof request>) => {
    const [method, path, body] = args
    if (method === 'POST' && path.endsWith('/resume')) {
      state.sent.push(body)
      const next = answers.shift()
      if (next === 'hang') return new Promise(() => undefined)
      if (next === 'unreachable') throw new Error('no engine')
    }
    return request(...args)
  }) as typeof request
  window.tarmind = b
  return state
}

let root: Root
let host: HTMLDivElement
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
    this.open = false
  }
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

async function settle() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 80))
  })
}

async function render(node: React.ReactNode) {
  await act(async () => {
    root.render(node)
  })
  await settle()
}
const inspector = (onOpenSettings?: () => void) => render(<RunInspector runId={runId} onBack={() => undefined} onOpenSettings={onOpenSettings} />)
const inbox = (kind: 'interrupted' | 'running' = 'interrupted') =>
  render(<InboxDetail item={{ key: runId, kind, group: kind === 'running' ? 'running' : 'stopped', runId, graphId: 'g', at: '' }} age="" onOpenRun={() => undefined} onDecided={() => undefined} onSettled={() => undefined} />)

const at = (id: string) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const button = () => at('run-resume-button') as HTMLButtonElement | null
async function click(id: string) {
  await act(async () => {
    at(id)!.click()
  })
  await settle()
}

describe('the Resume control', () => {
  it.each([
    ['the run inspector', () => inspector()],
    ['the Inbox detail', () => inbox()],
  ])('[F3.3a-AC2] is offered in %s and sends one request that retries nothing', async (_name, show) => {
    const e = engine([accepted])
    await show()
    expect(button()?.textContent).toBe('Resume')
    await click('run-resume-button')
    expect(e.sent).toEqual([{ retry: [] }])
    expect(button()).toBeNull()
  })

  it('[F3.3a-AC6] follows the same run live after an accepted resume', async () => {
    engine([accepted])
    await inspector()
    expect(at('run-status')?.getAttribute('data-run-status')).toBe('interrupted')
    await click('run-resume-button')
    expect(at('run-status')?.getAttribute('data-run-status')).toBe('running')
    expect(at('run-cancel')).not.toBeNull()
  })

  it('[F3.3a-AC6] sends one request for a double click', async () => {
    const e = engine(['hang'])
    await inspector()
    await act(async () => {
      button()!.click()
      button()!.click()
    })
    await click('run-resume-button')
    expect(e.sent).toHaveLength(1)
    expect(button()?.textContent).toBe('Resuming…')
  })

  it('[F3.3a-AC6] says it does not know the result when the engine cannot be reached, and may be tried again', async () => {
    const e = engine(['unreachable', accepted])
    await inspector()
    await click('run-resume-button')
    expect(at('run-resume-problem')?.textContent).toContain('does not know whether the run was resumed')
    await click('run-resume-button')
    expect(e.sent).toHaveLength(2)
  })

  it('[F3.3a-AC6] follows a run that was resumed elsewhere when its Inbox row turns running', async () => {
    const e = engine([])
    await inbox()
    await window.tarmind.request('POST', `/runs/${runId}/resume`, { retry: [] })
    expect(button()).not.toBeNull()
    await inbox('running')
    expect(e.sent).toHaveLength(1)
    expect(button()).toBeNull()
  })

  it('[F3.3a-AC3] explains a refusal by its code and shows the engine message', async () => {
    engine([refused('E_RESUME_GRAPH_CHANGED')])
    await inspector()
    await click('run-resume-button')
    const problem = at('run-resume-problem')!
    expect(problem.textContent).toContain('Restore that version of the file, or start a new run.')
    expect(problem.textContent).toContain('E_RESUME_GRAPH_CHANGED: engine words')
    expect(button()).not.toBeNull()
  })

  it('[F3.3a-AC3] explains a code it does not know with the general sentence', async () => {
    engine([refused('something_new')])
    await inspector()
    await click('run-resume-button')
    expect(at('run-resume-problem')?.textContent).toContain('Its message says why.')
  })

  it('[F3.3a-AC4] asks before running steps with an unknown result again, and Cancel sends nothing', async () => {
    const e = engine([uncertain])
    await inspector()
    await click('run-resume-button')
    expect([...at('resume-confirm-nodes')!.querySelectorAll('li')].map((li) => li.textContent)).toEqual(['build', 'ship'])
    expect(at('resume-confirm')!.textContent).toContain('can repeat what they already did')
    expect(at('resume-confirm')!.querySelector('input')).toBeNull()
    expect(document.activeElement).toBe(at('resume-confirm-close'))
    await click('resume-confirm-close')
    await settle()
    expect(at('resume-confirm')).toBeNull()
    expect(e.sent).toEqual([{ retry: [] }])
  })

  it('[F3.3a-AC4] sends the listed steps in retry only after the person confirms', async () => {
    const e = engine([uncertain, accepted])
    await inbox()
    await click('run-resume-button')
    await click('resume-confirm-yes')
    expect(e.sent).toEqual([{ retry: [] }, { retry: ['build', 'ship'] }])
    expect(at('resume-confirm')).toBeNull()
  })

  it('[F3.3a-AC7] says why a run that was not stored cannot be resumed and leads to Settings', async () => {
    const open = vi.fn()
    engine([], { available: false, reason: 'not_resumable' })
    await inspector(open)
    expect(button()).toBeNull()
    expect(at('run-resume-unavailable')!.textContent).toContain('Make runs resumable')
    await click('run-resume-settings')
    expect(open).toHaveBeenCalledOnce()
  })

  it.each([
    ['unsupported_platform', 'not supported on Windows'],
    ['unreadable', 'cannot be read'],
  ] as const)('[F3.3a-AC2] shows no button when the engine answers %s', async (reason, text) => {
    engine([], { available: false, reason })
    await inspector()
    expect(button()).toBeNull()
    expect(at('run-resume-unavailable')!.textContent).toContain(text)
  })

  it('[F3.3a-AC2] shows nothing when the engine says nothing about resuming', async () => {
    engine([], null)
    await inspector()
    expect(at('run-resume')).toBeNull()
  })

  it('[F3.3a-AC6] shows why the engine says the run stopped again, beside the button', async () => {
    engine([], { available: true }, 'no node was started: the worktree could not be removed')
    await inspector()
    expect(at('run-resume-engine-error')!.textContent).toBe('no node was started: the worktree could not be removed')
    expect(button()).not.toBeNull()
  })

  it('[F3.3a-AC6] shows the warnings of an accepted resume', async () => {
    engine([{ status: 202, body: { run_id: runId, warnings: [{ code: 'no_record', pids: [], text: 'no process record' }] } }])
    await inspector()
    await click('run-resume-button')
    expect(at('run-resume-warnings')!.textContent).toContain('no process record')
  })
})

describe('the resume answers', () => {
  it('[F3.3a-AC3] explains every refusal code of the engine', () => {
    const source = readFileSync(join(__dirname, '..', '..', 'internal', 'domain', 'resume', 'refusal.go'), 'utf8')
    const codes = [...source.matchAll(/"(E_RESUME_[A-Z_]+)"/g)].map((m) => m[1]!)
    expect(codes.length).toBeGreaterThan(10)
    for (const code of codes) expect(refusalKey(code), code).toBe(`resume.code.${code}`)
    for (const code of EXPLAINED_CODES) expect(en[refusalKey(code)], code).toBeTruthy()
  })

  it('[F3.3a-AC3] keeps what a refusal names', () => {
    expect(resumeOutcome(409, { error: { code: 'E_RESUME_SCOPE_VIOLATION', message: 'm' }, paths: [{ node_id: 'a', path: 'x.txt' }], values: [{ node_id: 'b', port: 'out' }] })).toEqual({ kind: 'refused', code: 'E_RESUME_SCOPE_VIOLATION', message: 'm', details: ['b.out', 'a: x.txt'] })
    expect(resumeOutcome(500, null)).toEqual({ kind: 'refused', code: 'http_500', message: '', details: [] })
  })
})

describe('the desktop process', () => {
  it('[F3.3a-AC8] lets the renderer send only retry, and counts a resume as a run start', () => {
    expect(isAllowed('POST', '/runs/r1/resume')).toBe(true)
    expect(isAllowed('POST', '/runs/../resume')).toBe(false)
    expect(isBodyAllowed('POST', '/runs/r1/resume', { retry: [] })).toBe(true)
    for (const body of [{ approve: ['a'] }, { reject: [] }, { RETRY: [] }, undefined]) expect(isBodyAllowed('POST', '/runs/r1/resume', body), JSON.stringify(body)).toBe(false)
    expect(startsRun('POST', '/runs/r1/resume')).toBe(true)
    expect(startsRun('POST', '/runs')).toBe(true)
    expect(startsRun('POST', '/runs/r1/cancel')).toBe(false)
    expect(startsRun('GET', '/runs')).toBe(false)
  })

  it('[F3.3a-AC6] ends a stream normally when a resume started no node, and as lost when the run could not be stored', () => {
    expect(streamErrorReason('{"code":"resume_stopped","message":"m"}')).toBe('end')
    expect(streamErrorReason('{"message":"the run was stopped because it could not be stored"}')).toBe('server_error')
    expect(streamErrorReason('not json')).toBe('server_error')
    expect(streamErrorReason(undefined)).toBe('server_error')
  })

  it('[F3.3a-AC9] passes --resumable only when switched on, with every listed variable set, and not on Windows', () => {
    const settings = { enabled: false, redactEnv: ['A'], diffs: false, shellLogs: false, resumable: true }
    expect(serveFlags(settings, { A: '1' }, 'linux')).toMatchObject({ args: ['--redact-env', 'A', '--resumable'], resumable: true, recording: false })
    expect(serveFlags(settings, { A: '1' }, 'darwin').args).toContain('--resumable')
    expect(serveFlags(settings, {}, 'linux')).toMatchObject({ args: [], resumable: false, missing: ['A'] })
    expect(serveFlags(settings, { A: '1' }, 'win32')).toMatchObject({ args: ['--redact-env', 'A'], resumable: false })
    expect(serveFlags({ ...settings, resumable: false }, { A: '1' }, 'linux').args).not.toContain('--resumable')
    // Independent of "Record run values".
    expect(serveFlags({ ...settings, enabled: true }, { A: '1' }, 'linux').args).toEqual(['--redact-env', 'A', '--record-values', '--resumable'])
  })

  it('[F3.3a-AC9] keeps the switch off by default and saves it', () => {
    const file = join(require('node:fs').mkdtempSync(join(require('node:os').tmpdir(), 'ap-resume-')), 'recording.json')
    const store = createRecordingSettings(file)
    expect(store.load().resumable).toBe(false)
    expect(store.save({ enabled: false, redactEnv: [], resumable: 'yes' })).toMatchObject({ ok: false })
    store.save({ enabled: false, redactEnv: [], resumable: true })
    expect(store.load().resumable).toBe(true)
  })
})
