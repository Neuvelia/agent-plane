// @vitest-environment jsdom
import { createHash } from 'node:crypto'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { I18nProvider } from '../src/i18n/context'
import { agentRepoRows, pendingChanges, pendingOps } from '../src/newRunModel'
import { NewRun } from '../src/NewRun'
import type { Definition } from '../src/editor/types'
import type { RepositoryEntry } from '../src/types'

// F2.13 slice D3: New run names the listed repository of each Agent node and offers
// "Use a repository from your list"; a pick is pending until "Save to graph file".
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const entry = (id: string, label: string, path: string, status: RepositoryEntry['status'] = 'ready'): RepositoryEntry => ({ id, label, status, path })
const REPOS = [entry('a', 'alpha', '/srv/alpha'), entry('b', 'beta', '/srv/beta'), entry('c', 'gone', '/srv/gone', 'missing')]

const fileText = (ws: string, ws2?: string) => `schema_version: 0\nnodes:\n  fix:\n    type: agent\n    config:\n      workspace: ${ws}\n      note: keep\n${ws2 === undefined ? '' : `  second:\n    type: agent\n    config:\n      workspace: ${ws2}\n`}outputs: {}\n`

// The document hash, computed synchronously. WebCrypto's digest answers from Node's thread pool, not
// from the event loop, so a fixed number of `flush` turns raced it under load: the fake bridge and the
// screen's own hash (editor/hash, same contract) use node:crypto so every answer is on the event loop.
const sha = async (t: string) => createHash('sha256').update(t, 'utf8').digest('hex')
vi.mock('../src/editor/hash', () => ({ sha256Hex: async (t: string) => createHash('sha256').update(t, 'utf8').digest('hex') }))
const definitionOf = (text: string): Definition => {
  const nodes: Definition['nodes'] = {}
  for (const m of text.matchAll(/^ {2}(\w+):\n {4}type: agent\n {4}config:\n {6}workspace: (.*)$/gm)) nodes[m[1]!] = { type: 'agent', config: { workspace: m[2]! } }
  return { id: 'g', nodes, edges: [], outputs: {} }
}

/** An in-memory graph file behind the bridge: what is on disk, and every call made. */
function makeBridge(initial: string, repositories: RepositoryEntry[] = REPOS) {
  const disk = { text: initial }
  const calls: { method: string; path: string; body?: Record<string, unknown> }[] = []
  const request = vi.fn(async (method: string, path: string, body?: Record<string, unknown>): Promise<{ status: number; body: unknown }> => {
    calls.push({ method, path, body })
    if (path === '/graphs/open') return { status: 200, body: { text: disk.text, hash: await sha(disk.text), definition: definitionOf(disk.text), diagnostics: [] } }
    if (path === '/graphs/validate') return { status: 200, body: { status: /workspace: \S/.test(disk.text) ? 'valid' : 'invalid', diagnostics: [] } }
    if (path === '/graphs/edit') {
      let text = String(body?.text)
      for (const op of body?.ops as { node: string; value: string }[]) text = text.replace(new RegExp(`(  ${op.node}:\\n    type: agent\\n    config:\\n      workspace: ).*`), `$1${op.value}`)
      return { status: 200, body: { text, hash: await sha(text), definition: definitionOf(text), diagnostics: [] } }
    }
    if (path === '/graphs/save') {
      if (body?.base_hash !== (await sha(disk.text))) return { status: 409, body: { error: { code: 'conflict', message: 'changed' }, current_hash: await sha(disk.text) } }
      disk.text = String(body?.text)
      return { status: 200, body: { hash: await sha(disk.text) } }
    }
    if (path === '/runs') return { status: 202, body: { run_id: 'r1' } }
    return { status: 503, body: {} }
  })
  const agentplane = { request, repositories: async () => ({ items: repositories, notice: null }), openGraph: vi.fn(), openRecentGraph: vi.fn(), recentGraphs: async () => [], closeGraph: async () => true }
  return { disk, calls, agentplane, request }
}

let root: Root
let host: HTMLDivElement
const started = vi.fn()
beforeEach(() => {
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  started.mockReset()
})

const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise<void>((r) => setTimeout(r, 0))))
}
const mount = async (bridge: ReturnType<typeof makeBridge>) => {
  Object.assign(window, { agentplane: bridge.agentplane })
  await act(async () =>
    root.render(
      <I18nProvider locale="en">
        <NewRun onStarted={started} initialGraph={{ grant: 'G', label: 'g.yaml' }} />
      </I18nProvider>,
    ),
  )
  await flush()
}
const q = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
const click = async (id: string) => {
  await act(async () => q(id)!.click())
  await flush()
}
const pick = async (node: string, value: string) => {
  const sel = q(`repo-pick-${node}`) as HTMLSelectElement
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value')?.set?.call(sel, value)
    sel.dispatchEvent(new Event('change', { bubbles: true }))
  })
  await flush()
}
const writes = (b: ReturnType<typeof makeBridge>, path: string) => b.calls.filter((c) => c.path === path)
const runDisabled = () => (q('run') as HTMLButtonElement).disabled

