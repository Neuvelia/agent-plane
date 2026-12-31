// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { sidecarPlan } from '../electron/agentSidecar.cjs'
import { isAllowed, isBodyAllowed, startsRun } from '../electron/allowlist.cjs'
import { serveFlags, createRecordingSettings } from '../electron/recording.cjs'
import { streamErrorReason } from '../electron/streamEnd.cjs'
import { en } from '../src/i18n/en'
import { InboxDetail } from '../src/InboxDetail'
import { Inbox } from '../src/inboxView'
import { RunInspector } from '../src/inspector/RunInspector'
import { EXPLAINED_CODES, refusalKey, resumeOutcome, type ResumeAvailability } from '../src/resumeModel'
import { RunResume } from '../src/RunResume'
import { RecordingGroup, useRecording } from '../src/settings/recording'
import { ToastStack } from '../src/ui/toast'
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

type Story = { moved?: { status: string; events?: ApEvent[] }; stopsAgain?: string }

/** The story bridge with an interrupted run, counting every resume request main would receive. */
function engine(answers: (Answer | 'hang' | 'unreachable' | 'lost')[], availability: ResumeAvailability | null = { available: true }, error?: string, story: Story = {}) {
  // `status`, when set, is what the engine lists the run as; `answer` ends a hanging request.
  const state: { sent: unknown[]; status?: string; answer?: (a: Answer) => void } = { sent: [] }
  const real = answers.filter((x): x is Answer => typeof x !== 'string')
  const b = createBridge({
    runs: [{ summary: { ...summaryOf(cut, 'interrupted'), error }, graph, yaml: '', events: [...cut], ending: 'end', resume: { availability: availability ?? undefined, answers: real, after: resumed, ...story } }],
  })
  const request = b.request
  b.request = (async (...args: Parameters<typeof request>) => {
    const [method, path, body] = args
    if (method === 'POST' && path.endsWith('/resume')) {
      state.sent.push(body)
      const next = answers.shift()
      if (next === 'hang') return new Promise((resolve) => (state.answer = (a) => resolve(a as never)))
      if (next === 'unreachable') throw new Error('no engine')
      // The engine accepts the resume and its answer is lost on the way back.
      if (next === 'lost') {
        await request(...args)
        throw new Error('the connection dropped')
      }
    }
    const answer = await request(...args)
    return state.status && method === 'GET' ? (JSON.parse(JSON.stringify(answer).replaceAll('"status":"interrupted"', `"status":"${state.status}"`)) as typeof answer) : answer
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
  vi.useRealTimers()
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
    expect(at('resume-confirm')!.textContent).toContain('can repeat what it already did')
    expect(at('resume-confirm-yes')!.textContent).toBe('Run again and resume')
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

describe('what a retry does besides running a step', () => {
  const steps = [
    { node_id: 'build', deletes_worktree: '/w/run-1/build' },
    { node_id: 'ship', decision: 'approved' },
  ]
  const answer: Answer = { status: 409, body: { error: { code: 'E_RESUME_UNCERTAIN_NODES', message: '--retry of node "build" deletes its worktree' }, nodes: ['build', 'ship'], steps } }

  it('[F3.3a-AC4] says which step loses unfinished work and which asks again, and names the button for it', async () => {
    engine([answer])
    await inspector()
    await click('run-resume-button')
    const [build, ship] = [...at('resume-confirm-nodes')!.querySelectorAll('li')].map((li) => li.textContent)
    expect(build).toContain('deletes its worktree, with all the unfinished work in it: /w/run-1/build')
    expect(ship).toContain('already decided (approved). It will ask for that decision again.')
    expect(at('resume-confirm-yes')!.textContent).toBe('Delete unfinished work and run again')
    expect(at('resume-confirm')!.textContent).not.toContain('--retry')
  })

  it('[F3.3a-AC4] takes no confirmation from a dialog that is closing', async () => {
    const e = engine([answer])
    await inspector()
    await click('run-resume-button')
    await act(async () => {
      at('resume-confirm-close')!.click()
    })
    await click('resume-confirm-yes')
    await settle()
    expect(e.sent).toEqual([{ retry: [] }])
    expect(at('resume-confirm')).toBeNull()
  })
})

describe('the run after an answer', () => {
  const finished = [event(3, 'run_finished', { status: 'succeeded' })]

  it('[F3.3a-AC6] offers Resume again when an accepted resume with warnings is interrupted again', async () => {
    const warned: Answer = { status: 202, body: { run_id: runId, warnings: [{ code: 'x', pids: [], text: 'secrets are not stored' }] } }
    engine([warned], { available: true }, undefined, { stopsAgain: 'no node was started' })
    await inspector()
    await click('run-resume-button')
    await settle()
    expect(button()).not.toBeNull()
    expect(at('run-resume-engine-error')!.textContent).toBe('no node was started')
    expect(at('run-resume-accepted')).toBeNull()
  })

  it('[F3.3a-AC6] shows the running run when the answer to an accepted resume is lost', async () => {
    engine(['lost'])
    await inspector()
    await click('run-resume-button')
    await settle()
    expect(at('run-status')?.getAttribute('data-run-status')).toBe('running')
    expect(at('run-resume-problem')!.textContent).toContain('did not come back')
    expect(button()).toBeNull()
  })

  it.each([
    ['E_RESUME_LOCKED', { status: 'running' }, 'running', 'Another process is running or resuming this run.'],
    ['E_RESUME_TERMINAL', { status: 'succeeded', events: finished }, 'succeeded', 'The run has already ended'],
  ])('[F3.3a-AC6] follows the run after %s and keeps the message', async (code, moved, status, text) => {
    engine([refused(code)], { available: true }, undefined, { moved })
    await inspector()
    await click('run-resume-button')
    await settle()
    expect(at('run-status')?.getAttribute('data-run-status')).toBe(status)
    expect(at('run-resume-problem')!.textContent).toContain(text)
    expect(button()).toBeNull()
  })
})

describe('the keyboard', () => {
  it('[F3.3a-AC4] returns to Resume when the question is closed, and after a confirmed retry is refused', async () => {
    engine([uncertain, uncertain, refused('E_RESUME_GRAPH_CHANGED')])
    await inspector()
    await click('run-resume-button')
    await click('resume-confirm-close')
    await settle()
    expect(document.activeElement).toBe(button())
    await click('run-resume-button')
    await click('resume-confirm-yes')
    expect(document.activeElement).toBe(button())
  })

  it('[F3.3a-AC6] moves to the status line after an accepted resume', async () => {
    engine([accepted])
    await inspector()
    await click('run-resume-button')
    expect(document.activeElement).toBe(at('run-resume-accepted'))
  })
})

describe('the Inbox while a resume is asked for', () => {
  const items = () => [...document.querySelectorAll('[data-testid="inbox-item"]')]
  async function poll() {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1600)
    })
  }

  it('[F3.3a-AC6] keeps the run selected while the engine holds it, and shows the refusal', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const e = engine(['hang'])
    await render(<Inbox initialSelection={{ filter: 'stopped', key: runId }} onOpenRun={() => undefined} onNewRun={() => undefined} onOpenGraph={() => undefined} onAllRuns={() => undefined} />)
    await click('run-resume-button')
    e.status = 'running'
    await poll()
    expect(items()).toHaveLength(1)
    expect(button()?.textContent).toBe('Resuming…')
    e.status = undefined
    await act(async () => {
      e.answer!(refused('E_RESUME_GRAPH_CHANGED'))
    })
    await settle()
    expect(at('run-resume-problem')!.textContent).toContain('Restore that version')
    await poll()
    expect(at('run-resume-problem')).not.toBeNull()
  })

  it('[F3.3a-AC6] keeps the answer when the run turns out to run elsewhere and leaves the filter', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    engine([refused('E_RESUME_LOCKED')], { available: true }, undefined, { moved: { status: 'running' } })
    await render(<Inbox initialSelection={{ filter: 'stopped', key: runId }} onOpenRun={() => undefined} onNewRun={() => undefined} onOpenGraph={() => undefined} onAllRuns={() => undefined} />)
    await click('run-resume-button')
    await poll()
    await settle()
    expect(at('inbox-detail')!.getAttribute('data-kind')).toBe('running')
    expect(at('run-resume-problem')!.textContent).toContain('Another process')
    await click('inbox-filter-stopped')
    expect(at('inbox-detail')).toBeNull()
  })
})

