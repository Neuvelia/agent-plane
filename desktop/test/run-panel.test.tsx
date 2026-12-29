// @vitest-environment jsdom
import { act, createElement, StrictMode } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import opened from './fixtures/graph-open-permissions.json'
import audit from './fixtures/permissions-audit.json'
import enforce from './fixtures/permissions-enforce.json'
import { EditorScreen } from '../src/editor/EditorScreen'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'
import { NewRun } from '../src/NewRun'
import type { EngineStateName } from '../src/types'

// F3.9c requirement 8 (#561): Save and run shows New run's permissions panel between the save and the start.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, ResizeObserver: class { observe() {} unobserve() {} disconnect() {} } })
// jsdom may lack the modal dialog; the browser's own is used in the e2e.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true
}
HTMLDialogElement.prototype.close = function () {
  this.open = false
}

type Answer = { status: number; body: unknown }
interface Start {
  graph_grant: string
  inputs: string[]
  graph_version: string
}

let root: Root
let host: HTMLElement
let g: GraphDocument
let started: string[]
/** The file on disk: its hash is what the engine answers for. */
let disk: { hash: string; text: string; version: string }
let runs: Start[]
let asked: number
let saves: number
let answer: (() => Answer | Promise<Answer>) | null
let startAnswer: () => Answer | Promise<Answer>
let saveAnswer: (() => Answer | Promise<Answer>) | null
/** Holds or replaces the answer of a read of the file. */
let openAnswer: (() => Answer | Promise<Answer>) | null
let lose: () => void
let engine: (s: EngineStateName) => void

function request(method: string, path: string, body: never): Promise<Answer> | Answer {
  switch (method === 'GET' ? 'GET' : path) {
    case '/graphs/open':
      return openAnswer ? openAnswer() : { status: 200, body: { ...opened, ...disk } }
    case '/graphs/stat':
      return { status: 200, body: { exists: true, hash: disk.hash } }
    case '/graphs/validate':
      return { status: 200, body: { ...opened, status: 'valid', version: `v of ${(body as { text: string }).text.length}` } }
    case '/graphs/save': {
      if (saveAnswer) return saveAnswer()
      const { text } = body as { text: string }
      disk = { text, hash: `saved ${++saves}`, version: `v of ${text.length}` }
      return { status: 200, body: { hash: disk.hash } }
    }
    case '/graphs/permissions':
      asked++
      return answer ? answer() : { status: 404, body: null }
    case '/runs':
      runs.push(body)
      return startAnswer()
    default:
      return { status: 500, body: {} }
  }
}

function Screen() {
  g = useGraphDocument()
  return createElement(EditorScreen, { g, onRun: (id) => started.push(id) })
}

const settle = () => act(() => new Promise<void>((done) => setTimeout(done, 0)))
const run = async (action: () => unknown) => {
  await act(async () => void action())
  await settle()
}
const el = (id: string) => document.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const said = (id: string) => el(id)?.textContent ?? ''
const press = (id: string) => run(() => el(id)!.click())
const pressSaveAndRun = async () => {
  el('editor-save-run')!.focus()
  await press('editor-save-run')
}
const answerWith = (body: object) => () => ({ status: 200, body: { ...body, hash: disk.hash } })
const held = () => {
  let release!: (a: Answer) => void
  const wait = new Promise<Answer>((r) => (release = r))
  return { wait: () => wait, release: (a: Answer) => run(() => release(a)) }
}
const type = (line: string) => run(() => g.type(`${g.doc!.draft}# ${line}\n`))
/** The pause after typing, then the engine's answer. */
const checked = () => vi.waitFor(async () => {
  await settle()
  expect(el('editor-save-run')!.hasAttribute('disabled')).toBe(false)
})

