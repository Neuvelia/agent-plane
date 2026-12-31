// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CapabilityReport } from '../src/capabilities'
import type { DraftMaker } from '../src/editor/TemplatePicker'
import { StartScreen } from '../src/editor/StartScreen'
import type { Op } from '../src/editor/types'
import type { GraphDocument } from '../src/editor/useGraphDocument'
import { claudeConnected, linux, windows } from '../src/storybook/capabilityFixtures'
import { agentFill, repositoryFill } from '../src/templateFill'
import { PREVIEW, previewOf, SHAPES } from '../src/templatePreview'
import { startTemplates, templateDraft, TEMPLATE_ORDER, TEMPLATES } from '../src/templates'
import type { AgentRow, AgentSettings } from '../src/types'

// F2.12 requirement 13: the editor's start screen offers the templates as cards.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const entry = (id: string) => TEMPLATES.find((t) => t.id === id)!
const FIRST = ['fix-issue', 'two-reviews', 'write-tests', 'update-docs', 'code-review', 'human-approval']

describe('the drawing of a template', () => {
  it('[F2.12-AC7] shows the layout and the connections of its file', () => {
    expect(Object.keys(SHAPES).sort()).toEqual([...TEMPLATE_ORDER].sort())
    for (const t of TEMPLATES) {
      const ids = [...t.text.matchAll(/^ {2}(\w+):\n {4}type: \w+$/gm)].map((m) => m[1]!)
      const place = Object.fromEntries([...t.text.matchAll(/(\w+): \{x: (-?\d+), y: (-?\d+)\}/g)].map((m) => [m[1]!, [Number(m[2]), Number(m[3])]]))
      const pairs = [...t.text.matchAll(/from: (\w+)\.outputs\.\w+, to: (\w+)\.inputs/g)].filter((m) => ids.includes(m[1]!) && ids.includes(m[2]!)).map((m) => `${m[1]} ${m[2]}`)
      expect(SHAPES[t.id]!.at, t.id).toEqual(ids.map((id) => place[id]))
      expect(SHAPES[t.id]!.edges.map(([a, b]) => `${ids[a]} ${ids[b]}`).sort(), t.id).toEqual([...new Set(pairs)].sort())
    }
  })

  it('keeps every box inside the card and apart from the others', () => {
    for (const t of TEMPLATES) {
      const { boxes } = previewOf(t)!
      expect(boxes.map((b) => b.kind), t.id).toEqual(t.flow)
      for (const b of boxes) {
        expect(b.x >= 0 && b.y >= 0 && b.x + b.width <= PREVIEW.width && b.y + b.height <= PREVIEW.height, t.id).toBe(true)
        for (const c of boxes) expect(b === c || b.x + b.width <= c.x || c.x + c.width <= b.x || b.y + b.height <= c.y || c.y + c.height <= b.y, t.id).toBe(true)
      }
    }
  })

  it('is left out for a template it does not know', () => expect(previewOf({ id: 'other', flow: [] })).toBeNull())
})

describe('which templates come first', () => {
  const ids = (os: string | undefined) => {
    const { first, rest } = startTemplates(os)
    return { first: first.map((t) => t.id), rest: rest.map((t) => t.id) }
  }
  it('[F2.12-AC7] are ones that run here, and the rest holds every other one', () => {
    for (const os of ['linux', 'darwin', undefined]) expect(ids(os).first, String(os)).toEqual(FIRST)
    expect(ids('windows').first).toEqual(['parallel-windows', 'human-approval-windows'])
    for (const os of ['linux', 'windows', undefined]) expect([...ids(os).first, ...ids(os).rest].sort(), String(os)).toEqual([...TEMPLATE_ORDER].sort())
    expect(ids('linux').rest.slice(-2)).toEqual(['parallel-windows', 'human-approval-windows'])
  })
})

