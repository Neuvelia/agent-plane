// @vitest-environment jsdom
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { TemplatePicker, type DraftMaker } from '../src/editor/TemplatePicker'
import type { Op } from '../src/editor/types'
import { useGraphDocument, type GraphDocument } from '../src/editor/useGraphDocument'
import { I18nProvider } from '../src/i18n/context'
import { agentFill, offersRepository, repositoryFill } from '../src/templateFill'
import { TEMPLATES, templateDraft } from '../src/templates'
import type { RepositoryEntry } from '../src/types'
import { claudeConnected } from '../src/storybook/capabilityFixtures'
import { Welcome } from '../src/welcome'

// F2.13 requirement 11 / AC6 (desktop half): the "Repository" choice of an agent template in the
// New graph picker and setup's first-graph step. A chosen ready repository becomes one set_config
// per workspace placeholder, applied to the new draft before its first save; "Fill in later" (the
// default), an empty list or a list without a ready entry leave the F2.12 draft byte-identical.
// The engine half (the filled draft validates) is
// cmd/agentplane/templates_test.go::TestFilledAgentDraftsValidateAndKeepTheSafetyRules.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const ROOT = '/home/me/work/alpha'
const READY: RepositoryEntry = { id: 'r1', label: 'alpha', status: 'ready', path: ROOT }
const MISSING: RepositoryEntry = { id: 'r2', label: 'beta', status: 'missing', path: '/home/me/work/beta' }
const AGENT = 'agent-scoped-approval'
const FILLABLE = TEMPLATES.filter((t) => offersRepository(t.id))
const entry = (id: string) => TEMPLATES.find((t) => t.id === id)!
/** The nodes the edits of a chosen repository name. */
const workspaceNodes = (id: string) => repositoryFill(id, ROOT).map((op) => (op as { node: string }).node)

let root: Root
let host: HTMLDivElement
const request = vi.fn()
const setBridge = (items: RepositoryEntry[], extra: Record<string, unknown> = {}) =>
  Object.assign(window, { agentplane: { request, repositories: async () => ({ items, notice: null }), ...extra } })

beforeEach(() => {
  // jsdom has no modal dialog API; the picker only needs open and close to toggle the attribute.
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.setAttribute('open', '')
    },
    close(this: HTMLDialogElement) {
      this.removeAttribute('open')
    },
  })
  request.mockReset().mockResolvedValue({ status: 503, body: null })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const q = <T extends HTMLElement>(testId: string) => host.querySelector<T>(`[data-testid="${testId}"]`)
const click = (testId: string) => act(() => void q(testId)!.click())
const choose = (value: string) =>
  act(() => {
    const select = q<HTMLSelectElement>('template-repository-select')!
    select.value = value
    select.dispatchEvent(new Event('change', { bubbles: true }))
  })
// The list arrives through a resolved promise chain; one act turn lets it render.
const settle = () => act(async () => undefined)

async function renderPicker(onChoose = vi.fn()) {
  await act(async () =>
    root.render(
      <I18nProvider locale="en">
        <TemplatePicker onChoose={onChoose} onCancel={() => undefined} />
      </I18nProvider>,
    ),
  )
  await settle()
  return onChoose
}

describe('places to fill from the template index', () => {
  it('[F2.13-AC6] name the node of every workspace placeholder in their index entry', () => {
    const index = JSON.parse(readFileSync(join(__dirname, '..', '..', '.agents', 'templates', 'index.json'), 'utf8')) as { templates: { id: string; placeholders: { path: string }[] }[] }
    for (const i of index.templates) {
      const want = i.placeholders.flatMap((p) => /^nodes\.([^.]+)\.config\.workspace$/.exec(p.path)?.[1] ?? [])
      expect(workspaceNodes(i.id), i.id).toEqual(want)
    }
    expect(workspaceNodes('agent-scoped-approval')).toEqual(['implement'])
    expect(workspaceNodes('parallel-shell')).toEqual([])
  })
})

