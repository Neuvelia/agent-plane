// @vitest-environment jsdom
// F2.5 requirement 11: text typed into a field is not lost when the engine gives no verdict on it,
// or cannot because the graph is cut off from its file; it counts as unsaved until it is in the file.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import shell from './fixtures/inspector-open-shell.json'
import { EditorScreen } from '../src/editor/EditorScreen'
import { GraphInputsCard } from '../src/editor/GraphInputsCard'
import { Inspector } from '../src/editor/inspector/Inspector'
import { SelectEditor } from '../src/editor/SelectEditor'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'
import type { EngineStateName } from '../src/types'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, ResizeObserver: class { observe() {} unobserve() {} disconnect() {} } })

const request = vi.fn()
// The fixture's step, with a map whose names are typed (input_env's are picked).
const opened = structuredClone(shell) as typeof shell & { definition: { nodes: { build: { config: Record<string, unknown> } } } }
opened.definition.nodes.build.config.env = { A: '1' }
const binding = { kind: 'edge' as const, from: 'build.outputs.stdout', to: 'report.inputs.text' }
let engine: (s: EngineStateName) => void
let lose: (grants: string[]) => void
let saveBeforeLeave: () => Promise<boolean>
let root: Root
let host: HTMLDivElement
let g: GraphDocument

function Probe({ screen }: { screen: boolean }) {
  g = useGraphDocument()
  if (screen) return createElement(EditorScreen, { g })
  const def = g.doc?.analysis.definition
  if (!g.doc || !def) return null
  return createElement(
    'div',
    null,
    createElement(Inspector, { g, doc: g.doc, nodeId: 'build', permissions: { view: null, pending: false, unsupported: true, retry: () => undefined }, readOnly: false, onRenamed: () => undefined }),
    createElement(GraphInputsCard, { g, def, readOnly: false }),
    createElement(SelectEditor, { g, binding, readOnly: false }),
  )
}

const answerOpen = async (_m: string, path: string) => (path === '/graphs/open' ? { status: 200, body: opened } : { status: 500, body: {} })

beforeEach(async () => {
  request.mockReset().mockImplementation(answerOpen)
  const listeners = new Set<(s: EngineStateName) => void>()
  engine = (s) => listeners.forEach((l) => l(s))
  const lost = new Set<(grants: string[]) => void>()
  lose = (grants) => lost.forEach((l) => l(grants))
  Object.assign(window, {
    tarmind: {
      request,
      openGraph: async () => ({ ok: true, grant: 'g', label: 'a.yaml' }),
      recentGraphs: async () => [],
      closeGraph: async () => true,
      setUnsaved: () => undefined,
      onSaveBeforeLeave: (handler: () => Promise<boolean>) => ((saveBeforeLeave = handler), () => undefined),
      onEngineState: (l: (s: EngineStateName) => void) => (listeners.add(l), () => void listeners.delete(l)),
      onGraphsLost: (l: (grants: string[]) => void) => (lost.add(l), () => void lost.delete(l)),
    },
  })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

const turn = () => act(() => new Promise<void>((r) => setTimeout(r, 0)))
const run = async (action: () => unknown) => {
  await act(async () => void action())
  await turn()
}
async function mount(screen = false) {
  await act(async () => root.render(createElement(Probe, { screen })))
  await run(() => g.open())
}
const cut = () => run(() => (engine('stopped'), engine('starting'), lose(['g']), engine('running')))
const find = (label: string) => host.querySelector<HTMLInputElement>(`[aria-label="${label}"]`)!
const byId = (id: string) => host.querySelector<HTMLInputElement>(`[data-testid="${id}"]`)!
async function type(input: HTMLInputElement, text: string) {
  await act(async () => {
    input.focus()
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, text)
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
}
async function typeAndLeave(input: HTMLInputElement, text: string) {
  await type(input, text)
  await act(async () => input.blur())
  await turn()
}
const submit = (form: HTMLFormElement) => run(() => form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })))

