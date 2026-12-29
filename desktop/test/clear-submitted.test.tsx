// @vitest-environment jsdom
// #548: the answer to an addition must not erase the next entry, typed before it came.
import { act, createElement, type ReactElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import loops from './fixtures/inspector-open-loops.json'
import shell from './fixtures/inspector-open-shell.json'
import { GraphInputsCard } from '../src/editor/GraphInputsCard'
import { GraphOutputsCard } from '../src/editor/GraphOutputsCard'
import { Inspector } from '../src/editor/inspector/Inspector'
import type { Definition } from '../src/editor/types'
import type { DocState } from '../src/editor/doc'
import type { ApplyResult, GraphDocument } from '../src/editor/useGraphDocument'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

let root: Root
let host: HTMLDivElement
/** Additions the engine has not answered. */
let held: ((r: ApplyResult) => void)[]
const g = { applyOps: () => new Promise<ApplyResult>((answer) => held.push(answer)) } as unknown as GraphDocument

beforeEach(() => {
  held = []
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

function inspector(fixture: typeof loops | typeof shell, nodeId: string): ReactElement {
  const doc = { analysis: { status: 'ready', stale: false, diagnostics: [], definition: fixture.definition, nodeTypes: fixture.node_types, nodeInfo: fixture.node_info } } as unknown as DocState
  return createElement(Inspector, { g, doc, nodeId, readOnly: false, onRenamed: () => undefined })
}
const def = shell.definition as unknown as Definition

const field = (selector: string) => host.querySelector<HTMLInputElement | HTMLSelectElement>(selector)!
async function enter(el: HTMLInputElement | HTMLSelectElement, value: string) {
  const proto = el instanceof HTMLInputElement ? HTMLInputElement.prototype : HTMLSelectElement.prototype
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(el, value)
    el.dispatchEvent(new Event(el instanceof HTMLInputElement ? 'input' : 'change', { bubbles: true }))
  })
}
const submit = (el: Element) => act(async () => el.closest('form')!.requestSubmit())
const answer = (ok: boolean) => act(async () => held[0]!(ok ? { ok: true, results: [] } : { ok: false, message: 'no' }))

const forms = [
  { form: 'node port', view: () => inspector(shell, 'build'), name: '[data-testid="add-port-inputs-name"]' },
  { form: 'loop gate input', view: () => inspector(loops, 'status'), name: '[data-testid="section-loop"] input[data-entry]' },
  { form: 'graph input', view: () => createElement(GraphInputsCard, { g, def, readOnly: false }), name: '[data-testid="add-graph-input-name"]' },
]

describe.each(forms)('the $form form', ({ view, name }) => {
  const addFirst = async () => {
    await act(async () => root.render(view()))
    await enter(field(name), 'first')
    await submit(field(name))
    expect(held).toHaveLength(1)
  }

  it('keeps the next name, typed before the answer', async () => {
    await addFirst()
    await enter(field(name), 'second')
    await answer(true)
    expect(field(name).value).toBe('second')
  })

  it('is emptied when nothing was typed since', async () => {
    await addFirst()
    await answer(true)
    expect(field(name).value).toBe('')
  })

  it('keeps the name of an addition that was refused', async () => {
    await addFirst()
    await answer(false)
    expect(field(name).value).toBe('first')
  })
})

describe('the graph output form', () => {
  const name = () => field('[data-testid="add-graph-output-name"]')
  const source = () => field('[data-testid="add-graph-output-source"]')
  let choices: string[]
  const addFirst = async () => {
    await act(async () => root.render(createElement(GraphOutputsCard, { g, def: loops.definition as unknown as Definition, readOnly: false })))
    choices = [...(source() as HTMLSelectElement).options].map((o) => o.value).filter(Boolean)
    await enter(name(), 'first')
    await enter(source(), choices[0]!)
    await submit(name())
  }

  it('keeps the next name and the next source, chosen before the answer', async () => {
    await addFirst()
    await enter(name(), 'second')
    await enter(source(), choices[1]!)
    await answer(true)
    expect([name().value, source().value]).toEqual(['second', choices[1]])
  })

  it('keeps the source of a next output that reads the same one', async () => {
    await addFirst()
    await enter(name(), 'second')
    await answer(true)
    expect([name().value, source().value]).toEqual(['second', choices[0]])
  })

  it('is emptied when nothing was changed since', async () => {
    await addFirst()
    await answer(true)
    expect([name().value, source().value]).toEqual(['', ''])
  })
})