describe('template repository choice in the New graph picker', () => {
  it('[F2.13-AC6] fills every workspace placeholder with the chosen ready root, one set_config each', async () => {
    setBridge([READY])
    for (const t of FILLABLE) {
      const onChoose = await renderPicker()
      click(`template-${t.id}`)
      choose(READY.id)
      click('picker-create')
      const [make, fill] = onChoose.mock.calls[0]! as [DraftMaker, Op[]]
      expect(fill, t.id).toEqual(workspaceNodes(t.id).map((node) => ({ op: 'set_config', node, path: ['workspace'], value: ROOT })))
      expect(fill.length, t.id).toBeGreaterThan(0)
      // The draft itself is still F2.12's: the template text with only its id line replaced.
      expect(make('mine.yaml'), t.id).toBe(templateDraft(t, 'mine.yaml'))
    }
  })

  it('[F2.13-AC6] defaults to Fill in later: no repository is preselected and nothing is filled', async () => {
    setBridge([READY])
    const onChoose = await renderPicker()
    click(`template-${AGENT}`)
    expect(q<HTMLSelectElement>('template-repository-select')!.value).toBe('')
    click('picker-create')
    expect(onChoose.mock.calls[0]![1]).toEqual([])
  })

  it('[F2.13-AC6] choosing Fill in later again after a repository fills nothing', async () => {
    setBridge([READY])
    const onChoose = await renderPicker()
    click(`template-${AGENT}`)
    choose(READY.id)
    choose('')
    click('picker-create')
    expect(onChoose.mock.calls[0]![1]).toEqual([])
  })

  it('[F2.13-AC6] shows no choice and fills nothing with an empty list', async () => {
    setBridge([])
    const onChoose = await renderPicker()
    click(`template-${AGENT}`)
    expect(q('template-repository')).toBeNull()
    click('picker-create')
    expect(onChoose.mock.calls[0]![1]).toEqual([])
  })

  it('[F2.13-AC5] offers only ready entries; a list without one shows no choice', async () => {
    setBridge([READY, MISSING])
    await renderPicker()
    click(`template-${AGENT}`)
    const options = [...q<HTMLSelectElement>('template-repository-select')!.options].map((o) => [o.value, o.text])
    expect(options).toEqual([
      ['', 'Fill in later'],
      [READY.id, READY.label],
    ])
    act(() => root.unmount())
    root = createRoot(host)
    setBridge([MISSING])
    await renderPicker()
    click(`template-${AGENT}`)
    expect(q('template-repository')).toBeNull()
  })

  it('is not offered for a template without a workspace placeholder, nor for Blank', async () => {
    setBridge([READY])
    const onChoose = await renderPicker()
    expect(q('template-repository')).toBeNull()
    click('template-parallel-shell')
    expect(q('template-repository')).toBeNull()
    click('template-blank')
    click('picker-create')
    expect(onChoose).toHaveBeenCalledWith(undefined, [])
  })

  it('fills nothing when the bridge cannot list repositories', async () => {
    setBridge([], { repositories: async () => Promise.reject(new Error('down')) })
    const onChoose = await renderPicker()
    click(`template-${AGENT}`)
    expect(q('template-repository')).toBeNull()
    click('picker-create')
    expect(onChoose.mock.calls[0]![1]).toEqual([])
  })
})