// Every control that commits typed text through the engine.
const FIELDS: [string, () => HTMLInputElement][] = [
  ['a string field', () => host.querySelector<HTMLInputElement>('[data-testid="field-shell.config.command"] input')!],
  ['a list row', () => byId('list-args-0')],
  ['a new list row', () => byId('list-args-add')],
  ['a map key', () => find('Fixed environment: name 1')],
  ['a map value', () => find('Fixed environment: value of A')],
  ['a port name', () => byId('port-name-inputs-target')],
  ['a graph input name', () => byId('graph-input-name-target')],
  ['the step name', () => byId('inspector-rename-input')],
]

describe.each([
  ['the graph is cut off from its file', true, cut],
  ['the engine does not answer', false, async () => void request.mockImplementation(() => Promise.reject(new Error("Error invoking remote method 'ap:request'")))],
])('when %s', (_name, isCut, lose) => {
  it.each(FIELDS)('%s keeps its text, unsaved, with a reason', async (_what, field) => {
    await mount()
    const input = field()
    await type(input, 'typed')
    await lose()
    request.mockClear()
    await act(async () => input.blur())
    // The request is sent after the text is hashed, which takes its own time under load.
    await vi.waitFor(async () => {
      await turn() // outside the check: React drops an update queued in an act that throws
      expect(host.textContent).toMatch(/not applied/i)
    })
    expect(input.value).toBe('typed')
    expect(input.hasAttribute('data-unsaved')).toBe(true)
    expect(host.textContent).toMatch(/not applied/i)
    // A cut graph is not asked about: the engine would only answer "unknown grant".
    if (isCut) {
      expect(request.mock.calls.filter(([, path]) => path === '/graphs/edit')).toEqual([])
      expect(host.textContent).toContain('no longer connected to its file')
    }
  })
})

it('a refusal of the engine still returns the field to the file', async () => {
  await mount()
  request.mockResolvedValue({ status: 422, body: { error: { code: 'refused', message: 'no' }, detail: { message: 'no' } } })
  await typeAndLeave(byId('port-name-inputs-target'), 'typed')
  await vi.waitFor(async () => {
    await turn()
    expect(byId('port-name-inputs-target').value).toBe('target')
  })
})

it('new map and port rows keep what was typed', async () => {
  await mount()
  await cut()
  const form = host.querySelector<HTMLInputElement>('[data-testid="map-env"] input[name="key"]')!.closest('form')!
  await type(form.querySelector<HTMLInputElement>('input[name="key"]')!, 'k')
  const value = form.querySelector<HTMLInputElement>('input[name="value"]')!
  await type(value, 'typed')
  await submit(form)
  expect(value.value).toBe('typed')
  await type(byId('add-port-inputs-name'), 'port')
  await submit(byId('add-port-inputs-name').closest('form')!)
  expect(byId('add-port-inputs-name').value).toBe('port')
})

it('a new map row keeps what was typed when the engine refuses it', async () => {
  await mount()
  request.mockResolvedValue({ status: 422, body: { error: { code: 'refused', message: 'no' }, detail: { message: 'no' } } })
  const control = (n: string) => host.querySelector<HTMLInputElement>(`[data-testid="map-env"] [name="${n}"]`)!
  await type(control('key'), 'K')
  await type(control('value'), 'v')
  await submit(control('key').closest('form')!)
  await vi.waitFor(async () => {
    await turn()
    expect(host.textContent).toMatch(/not applied/i)
  })
  expect([control('key').value, control('value').value]).toEqual(['K', 'v'])
})