beforeEach(async () => {
  disk = { hash: opened.hash, text: opened.text, version: opened.version }
  runs = []
  started = []
  asked = 0
  saves = 0
  answer = answerWith(audit)
  saveAnswer = null
  openAnswer = null
  startAnswer = () => ({ status: 202, body: { run_id: 'r1' } })
  localStorage.clear()
  const lost: ((grants: string[]) => void)[] = []
  const states: ((s: EngineStateName) => void)[] = []
  lose = () => lost.forEach((l) => l(['g']))
  engine = (s) => states.forEach((l) => l(s))
  Object.assign(window, {
    tarmind: {
      request: async (method: string, path: string, body: never) => request(method, path, body),
      openGraph: async () => ({ ok: true, grant: 'g', label: 'permissions.yaml' }),
      recentGraphs: async () => [],
      touchRecent: async () => true,
      closeGraph: async () => true,
      onEngineState: (l: (s: EngineStateName) => void) => (states.push(l), () => undefined),
      onGraphsLost: (l: (grants: string[]) => void) => (lost.push(l), () => undefined),
    },
  })
  host = document.body.appendChild(document.createElement('div'))
  root = createRoot(host)
  await act(async () => root.render(createElement(StrictMode, null, createElement(Screen))))
  await run(() => g.open())
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

describe('[F3.9c-AC3] Save and run', () => {
  it('saves, shows the permissions of the saved file and starts one run of it only after Start run', async () => {
    await type('mine')
    await checked()
    await pressSaveAndRun()
    expect(saves).toBe(1)
    expect(said('permissions-step-build')).toContain('Only bin/')
    expect(said('run-panel-status')).toBe('Ready to run')
    expect(runs).toEqual([])

    await press('run-panel-start')
    expect(runs).toEqual([{ graph_grant: 'g', inputs: [], graph_version: disk.version }])
    expect(started).toEqual(['r1'])
    expect(el('run-panel')).toBeNull()
  })

  it('shows the same panel as New run', async () => {
    answer = answerWith(enforce)
    await pressSaveAndRun()
    const inEditor = el('permissions-panel')!.innerHTML
    await act(async () => root.render(createElement(NewRun, { onStarted: () => undefined })))
    await press('choose')
    const ids = (html: string) => html.replace(/ id="[^"]*"/g, '')
    expect(ids(el('permissions-panel')!.innerHTML)).toBe(ids(inEditor))
  })

  it('starts one run on a double press of Start run and of Save and run', async () => {
    await run(() => (el('editor-save-run')!.click(), el('editor-save-run')!.click()))
    const start = held()
    startAnswer = start.wait
    await run(() => (el('run-panel-start')!.click(), el('run-panel-start')!.click()))
    await press('run-panel-start')
    expect(said('run-panel-start')).toBe('Starting…')
    await start.release({ status: 202, body: { run_id: 'r1' } })
    expect(runs).toHaveLength(1)
    expect(started).toEqual(['r1'])
  })

  it('sends the run inputs typed in the editor', async () => {
    disk = { ...disk, text: disk.text.replace('inputs: {}', 'inputs: {tag: {type: string}}') }
    const inner = opened.definition
    Object.assign(disk, { definition: { ...inner, inputs: { tag: { type: 'string' } } } })
    await run(() => g.reload())
    const field = el('run-inputs') as HTMLTextAreaElement
    await run(() => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(field, 'tag=v1\n\n')
      field.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await pressSaveAndRun()
    await press('run-panel-start')
    expect(runs[0]!.inputs).toEqual(['tag=v1'])
  })

  it.each(['Cancel', 'Escape'])('%s starts nothing, keeps the saved graph open and gives the focus back', async (how) => {
    await type('mine')
    await checked()
    await pressSaveAndRun()
    expect(document.activeElement).toBe(document.getElementById('run-panel-title'))
    if (how === 'Cancel') await press('run-panel-cancel')
    else await run(() => el('run-panel')!.dispatchEvent(new Event('cancel', { cancelable: true })))
    expect(el('run-panel')).toBeNull()
    expect(runs).toEqual([])
    expect(disk.text).toContain('# mine')
    expect(g.doc?.savedText).toBe(disk.text)
    expect(document.activeElement).toBe(el('editor-save-run'))
  })

  it('has a name and a description', async () => {
    await pressSaveAndRun()
    const named = (attribute: string) => document.getElementById(el('run-panel')!.getAttribute(attribute)!)!.textContent
    expect(named('aria-labelledby')).toBe('Run permissions.yaml')
    expect(named('aria-describedby')).toContain('Nothing runs until you press Start run.')
  })

  it('Ctrl+Enter goes through the panel, and does nothing more while it is open', async () => {
    const shortcut = () => run(() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true })))
    await shortcut()
    expect(el('run-panel')).not.toBeNull()
    await shortcut()
    expect(asked).toBe(1)
    expect(runs).toEqual([])
  })

  it.each([
    ['a conflict', { status: 409, body: { error: { code: 'conflict' }, current_hash: 'other' } }, 'conflict-banner'],
    ['a failure', { status: 500, body: { error: { code: 'write_failed', message: 'disk full' } } }, 'editor-error'],
  ])('shows no panel and starts nothing when the save ends in %s', async (_name, refusal, banner) => {
    await type('mine')
    await checked()
    saveAnswer = () => refusal
    await pressSaveAndRun()
    expect(el(banner)).not.toBeNull()
    expect(el('run-panel')).toBeNull()
    expect([asked, runs]).toEqual([0, []])
  })

  it('starts at once on an engine without the route, once', async () => {
    answer = null
    await pressSaveAndRun()
    expect(runs).toHaveLength(1)
    expect(started).toEqual(['r1'])
    expect(el('run-panel')).toBeNull()
  })

  it('shows a predicted refusal and still starts', async () => {
    answer = answerWith(enforce)
    await pressSaveAndRun()
    expect(said('run-panel-status')).toContain('The engine would refuse this run')
    expect(said('permission-blockers')).toContain('cannot be enforced on this machine')
    await press('run-panel-start')
    expect(runs).toHaveLength(1)
  })

  it('starts while the answer is awaited; the late answer starts nothing more', async () => {
    const late = held()
    answer = late.wait
    await pressSaveAndRun()
    expect(said('run-panel-status')).toBe('Checking…')
    expect(said('permissions-unread')).toContain('Reading')
    await press('run-panel-start')
    await late.release({ status: 404, body: null })
    expect(runs).toHaveLength(1)
  })

  it('a panel closed before the engine says that it has no route starts nothing', async () => {
    const late = held()
    answer = late.wait
    await pressSaveAndRun()
    await press('run-panel-cancel')
    await late.release({ status: 404, body: null })
    expect(runs).toEqual([])
  })

  it('a failed answer can be asked for again and does not stop the start', async () => {
    answer = () => ({ status: 500, body: {} })
    await pressSaveAndRun()
    expect(said('permissions-unread')).toContain('could not be read')
    answer = answerWith(audit)
    await press('permissions-retry')
    expect(el('permissions-step-build')).not.toBeNull()
    await press('run-panel-start')
    expect(runs).toHaveLength(1)
  })

  it('says why the engine refused the start, in the editor', async () => {
    startAnswer = () => ({ status: 409, body: { error: { code: 'graph_changed', message: 'the graph file changed since it was reviewed' } } })
    await pressSaveAndRun()
    await press('run-panel-start')
    expect(el('run-panel')).toBeNull()
    expect(said('editor-error')).toContain('the graph file changed since it was reviewed')
    expect(started).toEqual([])
    expect(document.activeElement).toBe(el('editor-save-run'))
  })
})

