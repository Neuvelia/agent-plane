// @vitest-environment jsdom
import { act, useState } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { fromNew } from '../src/editor/doc'
import { GraphCanvas } from '../src/editor/GraphCanvas'
import { useSelection } from '../src/editor/selection'
import type { Definition, NodeTypeDescriptor, Op } from '../src/editor/types'
import type { GraphDocument } from '../src/editor/useGraphDocument'
import types from './fixtures/node-types.json'

// When an open step menu (F2.1b requirement 5) stays and when it closes, on the real canvas.

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

const step = { type: 'shell', config: { command: 'true' } }
const start = { nodes: { a: step, b: step }, edges: [], outputs: {}, metadata: { layout: { nodes: { a: { x: 900, y: 700 }, b: { x: 0, y: 0 } } } } } as unknown as Definition

let root: Root
let sent: Op[][]
/** Lets the engine answer the add_node batch it is holding. */
let answerAdd: () => void

function Harness() {
  const [def, setDef] = useState(start)
  const selection = useSelection(def, 'g')
  const base = fromNew('g', 'a.yaml', '')
  const doc = { ...base, analysis: { ...base.analysis, definition: def, nodeTypes: types as unknown as Record<string, NodeTypeDescriptor> } }
  const applyOps = async (ops: Op[]) => {
    sent.push(ops)
    const add = ops[0]!
    if (add.op === 'add_node') {
      await new Promise<void>((resolve) => (answerAdd = resolve))
      setDef((d) => ({ ...d, nodes: { ...d.nodes, [add.id]: step } }) as unknown as Definition)
    }
    return { ok: true, results: [] }
  }
  return <GraphCanvas g={{ applyOps } as unknown as GraphDocument} doc={doc} focusReq={null} selection={selection} onYaml={() => undefined} />
}

const el = (testId: string) => document.querySelector<HTMLElement>(`[data-testid="${testId}"]`)
const click = (testId: string) => act(async () => el(testId)!.click())
const menuOpen = () => el('step-menu')?.classList.contains('open') ?? false
const view = () => document.querySelector<HTMLElement>('.react-flow__viewport')!.style.transform

beforeEach(async () => {
  sent = []
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  root = createRoot(document.body.appendChild(document.createElement('div')))
  await act(async () => root.render(<Harness />))
})
afterEach(async () => {
  await act(async () => root.unmount())
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})

it('stays open while Find moves the view', async () => {
  await click('find-step')
  const before = view()
  await act(async () => {
    el('list-node-a')!.click()
    el('step-menu-a')!.click() // in the same task, so before the move starts
  })
  await act(() => vi.waitFor(() => expect(view()).not.toBe(before)))
  expect(menuOpen()).toBe(true)
})

it('closes when a person zooms with the wheel over the minimap', async () => {
  await click('minimap-toggle')
  await click('step-menu-a')
  expect(menuOpen()).toBe(true)
  await act(async () => document.querySelector('.react-flow__minimap-svg')!.dispatchEvent(new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true })))
  expect(menuOpen()).toBe(false)
})

it('opens on a step that is not selected, from its button and on right-click', async () => {
  await click('step-menu-a')
  expect(menuOpen()).toBe(true)
  await act(async () => el('node-b')!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true })))
  expect(menuOpen()).toBe(true)
  await click('op-delete')
  expect(sent).toEqual([[{ op: 'remove_node', id: 'b' }]])
})

it('closes when a step added meanwhile takes the selection, and never acts on that step', async () => {
  await click('add-step')
  await click('add-shell')
  await click('step-menu-a')
  expect(menuOpen()).toBe(true)
  await act(async () => answerAdd())
  expect(el('node-shell_1')).not.toBeNull()
  expect(menuOpen()).toBe(false)
  await click('op-delete') // still on screen for its exit animation
  expect(sent.flat().map((o) => o.op)).toEqual(['add_node', 'set_layout'])
})
