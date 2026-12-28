// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FieldControl } from '../src/editor/inspector/FieldControl'
import { useEdits, type Edits } from '../src/editor/inspector/useEdits'
import { I18nProvider } from '../src/i18n/context'
import type { FieldDescriptor } from '../src/editor/types'
import type { GraphDocument } from '../src/editor/useGraphDocument'

// Which inspector and card fields count as unsaved while they hold text (F2.1 requirement 18).

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

let root: Root
beforeEach(() => {
  document.body.innerHTML = '<div id="root"></div>'
  root = createRoot(document.getElementById('root')!)
})
afterEach(async () => {
  await act(async () => root.unmount())
})

async function typeAndLeave(input: HTMLInputElement, text: string) {
  await act(async () => {
    input.focus()
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, text)
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await act(async () => input.blur())
}

const render = (field: Partial<FieldDescriptor>, value: unknown, onCommit: () => unknown) =>
  act(async () =>
    root.render(
      createElement(I18nProvider, {
        locale: 'en',
        children: createElement(FieldControl, { field: { id: 'x.f', key: 'f', ...field } as FieldDescriptor, value: value as never, present: true, inputs: {}, diags: [], readOnly: false, onCommit }),
      }),
    ),
  )

describe('a value the form refuses stays in its field, unsaved, with the reason', () => {
  it('a whole number that is none', async () => {
    const commit = vi.fn()
    await render({ kind: 'int' }, 3, commit)
    const input = document.querySelector('input')!
    await typeAndLeave(input, 'abc')
    expect(commit).not.toHaveBeenCalled()
    expect(input.value).toBe('abc')
    expect(input.hasAttribute('data-unsaved')).toBe(true)
    expect(document.querySelector('[data-testid="field-local-error"]')).not.toBeNull()
  })

  it('a map key another row has', async () => {
    const commit = vi.fn()
    await render({ kind: 'map' }, { a: '1', b: '2' }, commit)
    const key = document.querySelectorAll('input')[2]!
    await typeAndLeave(key, 'a')
    expect(commit).not.toHaveBeenCalled()
    expect(key.value).toBe('a')
    expect(key.hasAttribute('data-unsaved')).toBe(true)
    expect(document.querySelector('[data-testid="field-local-error"]')).not.toBeNull()
  })
})

describe('what an edit answers', () => {
  it('tells a dropped edit from a refused one, and counts a refused preview of typed text', async () => {
    const g = {
      applyOps: vi.fn(async () => ({ ok: false, message: 'changed', stale: true })),
      previewOps: vi.fn(async () => ({ ok: false, refused: true, message: 'no' })),
    } as unknown as GraphDocument
    let edits!: Edits
    const Probe = () => {
      edits = useEdits(g, { nodes: {} } as never, 'a')
      return null
    }
    await act(async () => root.render(createElement(Probe)))
    let applied: unknown
    await act(async () => void (applied = await edits.apply([], 'w')))
    expect(applied).toBe('kept')
    await act(async () => void (await edits.intend([], 'w')))
    expect(g.previewOps).toHaveBeenCalledWith([], { typed: true })
  })
})

const source = (file: string) => readFileSync(join(__dirname, '..', 'src', 'editor', file), 'utf8')

describe('new-entry fields are marked', () => {
  it.each([
    ['inspector/PortsSection.tsx', 1],
    ['inspector/LoopSection.tsx', 1],
    ['inspector/FieldControl.tsx', 3],
    ['GraphInputsCard.tsx', 1],
    ['GraphOutputsCard.tsx', 1],
  ])('%s', (file, count) => {
    expect(source(file).match(/<(input|select) data-entry /g)).toHaveLength(count)
  })
})