describe('template repository choice in setup', () => {
  const renderWelcome = async (onCreate = vi.fn()) => {
    await act(async () =>
      root.render(
        <I18nProvider locale="en">
          <Welcome onCreate={onCreate} onOpen={() => undefined} onSkip={() => undefined} initialStep="graph" />
        </I18nProvider>,
      ),
    )
    await settle()
    return onCreate
  }
  // The agent template among setup's cards; it is offered only with an agent ready.
  const setupAgent = entry('fix-issue')
  const agentEdits = agentFill('fix-issue', { id: 'claude', envNames: ['ANTHROPIC_API_KEY'] })
  beforeEach(() => request.mockResolvedValue({ status: 200, body: claudeConnected }))
  const claude = { id: 'claude', display: 'Claude Code', file: 'claude', source: 'chosen', option: null, model: null, extraNames: [], env: [{ name: 'ANTHROPIC_API_KEY', set: true }], providerNames: ['ANTHROPIC_API_KEY'], invalid: false }
  const connected = { agentSettings: async () => ({ catalogue: 'ok', ignored: false, pending: false, adapters: [claude] }) }

  it('[F2.13-AC6] fills the workspace of the setup agent template with the chosen root', async () => {
    setBridge([READY], connected)
    const onCreate = await renderWelcome()
    expect(q('template-repository')).toBeNull()
    click(`setup-template-${setupAgent.id}`)
    choose(READY.id)
    click('welcome-template')
    const [make, fill] = onCreate.mock.calls[0]! as [DraftMaker, Op[]]
    expect(fill).toEqual([...agentEdits, ...repositoryFill(setupAgent.id, ROOT)])
    expect(make('mine.yaml')).toBe(templateDraft(setupAgent, 'mine.yaml'))
  })

  it('[F2.13-AC6] fills only the agent with Fill in later', async () => {
    setBridge([READY], connected)
    const onCreate = await renderWelcome()
    click(`setup-template-${setupAgent.id}`)
    click('welcome-template')
    expect(onCreate.mock.calls[0]![1]).toEqual(agentEdits)
  })
})

describe('creating a draft with fill edits', () => {
  let g: GraphDocument
  function Harness() {
    g = useGraphDocument()
    return null
  }
  const FILLED = 'filled text'
  const draftOf = (label: string) => templateDraft(entry(AGENT), label)
  const editCall = () => request.mock.calls.find((c) => c[1] === '/graphs/edit')

  async function create(fill: Op[], answer: { status: number; body: unknown }) {
    let edited: () => void = () => undefined
    const editAsked = new Promise<void>((resolve) => (edited = resolve))
    request.mockImplementation(async (_method: string, path: string) => {
      if (path !== '/graphs/edit') return { status: 503, body: null }
      edited()
      return answer
    })
    setBridge([READY], { newGraph: async () => ({ ok: true, grant: 'g1', label: 'mine.yaml', exists: false }), recentGraphs: async () => [], closeGraph: async () => true })
    await act(async () => root.render(<Harness />))
    await act(async () => g.create(draftOf, fill))
    // Wrapped: an async function returning the promise itself would wait for it.
    return { asked: editAsked }
  }

  it('[F2.13-AC6] applies the fill to the new draft before any save, as one edit of its text', async () => {
    const fill = repositoryFill(AGENT, ROOT)
    const { asked } = await create(fill, { status: 200, body: { text: FILLED, hash: 'h', diagnostics: [], readonly_canvas: false, line_ending: 'lf', label: 'mine.yaml' } })
    await act(async () => asked)
    await settle()
    const body = editCall()![2] as { grant: string; text: string; ops: Op[] }
    expect(body.grant).toBe('g1')
    expect(body.text).toBe(draftOf('mine.yaml'))
    expect(body.ops).toEqual(fill)
    expect(g.doc!.draft).toBe(FILLED)
    expect(g.doc!.isNew).toBe(true)
    expect(request.mock.calls.some((c) => c[0] === 'PUT')).toBe(false)
  })

  it('[F2.13-AC6] Fill in later sends no edit and keeps the F2.12 draft byte-identical', async () => {
    await create([], { status: 200, body: null })
    await settle()
    expect(editCall()).toBeUndefined()
    expect(g.doc!.draft).toBe(draftOf('mine.yaml'))
  })

  it('[F2.13-AC6] keeps the F2.12 draft and reports the refusal when the fill edit fails', async () => {
    const { asked } = await create(repositoryFill(AGENT, ROOT), { status: 422, body: { code: 'invalid', message: 'refused' } })
    await act(async () => asked)
    await settle()
    expect(g.doc!.draft).toBe(draftOf('mine.yaml'))
    expect(g.error?.kind).toBe('edit')
  })
})