describe('[F2.13-AC7] New run names the listed repository of an Agent node', () => {
  it('shows the label of the entry whose root equals the workspace', async () => {
    await mount(makeBridge(fileText('/srv/alpha')))
    expect(q('repo-row-fix')!.textContent).toContain('Agent fix writes into alpha (from your repository list)')
    expect(q('repo-pick-fix')).toBeNull()
  })

  it('warns when the workspace is not listed (a failed check since F2.14 requirement 9), and offers ready entries and shows the others disabled', async () => {
    await mount(makeBridge(fileText('/work/repo')))
    const row = q('repo-row-fix')!
    expect(row.textContent).toContain('not in your repository list')
    expect(row.dataset.tone).toBe('bad')
    const options = [...(q('repo-pick-fix') as HTMLSelectElement).options].map((o) => o.textContent)
    expect(options).toEqual(['Use a repository from your list', 'alpha', 'beta', 'gone (Missing)'])
    expect([...(q('repo-pick-fix') as HTMLSelectElement).options].filter((o) => o.disabled).map((o) => o.value)).toEqual(['/srv/gone'])
  })

  it('compares by exact string: a trailing slash is not the listed root', async () => {
    await mount(makeBridge(fileText('/srv/alpha/')))
    expect(q('repo-row-fix')!.textContent).toContain('not in your repository list')
  })
})

describe('[F2.13-AC11] pending change and Save to graph file', () => {
  it('a pick changes nothing on disk, sends nothing, keeps Run disabled; Cancel discards it', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    // The unlisted workspace already blocks Run (F2.14 requirement 9); the pick makes Run point at the pending change.
    expect(q('run')!.getAttribute('aria-describedby')).toBe(q('repo-row-fix')!.id)
    const before = b.disk.text
    await pick('fix', '/srv/beta')
    expect(q('repo-change')!.textContent).toBe('nodes.fix.config.workspace: /work/repo → /srv/beta')
    expect(b.disk.text).toBe(before)
    expect(writes(b, '/graphs/edit')).toHaveLength(0)
    expect(writes(b, '/graphs/save')).toHaveLength(0)
    expect(runDisabled()).toBe(true)
    expect(q('run')!.getAttribute('aria-describedby')).toBe(q('repo-pending')!.id)
    await click('repo-cancel')
    expect(q('repo-pending')).toBeNull()
    expect(q('run')!.getAttribute('aria-describedby')).toBe(q('repo-row-fix')!.id)
    expect(b.disk.text).toBe(before)
    expect(writes(b, '/graphs/save')).toHaveLength(0)
  })

  it('Save sends one set_config then one save with the last-seen hash, changes only the workspace value, re-validates, starts no run', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    const before = b.disk.text
    const seen = await sha(before)
    const validations = writes(b, '/graphs/validate').length
    await pick('fix', '/srv/beta')
    await click('repo-save')
    const edits = writes(b, '/graphs/edit')
    expect(edits).toHaveLength(1)
    expect(edits[0]!.body!.ops).toEqual([{ op: 'set_config', node: 'fix', path: ['workspace'], value: '/srv/beta' }])
    const saves = writes(b, '/graphs/save')
    expect(saves).toHaveLength(1)
    expect(saves[0]!.body!.base_hash).toBe(seen)
    const lines = (t: string) => t.split('\n')
    const changed = lines(before).flatMap((l, i) => (l === lines(b.disk.text)[i] ? [] : [i]))
    expect(lines(b.disk.text)).toHaveLength(lines(before).length)
    expect(changed).toHaveLength(1)
    expect(lines(b.disk.text)[changed[0]!]).toBe('      workspace: /srv/beta')
    expect(writes(b, '/graphs/validate').length).toBeGreaterThan(validations)
    expect(q('repo-pending')).toBeNull()
    expect(q('repo-row-fix')!.textContent).toContain('writes into beta')
    expect(writes(b, '/runs')).toHaveLength(0)
    expect(started).not.toHaveBeenCalled()
    expect(runDisabled()).toBe(false)
  })

  it('several pending nodes are applied in one edit batch and one save', async () => {
    const b = makeBridge(fileText('/work/one', ''))
    await mount(b)
    await pick('fix', '/srv/alpha')
    await pick('second', '/srv/beta')
    await click('repo-save')
    expect(writes(b, '/graphs/edit')).toHaveLength(1)
    expect((writes(b, '/graphs/edit')[0]!.body!.ops as unknown[]).length).toBe(2)
    expect(writes(b, '/graphs/save')).toHaveLength(1)
    expect(b.disk.text).toContain('workspace: /srv/alpha')
    expect(b.disk.text).toContain('workspace: /srv/beta')
  })

  it('a conflict (409) is reported in place, nothing is written and the pick is kept', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    await pick('fix', '/srv/beta')
    b.disk.text = fileText('/work/repo') + '# edited elsewhere\n'
    const elsewhere = b.disk.text
    await click('repo-save')
    expect(q('repo-problem')!.dataset.kind).toBe('conflict')
    expect(b.disk.text).toBe(elsewhere)
    expect(q('repo-change')).not.toBeNull()
    expect(runDisabled()).toBe(true)
    expect(started).not.toHaveBeenCalled()
  })
})

