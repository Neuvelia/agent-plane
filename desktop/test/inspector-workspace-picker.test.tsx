// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import nodeTypes from './fixtures/node-types.json'
import type { DocState } from '../src/editor/doc'
import { Inspector } from '../src/editor/inspector/Inspector'
import type { Definition, NodeTypeDescriptor, Op } from '../src/editor/types'
import type { ApplyResult, GraphDocument } from '../src/editor/useGraphDocument'
import { I18nProvider } from '../src/i18n/context'
import type { RepositoryEntry } from '../src/types'

// F2.13 requirement 10 / AC7 (inspector half): "Choose from repository list" on the Agent workspace
// applies one set_config with the listed root; the control exists nowhere else.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const cat = nodeTypes as unknown as Record<string, NodeTypeDescriptor>
const ROOT_A = 'C:\\work\\alpha'
const ROOT_B = 'C:\\work\\beta'
const ROOT_C = 'C:\\work\\gamma'
const entries: RepositoryEntry[] = [
  { id: 'r1', label: 'alpha', status: 'ready', path: ROOT_A },
  { id: 'r2', label: 'beta', status: 'missing', path: ROOT_B },
  { id: 'r3', label: 'gamma', status: 'ready', path: ROOT_C },
]

const def: Definition = {
  id: 'g',
  nodes: {
    work: { type: 'agent', config: { adapter: 'codex', workspace: ROOT_A, task: 'do it' } },
    build: { type: 'shell', config: { command: 'make', cwd: ROOT_A } },
    scope: { type: 'gate', inputs: { f: { type: 'json', required: true } }, config: { check_id: 's', kind: 'changed_files_scope', changed_files_scope: { workspace: ROOT_A, allowed_paths: ['src/'] } } },
  },
  edges: [],
  outputs: {},
}

let root: Root
let host: HTMLDivElement
const sent: Op[][] = []
const calls: unknown[][] = []
const g = {
  applyOps: async (ops: Op[]): Promise<ApplyResult> => {
    sent.push(ops)
    return { ok: true, results: [] }
  },
} as unknown as GraphDocument

function setBridge(items: RepositoryEntry[]) {
  ;(window as unknown as { agentplane: unknown }).agentplane = {
    repositories: async (...args: unknown[]) => {
      calls.push(args)
      return { items, notice: null }
    },
  }
}

async function show(nodeId: string, items = entries) {
  setBridge(items)
  const doc = { analysis: { status: 'ready', diagnostics: [], stale: false, definition: def, nodeTypes: cat, nodeInfo: { [nodeId]: { known_type: true, advanced: [], independent_of: [] } } } } as unknown as DocState
  await act(async () =>
    root.render(
      <I18nProvider locale="en">
        <Inspector g={g} doc={doc} nodeId={nodeId} readOnly={false} onRenamed={() => undefined} />
      </I18nProvider>,
    ),
  )
  await act(async () => {})
}