describe('a new map row, once the engine took it', () => {
  // Env names are typed; input_env's are picked from the inputs not in the map yet.
  const config = opened.definition.nodes.build.config
  const inputs = (opened.definition.nodes.build as unknown as { inputs: Record<string, unknown> }).inputs
  let answer!: () => void
  /** Adds a row and holds the engine's answer to it; returns the row's two controls. */
  async function add(map: 'env' | 'input_env', name: string) {
    const edited = structuredClone(opened)
    Object.assign(edited.definition.nodes.build.config, { [map]: { ...(config[map] as object), [name]: 'v' } })
    await mount()
    request.mockImplementation((method: string, path: string) =>
      path === '/graphs/edit' ? new Promise((r) => (answer = () => r({ status: 200, body: { ...edited, text: `${shell.text}# ${name}\n` } }))) : answerOpen(method, path),
    )
    const control = (n: string) => host.querySelector<HTMLInputElement>(`[data-testid="map-${map}"] [name="${n}"]`)!
    if (map === 'env') await type(control('key'), name)
    else control('key').value = name
    await type(control('value'), 'v')
    await submit(control('key').closest('form')!)
    await vi.waitFor(() => expect(request.mock.calls.some(([, path]) => path === '/graphs/edit')).toBe(true))
    return control
  }
  const taken = async (map: string, name: string) => {
    await run(() => answer())
    await vi.waitFor(async () => {
      await turn()
      expect(find(`${map}: value of ${name}`)?.value).toBe('v')
    })
  }

  it('is empty again', async () => {
    const control = await add('env', 'K')
    expect(control('key').value).toBe('K')
    await taken('Fixed environment', 'K')
    expect([control('key').value, control('value').value]).toEqual(['', ''])
  })

  it('keeps the next entry begun before the answer', async () => {
    const control = await add('env', 'K')
    await type(control('key'), 'NEXT')
    await type(control('value'), 'next value')
    await taken('Fixed environment', 'K')
    expect([control('key').value, control('value').value]).toEqual(['NEXT', 'next value'])
  })

  it('is empty again when its name was picked, not typed', async () => {
    inputs.second = inputs.third = { type: 'string' }
    try {
      const control = await add('input_env', 'second')
      await taken('Inputs as environment', 'second')
      expect([control('key').value, control('value').value]).toEqual(['', ''])
    } finally {
      delete inputs.second
      delete inputs.third
    }
  })
})

it('a select pointer not applied is unsaved', async () => {
  await mount()
  await type(byId('edge-select-input'), '/a')
  expect(byId('edge-select-input').hasAttribute('data-unsaved')).toBe(true)
})

describe('leaving a graph with text in a field', () => {
  const prompt = () => byId('leave-prompt')
  const field = () => host.querySelector<HTMLInputElement>('input[data-testid="typed"]')!
  async function typedOverACutGraph() {
    await mount(true)
    const input = document.createElement('input')
    input.dataset.testid = 'typed'
    input.setAttribute('data-unsaved', 'true')
    await act(async () => void host.append(input))
    await turn()
  }

  it.each([
    ['Open', () => g.open()],
    ['New', () => g.create()],
    ['Close', () => g.close()],
  ])('%s asks first', async (_name, action) => {
    await typedOverACutGraph()
    await run(action)
    expect(prompt()).not.toBeNull()
    expect(g.doc).not.toBeNull()
  })

  it('Save in the question does not drop it', async () => {
    await typedOverACutGraph()
    await run(() => g.close())
    await run(() => g.saveAndLeave())
    expect(g.doc).not.toBeNull()
    expect(g.error?.message).toContain('not in the graph yet')
    expect(field()).not.toBeNull()
    expect(saveBeforeLeave).toBeTypeOf('function')
  })

  it('the banner counts it, and says Copy text does not include it', async () => {
    await typedOverACutGraph()
    const banner = () => byId('graph-disconnected')
    await cut()
    expect(banner().textContent).toContain('what you typed in a field cannot be added')
    expect(banner().textContent).toContain('choose Discard')
    expect(banner().querySelector('button')).toBeNull()
    await run(() => g.type(shell.text + '# typed\n'))
    expect(banner().textContent).toContain('Copy text does not include what is still typed in a field')
    expect(banner().querySelector('[data-testid="graph-copy"]')).not.toBeNull()
  })

  it('a cut graph is not saved, and says why in words', async () => {
    await mount()
    await run(() => g.type(shell.text + '# typed\n'))
    await cut()
    request.mockClear()
    await run(() => g.save())
    expect(g.error?.message).toBe('this graph is no longer connected to its file.')
    let ready: unknown
    await run(async () => (ready = await g.prepareRun()))
    expect(ready).toBeNull()
    expect(request.mock.calls.filter(([, path]) => path === '/graphs/save' || path === '/runs')).toEqual([])
  })
})