describe('[F3.9c-AC3] while the panel is open', () => {
  const changeOnDisk = () => (disk = { hash: 'outside', text: `${opened.text}# outside\n`, version: 'outside version' })
  const focusWindow = () => run(() => window.dispatchEvent(new Event('focus')))

  it('a file changed before the answer is never shown as the saved one; Retry reads it and starts that version', async () => {
    changeOnDisk()
    await pressSaveAndRun()
    expect(said('run-panel-status')).toContain('changed on disk')
    expect(el('permissions-step-build')).toBeNull()
    await press('permissions-retry')
    expect(said('run-panel-status')).toBe('Ready to run')
    expect(el('permissions-step-build')).not.toBeNull()
    expect(g.doc?.draft).toBe(disk.text)
    await press('run-panel-start')
    expect(runs).toEqual([expect.objectContaining({ graph_version: 'outside version' })])
  })

  it('a file the editor read again under the panel is not started as the one shown', async () => {
    await pressSaveAndRun()
    changeOnDisk()
    await focusWindow()
    expect(g.doc?.savedHash).toBe('outside')
    expect(said('run-panel-status')).toContain('changed on disk')
    expect(el('permissions-step-build')).toBeNull()
    await press('run-panel-start')
    expect(runs).toEqual([])
    expect(said('editor-error')).toContain('the graph file changed since its permissions were shown')
  })

  it('Retry after such a change shows the version now in the editor', async () => {
    await pressSaveAndRun()
    changeOnDisk()
    await focusWindow()
    await press('permissions-retry')
    expect(said('run-panel-status')).toBe('Ready to run')
    await press('run-panel-start')
    expect(runs).toEqual([expect.objectContaining({ graph_version: 'outside version' })])
  })

  it('sends the version shown when the file changes unseen, so the engine can refuse it', async () => {
    await pressSaveAndRun()
    changeOnDisk()
    await press('run-panel-start')
    expect(runs).toEqual([expect.objectContaining({ graph_version: opened.version })])
  })

  it('a change of the draft is said, and the run is still the saved file shown', async () => {
    await pressSaveAndRun()
    await type('late')
    expect(said('run-panel-unsaved')).toContain('This run uses the saved file')
    await press('run-panel-start')
    expect(runs).toEqual([expect.objectContaining({ graph_version: opened.version })])
  })

  it('offers no Retry that would drop unsaved changes', async () => {
    await pressSaveAndRun()
    await type('late')
    changeOnDisk()
    await focusWindow()
    expect(said('run-panel-status')).toContain('changed on disk')
    expect(el('permissions-retry')).toBeNull()
    await press('run-panel-cancel')
    expect(el('conflict-banner')).not.toBeNull()
    expect(g.doc?.draft).toContain('# late')
  })

  it('a graph cut off from its file closes the panel and says so; nothing starts', async () => {
    await pressSaveAndRun()
    await run(() => lose())
    expect(el('run-panel')).toBeNull()
    expect(el('graph-disconnected')).not.toBeNull()
    expect(runs).toEqual([])
  })

  it('a restarted engine is asked again and nothing starts by itself', async () => {
    await pressSaveAndRun()
    answer = answerWith(enforce)
    await run(() => engine('running'))
    expect(said('run-panel-status')).toContain('The engine would refuse this run')
    answer = null // an engine without the route, after an answer was shown
    await run(() => engine('running'))
    expect(el('run-panel-start')).not.toBeNull()
    expect(runs).toEqual([])
  })
})