describe('the control by itself', () => {
  const control = (id: string, onResumed: () => void) => render(<RunResume runId={id} interrupted availability={{ available: true }} look={{ primary: '', plain: '' }} onResumed={onResumed} />)

  it('[F3.3a-AC6] offers no second Resume right after acceptance', async () => {
    engine([accepted])
    await control(runId, () => undefined)
    await click('run-resume-button')
    expect(button()).toBeNull()
  })

  it('[F3.3a-AC6] drops the answer about a run it no longer shows', async () => {
    const e = engine(['hang'])
    const onResumed = vi.fn()
    await control(runId, onResumed)
    await click('run-resume-button')
    await control('run-2', onResumed)
    await act(async () => {
      e.answer!(accepted)
    })
    await settle()
    expect(onResumed).not.toHaveBeenCalled()
    expect(at('run-resume-accepted')).toBeNull()
    expect(button()?.textContent).toBe('Resume')
  })
})

describe('the Make runs resumable switch', () => {
  const stored = { enabled: false, redactEnv: ['A'], diffs: false, shellLogs: false, resumable: true, active: false, diffsActive: false, shellLogsActive: false, resumableActive: false, resumableSupported: true, missing: [] as string[] }

  function Pane() {
    const recording = useRecording()
    return (
      <>
        <RecordingGroup recording={recording} />
        <ToastStack toasts={recording.toasts} onDismiss={recording.dismissToast} />
      </>
    )
  }
  async function pane(settings: Partial<typeof stored>) {
    const saved: unknown[] = []
    const current = { ...stored, ...settings }
    window.tarmind = {
      recordingSettings: async () => current,
      setRecordingSettings: async (next: Record<string, unknown>) => {
        saved.push(next)
        return { ok: true, settings: { ...current, ...next } }
      },
      onEngineBack: () => () => undefined,
    } as unknown as typeof window.tarmind
    await render(<Pane />)
    return saved
  }
  const toggle = () => at('resumable-record') as HTMLInputElement

  it('[F3.3a-AC9] stays on when another switch or the names are saved', async () => {
    const saved = await pane({})
    expect(toggle().checked).toBe(true)
    await click('values-record')
    await click('values-save')
    expect(saved).toEqual([expect.objectContaining({ enabled: true, resumable: true }), expect.objectContaining({ resumable: true })])
    await click('resumable-record')
    expect(saved.at(-1)).toEqual(expect.objectContaining({ enabled: true, resumable: false }))
  })

  it('[F3.3a-AC9] is off and disabled where resume is not supported', async () => {
    await pane({ resumableSupported: false })
    expect(toggle().disabled).toBe(true)
    expect(toggle().checked).toBe(false)
  })

  it('[F3.3a-AC9] says in a toast which unset variable keeps recording off', async () => {
    await pane({ missing: ['A'] })
    await click('resumable-record')
    await click('values-record')
    expect(at('values-waiting')!.textContent).toContain('A')
  })

  it('[F3.3a-AC9] reaches the engine on a supported platform only', () => {
    const plan = (platform: string) => sidecarPlan({ catalogue: null, config: { adapters: {} }, env: {}, recording: { enabled: false, redactEnv: [], diffs: false, resumable: true }, exclude: new Set(), platform: platform as NodeJS.Platform }).args
    expect(plan('linux')).toContain('--resumable')
    expect(plan('win32')).not.toContain('--resumable')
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
