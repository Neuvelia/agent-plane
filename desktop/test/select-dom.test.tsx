// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { AddBindingForm } from '../src/editor/AddBindingForm'
import type { Definition, Op } from '../src/editor/types'
import type { ApplyResult, GraphDocument } from '../src/editor/useGraphDocument'
import { I18nProvider } from '../src/i18n/context'

// F2.3b review finding 1: the select typed for a json source must never travel with a
// source of another type, neither in the list_connections preview nor in the operation.

declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const def: Definition = {
  id: 'select',
  inputs: { config: { type: 'json' }, title: { type: 'string' } },
  nodes: { c: { type: 'shell', inputs: { name: { type: 'string' } } } },
  edges: [],
  outputs: {},
}

let root: Root
let host: HTMLDivElement
const sent: Op[][] = []
const doc = {
  applyOps: async (ops: Op[]): Promise<ApplyResult> => {
    sent.push(ops)
    return { ok: true, results: [{ index: 0, op: ops[0]!.op, query: { ok: true, options: [{ ref: 'c.inputs.name', type: 'string', required: false, ok: true }] } }] }
  },
} as unknown as GraphDocument

beforeEach(() => {
  sent.length = 0
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

// React tracks a controlled input's value; set it through the native setter so onChange fires.
function type(input: HTMLInputElement | HTMLSelectElement, value: string) {
  const proto = input instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype
  Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(input, value)
  input.dispatchEvent(new Event(input instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
}

const flush = () => act(async () => {})

describe('Add binding select (F2.3b)', () => {
  it('drops the select when the source changes to one that is not json', async () => {
    act(() =>
      root.render(
        <I18nProvider locale="en">
          <AddBindingForm g={doc} def={def} onChanged={() => undefined} onCancel={() => undefined} />
        </I18nProvider>,
      ),
    )
    const source = host.querySelector<HTMLSelectElement>('[data-testid="binding-source"]')!
    await act(async () => type(source, 'inputs.config'))
    const field = host.querySelector<HTMLInputElement>('[data-testid="add-binding-select"]')!
    await act(async () => type(field, '/name'))
    await act(async () => field.dispatchEvent(new FocusEvent('focusout', { bubbles: true })))
    expect(sent.at(-1)).toEqual([{ op: 'list_connections', from: 'inputs.config', select: '/name' }])

    await act(async () => type(source, 'inputs.title'))
    await flush()
    expect(host.querySelector('[data-testid="add-binding-select"]')).toBeNull()
    expect(sent.at(-1)).toEqual([{ op: 'list_connections', from: 'inputs.title' }])
  })
})