describe('[F2.13-AC11] recovery', () => {
  it('a second Save after a conflict succeeds with the fresh hash and keeps the outside edit', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    await pick('fix', '/srv/beta')
    b.disk.text = fileText('/work/repo') + '# edited elsewhere\n'
    await click('repo-save')
    expect(q('repo-problem')!.dataset.kind).toBe('conflict')
    expect(q('repo-problem')!.textContent).toContain('save again')
    await click('repo-save')
    expect(q('repo-problem')).toBeNull()
    expect(q('repo-pending')).toBeNull()
    expect(b.disk.text).toContain('# edited elsewhere')
    expect(b.disk.text).toContain('workspace: /srv/beta')
    expect(writes(b, '/runs')).toHaveLength(0)
  })

  it('a vanished file is reported, nothing is written and the pick is kept', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    await pick('fix', '/srv/beta')
    const before = b.disk.text
    const inner = b.request.getMockImplementation()!
    b.request.mockImplementation(async (m, p, body) => (p === '/graphs/save' ? { status: 409, body: { error: { code: 'gone', message: 'gone' } } } : inner(m, p, body)))
    await click('repo-save')
    expect(q('repo-problem')!.dataset.kind).toBe('gone')
    expect(b.disk.text).toBe(before)
    expect(q('repo-change')).not.toBeNull()
  })

  it('Run is not stuck when the file already holds the picked value after the window regains focus', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    await pick('fix', '/srv/beta')
    expect(runDisabled()).toBe(true)
    b.disk.text = fileText('/srv/beta')
    await act(async () => void window.dispatchEvent(new Event('focus')))
    await flush()
    expect(q('repo-pending')).toBeNull()
    expect(runDisabled()).toBe(false)
  })

  it('a failed re-read of the list keeps the last list; the pending change stays visible, with Cancel', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    await pick('fix', '/srv/beta')
    b.agentplane.repositories = async () => {
      throw new Error('down')
    }
    await act(async () => void window.dispatchEvent(new Event('focus')))
    await flush()
    expect(runDisabled()).toBe(true)
    expect(q('repo-pending')).not.toBeNull()
    expect(q('repo-pick-fix')).not.toBeNull()
    await click('repo-cancel')
    expect(q('repo-pending')).toBeNull()
    expect(q('run')!.getAttribute('aria-describedby')).toBe(q('repo-row-fix')!.id)
  })

  it('Run points at the pending change, and non-ready entries are shown disabled with the Settings word', async () => {
    const b = makeBridge(fileText('/work/repo'))
    await mount(b)
    const missing = [...(q('repo-pick-fix') as HTMLSelectElement).options].find((o) => o.disabled)!
    expect(missing.textContent).toBe('gone (Missing)')
    await pick('fix', '/srv/beta')
    expect(q('run')!.getAttribute('aria-describedby')).toBe(q('repo-pending')!.id)
  })

  it('an empty list says where to add a repository', async () => {
    await mount(makeBridge(fileText('/work/repo'), []))
    expect(q('repo-row-fix')!.textContent).toContain('Add one in Settings')
  })
})

describe('[F2.13-AC11] pure helpers', () => {
  const def = definitionOf(fileText('/srv/alpha', '/work/x'))
  it('rows match by exact root; ops are one set_config per pending node', () => {
    const rows = agentRepoRows(def, REPOS)
    expect(rows.map((r) => r.listed?.label ?? null)).toEqual(['alpha', null])
    const changes = pendingChanges(rows, { second: '/srv/beta', fix: '/srv/alpha', gone: '/srv/beta' })
    expect(changes).toEqual([{ node: 'second', from: '/work/x', to: '/srv/beta' }])
    expect(pendingOps(changes)).toEqual([{ op: 'set_config', node: 'second', path: ['workspace'], value: '/srv/beta' }])
  })
})