describe('the start screen', () => {
  let root: Root
  let host: HTMLDivElement
  let shown = 0
  const create = vi.fn()
  const open = vi.fn()
  const openRecent = vi.fn()
  const q = <T extends HTMLElement = HTMLElement>(testId: string) => host.querySelector<T>(`[data-testid="${testId}"]`)
  const click = (testId: string) => act(() => void q(testId)!.click())
  const cards = () => [...host.querySelectorAll('.ges-card')].map((c) => c.getAttribute('data-testid')!.replace('start-', ''))
  const call = () => create.mock.calls[0]! as [DraftMaker | undefined, Op[]]
  const claude: AgentRow = { id: 'claude', display: 'Claude Code', file: 'claude', source: 'chosen', option: null, model: null, extraNames: [], env: [{ name: 'ANTHROPIC_API_KEY', set: true }], providerNames: ['ANTHROPIC_API_KEY'], invalid: false }
  const settings = (...adapters: AgentRow[]): AgentSettings => ({ catalogue: 'ok', ignored: false, pending: false, adapters })
  const ROOT = '/home/me/work/alpha'

  const show = async (report: CapabilityReport | null, s = settings(), recent = [{ id: 'g1', label: 'mine.yaml' }]) => {
    Object.assign(window, {
      tarmind: {
        request: vi.fn(async () => (report ? { status: 200, body: report } : { status: 503, body: null })),
        agentSettings: async () => s,
        repositories: async () => ({ items: [{ id: 'r1', label: 'alpha', status: 'ready', path: ROOT }], notice: null }),
      },
    })
    const g = { busy: null, recent, create, open, openRecent } as unknown as GraphDocument
    // A new report is read on mount, so every call starts from a new screen.
    await act(async () => root.render(<StartScreen key={++shown} g={g} banners={null} />))
    await act(async () => undefined)
  }

  beforeEach(() => {
    Object.assign(HTMLDialogElement.prototype, {
      showModal(this: HTMLDialogElement) {
        this.setAttribute('open', '')
      },
      close(this: HTMLDialogElement) {
        this.removeAttribute('open')
      },
    })
    vi.clearAllMocks()
    host = document.createElement('div')
    document.body.append(host)
    root = createRoot(host)
  })
  afterEach(() => {
    act(() => root.unmount())
    host.remove()
  })

  it('[F2.12-AC7] shows six templates and a blank graph, and all of them on request', async () => {
    await show(linux)
    expect(cards()).toEqual([...FIRST, 'blank'])
    expect(q('start-show-all')!.getAttribute('aria-expanded')).toBe('false')
    click('start-show-all')
    expect(q('start-show-all')!.getAttribute('aria-expanded')).toBe('true')
    expect(cards().sort()).toEqual([...TEMPLATE_ORDER, 'blank'].sort())
    click('start-show-all')
    expect(cards()).toEqual([...FIRST, 'blank'])
  })

  it('[F2.12-AC7] creates a blank graph and a template with nothing to choose at once', async () => {
    await show(linux)
    click('start-blank')
    expect(call()).toEqual([undefined, []])
    create.mockClear()
    click('start-human-approval')
    expect(q('template-setup')).toBeNull()
    expect(call()[0]!('mine.yaml')).toBe(templateDraft(entry('human-approval'), 'mine.yaml'))
    expect(call()[1]).toEqual([])
  })

  it('[F2.12-AC7] asks for the agent and the repository first, and fills both reviewers with them', async () => {
    await show(claudeConnected, settings(claude))
    click('start-two-reviews')
    expect(create).not.toHaveBeenCalled()
    await act(async () => undefined)
    expect(q<HTMLSelectElement>('template-agent-select')!.value).toBe('claude')
    act(() => {
      const select = q<HTMLSelectElement>('template-repository-select')!
      select.value = 'r1'
      select.dispatchEvent(new Event('change', { bubbles: true }))
    })
    click('setup-create')
    expect(q('template-setup')).toBeNull()
    const [make, fill] = call()
    expect(make!('mine.yaml')).toBe(templateDraft(entry('two-reviews'), 'mine.yaml'))
    expect(fill).toEqual([...agentFill('two-reviews', { id: 'claude', envNames: ['ANTHROPIC_API_KEY'] }), ...repositoryFill('two-reviews', ROOT)])
    expect(new Set(fill.map((o) => (o as { node: string }).node))).toEqual(new Set(['find_bugs', 'check_clarity']))
  })

  it('[F2.12-AC7] creates nothing when the choice is cancelled', async () => {
    await show(linux)
    click('start-fix-issue')
    click('setup-cancel')
    expect(q('template-setup')).toBeNull()
    expect(create).not.toHaveBeenCalled()
  })

  it('[F2.12-AC7] says what is missing and disables nothing', async () => {
    await show(linux)
    expect(q('start-fix-issue')!.textContent).toContain('This graph needs an AI agent.')
    expect(q('start-human-approval')!.textContent).not.toContain('needs')
    await show(windows)
    expect(cards()).toEqual(['parallel-windows', 'human-approval-windows', 'blank'])
    click('start-show-all')
    expect(q('start-fix-issue')!.textContent).toContain('This one runs on Linux and macOS only.')
    expect(host.querySelector('.ges-card:disabled')).toBeNull()
  })

  it('stays usable without a report', async () => {
    await show(null)
    expect(cards()).toEqual([...FIRST, 'blank'])
    expect(q('start-notice')).toBeNull()
  })

  it('opens a file or a recent graph', async () => {
    await show(linux)
    click('editor-open')
    click('recent-graph')
    expect(open).toHaveBeenCalledOnce()
    expect(openRecent).toHaveBeenCalledWith('g1')
  })
})