describe('[F3.9c-AC3] an attempt that is over', () => {
  const changeOnDisk = () => (disk = { hash: 'outside', text: `${opened.text}# outside\n`, version: 'outside version' })
  const focusWindow = () => run(() => window.dispatchEvent(new Event('focus')))
  const onDisk = () => ({ status: 200, body: { ...opened, ...disk } })
  const savedNow = () => ({ status: 200, body: { hash: 'saved late' } })
  const shortcut = () => run(() => window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true, cancelable: true })))
  /** The panel says "changed on disk", and Retry waits for the file. */
  const retryHeld = async () => {
    changeOnDisk()
    await pressSaveAndRun()
    const read = held()
    openAnswer = read.wait
    await press('permissions-retry')
    return read
  }

  it.each(['Cancel', 'Escape'])('%s while Retry reads the file: the late answer opens no panel and starts nothing', async (how) => {
    const read = await retryHeld()
    if (how === 'Cancel') await press('run-panel-cancel')
    else await run(() => el('run-panel')!.dispatchEvent(new Event('cancel', { cancelable: true })))
    expect(document.activeElement).toBe(el('editor-save-run'))
    answer = null // the engine lacks the route by now: a panel that opened would start at once
    await read.release(onDisk())
    await settle()
    expect(el('run-panel')).toBeNull()
    expect(runs).toEqual([])
  })

  it('a late answer drops nothing typed after Cancel and reports nothing', async () => {
    const read = await retryHeld()
    await press('run-panel-cancel')
    await type('mine')
    await read.release({ status: 500, body: { error: { code: 'read_failed', message: 'unreadable' } } })
    expect(g.doc?.draft).toContain('# mine')
    expect(el('editor-error')).toBeNull()
  })

  it('a late answer does not replace the panel of a later Save and run', async () => {
    const read = await retryHeld()
    await press('run-panel-cancel')
    openAnswer = null
    await pressSaveAndRun()
    await press('permissions-retry')
    expect(said('run-panel-status')).toBe('Ready to run')
    await read.release({ status: 500, body: { error: { code: 'read_failed', message: 'unreadable' } } })
    expect(said('run-panel-status')).toBe('Ready to run')
  })

  it('Start run does nothing while Retry reads the file, and starts the version read after it', async () => {
    const read = await retryHeld()
    expect(el('run-panel-start')!.getAttribute('aria-disabled')).toBe('true')
    expect(said('run-panel-status')).toBe('Checking…')
    await press('run-panel-start')
    expect(el('editor-error')).toBeNull()
    await read.release(onDisk())
    expect(said('run-panel-status')).toBe('Ready to run')
    expect(runs).toEqual([])
    await press('run-panel-start')
    expect(runs).toEqual([expect.objectContaining({ graph_version: 'outside version' })])
  })

  it('a file that Retry cannot read closes the panel and says so', async () => {
    const read = await retryHeld()
    await read.release({ status: 500, body: { error: { code: 'read_failed', message: 'unreadable' } } })
    expect(el('run-panel')).toBeNull()
    expect(said('editor-error')).toContain('unreadable')
  })

  it('Retry moves the focus to the heading', async () => {
    changeOnDisk()
    await pressSaveAndRun()
    el('permissions-retry')!.focus()
    await press('permissions-retry')
    expect(el('permissions-retry')).toBeNull()
    expect(document.activeElement).toBe(document.getElementById('run-panel-title'))
  })

  it('a leave question asked during the save comes first: no panel, and it can still be answered', async () => {
    await type('mine')
    await checked()
    const save = held()
    saveAnswer = save.wait
    await pressSaveAndRun()
    await run(() => g.close())
    expect(el('leave-prompt')).not.toBeNull()
    answer = null
    await save.release(savedNow())
    await settle()
    expect([el('run-panel'), runs]).toEqual([null, []])
    await press('leave-cancel')
    expect([el('run-panel'), runs]).toEqual([null, []])
    expect(g.doc?.savedHash).toBe('saved late')
  })

  it('a leave question already answered with Cancel when the save ends has ended the attempt too', async () => {
    await type('mine')
    await checked()
    const save = held()
    saveAnswer = save.wait
    await pressSaveAndRun()
    await run(() => g.close())
    await press('leave-cancel')
    await save.release(savedNow())
    expect([el('run-panel'), asked, runs]).toEqual([null, 0, []])
  })

  it('a graph left during the save opens no panel and starts nothing', async () => {
    await type('mine')
    await checked()
    const save = held()
    saveAnswer = save.wait
    await pressSaveAndRun()
    await run(() => g.close())
    await press('leave-discard')
    answer = null
    await save.release(savedNow())
    expect(el('editor-empty')).not.toBeNull()
    expect([el('run-panel'), runs]).toEqual([null, []])
  })

  it('Save and run is off while the leave question is open: nothing is saved, and the question stays', async () => {
    await type('mine')
    await checked()
    await run(() => g.close())
    const button = el('editor-save-run')!
    expect(button.getAttribute('aria-disabled')).toBe('true')
    expect(document.getElementById(button.getAttribute('aria-describedby')!)!.textContent).toBe('You have unsaved changes.')
    await pressSaveAndRun()
    await shortcut()
    expect([saves, asked, runs]).toEqual([0, 0, []])
    expect(el('leave-prompt')).not.toBeNull()
    await press('leave-cancel')
    await pressSaveAndRun()
    expect([saves, said('run-panel-status')]).toEqual([1, 'Ready to run'])
  })

  it('a conflict left open shows no panel, also when the draft is the saved text again', async () => {
    await type('mine')
    changeOnDisk()
    await focusWindow()
    expect(el('conflict-banner')).not.toBeNull()
    await run(() => g.undo())
    await checked()
    expect(g.doc?.draft).toBe(g.doc?.savedText)
    await pressSaveAndRun()
    expect(el('run-panel')).toBeNull()
    expect(el('conflict-banner')).not.toBeNull()
    expect([asked, runs]).toEqual([0, []])
  })

  it('a change only the engine noticed brings the conflict banner when the draft has unsaved changes', async () => {
    const late = held()
    answer = late.wait
    await pressSaveAndRun()
    await type('late')
    changeOnDisk()
    await late.release(answerWith(audit)())
    await settle()
    expect(said('run-panel-status')).toContain('changed on disk')
    expect(said('run-panel-conflict')).toContain('Press Cancel to choose')
    expect(el('permissions-retry')).toBeNull()
    await press('run-panel-cancel')
    expect(el('conflict-banner')).not.toBeNull()
    expect(g.doc?.draft).toContain('# late')
  })

  it('unsaved changes stay when Retry reads another version', async () => {
    const late = held()
    answer = late.wait
    await pressSaveAndRun()
    await type('late')
    // The file is the saved one when the editor looks, and another one when Retry reads it.
    await late.release({ status: 200, body: { ...audit, hash: 'outside' } })
    changeOnDisk()
    await press('permissions-retry')
    expect(g.doc?.conflict).toEqual({ kind: 'changed', currentHash: 'outside' })
    expect(g.doc?.draft).toContain('# late')
    expect(el('permissions-retry')).toBeNull()
  })
})