beforeEach(() => {
  sent.length = 0
  calls.length = 0
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const select = () => host.querySelector<HTMLSelectElement>('[data-testid="workspace-picker-select"]')

describe('Agent workspace repository choice [F2.13-AC7]', () => {
  it('[F2.13-AC7] choosing a ready entry applies exactly one set_config with its root', async () => {
    await show('work')
    const s = select()!
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(s, ROOT_C)
      s.dispatchEvent(new Event('change', { bubbles: true }))
    })
    expect(sent).toEqual([[{ op: 'set_config', node: 'work', path: ['workspace'], value: ROOT_C }]])
  })

  it('[F2.13-AC7] [F2.13-AC5] non-ready entries are listed disabled and ready ones are not', async () => {
    await show('work')
    const opts = [...select()!.querySelectorAll('option')].filter((o) => o.value)
    expect(opts.map((o) => [o.value, o.disabled])).toEqual([
      [ROOT_A, false],
      [ROOT_B, true],
      [ROOT_C, false],
    ])
    expect(opts[1]!.textContent).toContain('Missing')
    expect(sent).toEqual([])
  })

  it('[F2.13-AC7] an empty list says so and offers no choice', async () => {
    await show('work', [])
    expect(select()).toBeNull()
    expect(host.querySelector('[data-testid="workspace-picker-empty"]')!.textContent).toBe('No repositories yet. Add one in Settings → Repositories.')
  })

  it('[F2.13-AC7] shows the entry label when the value is a listed root, and not otherwise', async () => {
    await show('work')
    expect(host.querySelector('[data-testid="workspace-picker-from"]')!.textContent).toContain('alpha')
    await act(async () => root.render(<></>))
    await show('work', [{ id: 'r9', label: 'other', status: 'ready', path: ROOT_B }])
    expect(host.querySelector('[data-testid="workspace-picker-from"]')).toBeNull()
  })

  it('[F2.13-AC7] typing a path by hand still commits as one edit', async () => {
    await show('work')
    const input = host.querySelector<HTMLInputElement>('[data-testid="field-agent.config.workspace"] input')!
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(input, ROOT_B)
      input.dispatchEvent(new Event('input', { bubbles: true }))
      input.dispatchEvent(new FocusEvent('focusout', { bubbles: true }))
    })
    expect(sent).toEqual([[{ op: 'set_config', node: 'work', path: ['workspace'], value: ROOT_B }]])
  })

  it('[F2.13-AC7] the control is absent on Shell cwd and on other Agent fields', async () => {
    await show('build')
    expect(host.querySelector('[data-testid="workspace-picker"]')).toBeNull()
    await act(async () => root.render(<></>))
    await show('scope')
    expect(host.querySelector('[data-testid="workspace-picker"]')).toBeNull()
    await act(async () => root.render(<></>))
    await show('work')
    const pickers = host.querySelectorAll('[data-testid="workspace-picker"]')
    expect(pickers).toHaveLength(1)
    expect(host.querySelector('[data-testid="field-agent.config.workspace"] [data-testid="workspace-picker"]')).not.toBeNull()
  })

  it('[F2.13-AC7] choosing the root the field already has sends no edit', async () => {
    await show('work')
    const s = select()!
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')!.set!.call(s, ROOT_A)
      s.dispatchEvent(new Event('change', { bubbles: true }))
    })
    expect(sent).toEqual([])
  })

  it('[F2.13-AC7] a value that is a non-ready listed root is shown with its status', async () => {
    await show('work', [{ id: 'r1', label: 'alpha', status: 'missing', path: ROOT_A }])
    expect(host.querySelector('[data-testid="workspace-picker-from"]')!.textContent).toBe('from your repository list: alpha (Missing)')
  })

  it('[F2.13-AC7] repositories() takes no argument', async () => {
    await show('work')
    expect(calls.length).toBeGreaterThan(0)
    expect(calls.every((a) => a.length === 0)).toBe(true)
  })

  it('[F2.13-AC7] window focus re-reads the list', async () => {
    await show('work', [])
    expect(select()).toBeNull()
    setBridge(entries)
    await act(async () => {
      window.dispatchEvent(new Event('focus'))
    })
    expect(select()).not.toBeNull()
  })

  it('[F2.13-AC7] a failed reload keeps the last good list', async () => {
    await show('work')
    ;(window as unknown as { agentplane: unknown }).agentplane = { repositories: async () => Promise.reject(new Error('engine down')) }
    await act(async () => {
      window.dispatchEvent(new Event('focus'))
    })
    expect([...select()!.querySelectorAll('option')].filter((o) => o.value)).toHaveLength(3)
  })

  it('[F2.13-AC7] an answer overtaken by a later reload is dropped', async () => {
    await show('work')
    let releaseStale: (v: { items: RepositoryEntry[]; notice: null }) => void = () => undefined
    const answers = [
      new Promise<{ items: RepositoryEntry[]; notice: null }>((r) => (releaseStale = r)),
      Promise.resolve({ items: [entries[2]!], notice: null }),
    ]
    ;(window as unknown as { agentplane: unknown }).agentplane = { repositories: () => answers.shift()! }
    await act(async () => {
      window.dispatchEvent(new Event('focus'))
      window.dispatchEvent(new Event('focus'))
    })
    await act(async () => releaseStale({ items: [], notice: null }))
    expect([...select()!.querySelectorAll('option')].filter((o) => o.value).map((o) => o.value)).toEqual([ROOT_C])
  })
})
