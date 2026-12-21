// @vitest-environment jsdom
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import recorded from './fixtures/capabilities-linux.json'
import type { CapabilityReport } from '../src/capabilities'
import { translate, type Locale, type MessageKey } from '../src/i18n'
import { I18nProvider } from '../src/i18n/context'
import { Settings } from '../src/settings'
import { executionNotices, restartEngineOutcome, saveOutcome, steppedDefault, stepperBounds } from '../src/settings/executionModel'
import { ThemeProvider } from '../src/theme'
import type { EngineRestartResult, ExecutionSaveResult, ExecutionSettings } from '../src/types'

// Settings > Execution, "Default max concurrency" (F2.5i requirements 5 to 10) in a DOM, against a
// stub bridge: the renderer sends a number only and shows main's view and the engine's report.
declare global {
  // eslint-disable-next-line no-var
  var IS_REACT_ACT_ENVIRONMENT: boolean
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true

const linux = recorded as CapabilityReport
const withDefault = (n: number): CapabilityReport => ({ ...linux, engine: { ...linux.engine, max_concurrency: { default: n, limit: n } } })
const view = (over: Partial<ExecutionSettings> = {}): ExecutionSettings => ({ saved: null, file: 'none', cores: 8, used: null, clamped: false, pending: false, ...over })

let root: Root
let host: HTMLDivElement
const bridge = {
  request: vi.fn<(method: string, path: string, body?: unknown) => Promise<{ status: number; body: unknown }>>(),
  recordingSettings: vi.fn(),
  repositories: vi.fn(),
  agentSettings: vi.fn(),
  restartEngine: vi.fn<() => Promise<EngineRestartResult>>(),
  executionSettings: vi.fn<() => Promise<ExecutionSettings>>(),
  setMaxConcurrency: vi.fn<(value: number) => Promise<ExecutionSaveResult>>(),
}
let capabilities: CapabilityReport
let current: ExecutionSettings
beforeEach(() => {
  for (const m of Object.values(bridge)) m.mockReset()
  capabilities = withDefault(2)
  current = view()
  bridge.request.mockImplementation(async () => ({ status: 200, body: capabilities }))
  bridge.recordingSettings.mockResolvedValue({ enabled: false, redactEnv: [], diffs: false, shellLogs: false, active: false, diffsActive: false, shellLogsActive: false, missing: [] })
  bridge.repositories.mockResolvedValue({ items: [], notice: null })
  bridge.agentSettings.mockResolvedValue({ catalogue: 'ok', ignored: false, pending: false, adapters: [] })
  bridge.executionSettings.mockImplementation(async () => structuredClone(current))
  Object.assign(window, { agentplane: bridge })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
})

const q = (testId: string) => host.querySelector<HTMLElement>(`[data-testid="${testId}"]`)
const button = (part: 'down' | 'up') => q(`settings-concurrency-${part}`) as HTMLButtonElement
const shown = () => q('settings-concurrency-value')?.textContent
const click = async (el: HTMLElement | null) => {
  expect(el).not.toBeNull()
  await act(async () => void el!.click())
}
const mount = async (locale: Locale = 'en') => {
  await act(async () =>
    root.render(
      <I18nProvider locale={locale}>
        <ThemeProvider initialChoice="dark">
          <Settings />
        </ThemeProvider>
      </I18nProvider>,
    ),
  )
}
const remount = async (locale: Locale = 'en') => {
  act(() => root.unmount())
  root = createRoot(host)
  await mount(locale)
}
const capabilityReads = () => bridge.request.mock.calls.filter(([m, p]) => m === 'GET' && p === '/capabilities').length
const text = (locale: Locale, key: MessageKey, params?: Record<string, number>) => translate(locale, key, params)
/** A save answer that applies the value, as main does when no run is active. */
const applied = (value: number): ExecutionSaveResult => {
  current = view({ saved: value, file: 'ok', used: value })
  return { ok: true, applied: 'restarted', settings: current }
}

describe('[F2.5i-AC4] the Default max concurrency field', () => {
  it('is enabled, not Soon, and shows the saved value with a hint naming the core bound', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    await mount()
    const row = q('settings-concurrency-row')!
    expect(row.className).not.toContain('soon')
    expect(row.textContent).not.toContain('Soon')
    expect(row.textContent).toContain('Default max concurrency')
    expect(row.textContent).toContain('1 to 8, the number of logical cores on this computer')
    expect(row.textContent).toContain('A single run can still be lowered on New run')
    expect(shown()).toBe('3')
    expect([button('down').disabled, button('up').disabled]).toEqual([false, false])
  })

  it('shows the engine’s reported default when nothing is saved', async () => {
    capabilities = withDefault(5)
    await mount()
    expect(shown()).toBe('5')
  })

  it('saves each step at once and disables both buttons while the save is in flight', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    let answer = (_: ExecutionSaveResult) => {}
    bridge.setMaxConcurrency.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    await mount()
    await click(button('up'))
    expect(bridge.setMaxConcurrency.mock.calls).toEqual([[4]])
    expect([button('down').disabled, button('up').disabled]).toEqual([true, true])
    await act(async () => answer(applied(4)))
    expect(shown()).toBe('4')
    expect(q('concurrency-restarted')?.textContent).toBe('Applied: the engine restarted.')
  })

  it('disables minus at 1 and plus at the bound', async () => {
    current = view({ saved: 1, file: 'ok', used: 1, cores: 4 })
    await mount()
    expect([button('down').disabled, button('up').disabled]).toEqual([true, false])
    current = view({ saved: 4, file: 'ok', used: 4, cores: 4 })
    await remount()
    expect([button('down').disabled, button('up').disabled]).toEqual([false, true])
  })

  it('is read only with a warning when the bound is unknown', async () => {
    current = view({ saved: 3, file: 'ok', cores: null })
    await mount()
    expect([button('down').disabled, button('up').disabled]).toEqual([true, true])
    expect(q('concurrency-bound-unknown')?.textContent).toBe(text('en', 'settings.concurrency.boundUnknown'))
    expect(q('settings-concurrency-row')?.textContent).not.toContain('1 to')
  })

  it('a refused save is an alert and the field keeps the stored value', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    for (const answer of [{ ok: false, code: 'save_failed' }, { ok: false, code: 'invalid' }] as ExecutionSaveResult[]) {
      bridge.setMaxConcurrency.mockResolvedValueOnce(answer)
      await mount()
      await click(button('up'))
      expect(q('concurrency-refused')?.getAttribute('role')).toBe('alert')
      expect(shown()).toBe('3')
    }
    bridge.setMaxConcurrency.mockRejectedValueOnce(new Error('main did not answer'))
    await click(button('up'))
    expect(q('concurrency-refused')).not.toBeNull()
  })

  it('a pending save offers Restart engine, which applies it', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    bridge.setMaxConcurrency.mockImplementation(async (value) => {
      current = view({ saved: value, file: 'ok', used: 3, pending: true })
      return { ok: true, applied: 'pending', reason: 'runs_active', settings: current }
    })
    await mount()
    await click(button('up'))
    expect(q('concurrency-pending')?.textContent).toBe(`${text('en', 'settings.concurrency.pending')} ${text('en', 'settings.agents.restart.runsActive')}`)
    bridge.restartEngine.mockImplementation(async () => {
      current = view({ saved: 4, file: 'ok', used: 4 })
      return { ok: true, settings: { catalogue: 'ok', ignored: false, pending: false, adapters: [] } }
    })
    await click(q('concurrency-restart'))
    expect(bridge.restartEngine).toHaveBeenCalledTimes(1)
    expect(q('concurrency-restarted')).not.toBeNull()
    expect(q('concurrency-pending')).toBeNull()
    expect(q('concurrency-restart')).toBeNull()
  })

  it('a failed restart shows the Agents failure text as an alert', async () => {
    bridge.setMaxConcurrency.mockImplementation(async (value) => {
      current = view({ saved: value, file: 'ok', pending: true })
      return { ok: true, applied: 'failed', settings: current }
    })
    await mount()
    await click(button('up'))
    expect(q('concurrency-failed')?.getAttribute('role')).toBe('alert')
    expect(q('concurrency-failed')?.textContent).toBe(text('en', 'settings.agents.restart.failed'))
  })

  it('renders every notice in EN and PL', () => {
    const settings = view({ saved: 8, file: 'invalid', cores: null, used: 4, clamped: true, pending: true })
    for (const locale of ['en', 'pl'] as const) {
      const notices = [
        ...executionNotices(settings, null, true),
        ...executionNotices(settings, { kind: 'restarted' }, false),
        ...executionNotices(settings, { kind: 'failed' }, false),
        ...executionNotices(settings, { kind: 'refused', code: 'save_failed' }, false),
        ...executionNotices(settings, { kind: 'pending', reason: 'busy' }, false),
      ]
      expect(new Set(notices.map((n) => n.id))).toEqual(new Set(['load-failed', 'pending', 'clamped', 'file-invalid', 'bound-unknown', 'restarted', 'failed', 'refused']))
      for (const n of notices) {
        const message = text(locale, n.text, n.params)
        expect(message, `${locale} ${n.id}`).not.toMatch(/[{}]/)
        expect(message, `${locale} ${n.id}`).not.toBe(n.text)
      }
    }
  })

  it('shows the field and notices in Polish', async () => {
    current = view({ file: 'invalid', cores: 4 })
    await mount('pl')
    expect(q('settings-concurrency-row')?.textContent).toContain('Domyślna maksymalna współbieżność')
    expect(q('settings-concurrency-row')?.textContent).toContain('od 1 do 4')
    expect(q('concurrency-file-invalid')?.textContent).toBe(text('pl', 'settings.concurrency.fileInvalid'))
  })

  it('maps main’s answers to outcomes and keeps steps inside 1..bound', () => {
    expect(saveOutcome(null)).toEqual({ kind: 'refused', code: 'not_answered' })
    expect(saveOutcome({ ok: false, code: 'bound_unknown' })).toEqual({ kind: 'refused', code: 'bound_unknown' })
    expect(restartEngineOutcome(null)).toEqual({ kind: 'failed' })
    expect(restartEngineOutcome({ ok: false, reason: 'unknown', settings: { catalogue: 'ok', ignored: false, pending: false, adapters: [] } })).toEqual({ kind: 'pending', reason: 'unknown' })
    expect(steppedDefault(8, 4, -1)).toBe(4)
    expect(steppedDefault(1, 4, -1)).toBe(1)
    expect(steppedDefault(4, 4, 1)).toBe(4)
    expect(stepperBounds(3, 8, true)).toEqual({ down: false, up: false })
  })
})

describe('[F2.5i-AC3] the saved state survives a renderer reload', () => {
  it('shows pending with Restart engine from main’s view after a reload', async () => {
    current = view({ saved: 3, file: 'ok', used: 2, pending: true })
    await mount()
    expect(q('concurrency-pending')?.textContent).toBe(text('en', 'settings.concurrency.pending'))
    expect(q('concurrency-restart')).not.toBeNull()
    await remount()
    expect(q('concurrency-pending')).not.toBeNull()
    expect(q('concurrency-restart')).not.toBeNull()
    expect(shown()).toBe('3')
  })

  it('sends only a number over the bridge', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    bridge.setMaxConcurrency.mockImplementation(async (value) => applied(value))
    await mount()
    await click(button('down'))
    expect(bridge.setMaxConcurrency.mock.calls).toEqual([[2]])
    expect(bridge.request.mock.calls.every(([, path]) => path === '/capabilities')).toBe(true)
  })
})

describe('[F2.5i-AC5] a restart caused by the field reads the capability report again', () => {
  it('reads GET /capabilities after restarted and after failed, not after pending or a refusal', async () => {
    current = view({ saved: 3, file: 'ok', used: 3 })
    await mount()
    const before = capabilityReads()
    bridge.setMaxConcurrency.mockImplementationOnce(async (value) => {
      capabilities = withDefault(value)
      return applied(value)
    })
    await click(button('up'))
    expect(capabilityReads()).toBe(before + 1)
    bridge.setMaxConcurrency.mockResolvedValueOnce({ ok: true, applied: 'failed', settings: view({ saved: 5, file: 'ok', used: 4, pending: true }) })
    await click(button('up'))
    expect(capabilityReads()).toBe(before + 2)
    bridge.setMaxConcurrency.mockResolvedValueOnce({ ok: true, applied: 'pending', reason: 'runs_active', settings: view({ saved: 5, file: 'ok', used: 4, pending: true }) })
    await click(button('up'))
    bridge.setMaxConcurrency.mockResolvedValueOnce({ ok: false, code: 'invalid' })
    await click(button('up'))
    expect(capabilityReads()).toBe(before + 2)
  })
})

describe('[F2.5i-AC7] the clamped warning', () => {
  it('names the saved value and the bound in EN and PL', async () => {
    current = view({ saved: 8, file: 'ok', cores: 4, used: 4, clamped: true })
    for (const locale of ['en', 'pl'] as const) {
      await remount(locale)
      const warning = q('concurrency-clamped')
      expect(warning?.textContent).toBe(text(locale, 'settings.concurrency.clamped', { saved: 8, cores: 4 }))
      expect(warning?.textContent).toContain('8')
      expect(warning?.textContent).toContain('4')
    }
    expect(text('en', 'settings.concurrency.clamped', { saved: 8, cores: 4 })).toBe('Saved value 8 is above the 4 logical cores of this computer; the engine uses 4. The saved value is kept.')
    // The saved value is shown; only minus steps (into the bound).
    expect(shown()).toBe('8')
    expect([button('down').disabled, button('up').disabled]).toEqual([false, true])
  })

  it('is absent when clamped is false', async () => {
    current = view({ saved: 8, file: 'ok', cores: 8, used: 8, clamped: false })
    await mount()
    expect(q('concurrency-clamped')).toBeNull()
  })
})

describe('[F2.5i-AC8] a one-core computer with no saved value', () => {
  it('shows 2 with only the minus button enabled and no clamped warning', async () => {
    current = view({ cores: 1 })
    await mount()
    expect(shown()).toBe('2')
    expect([button('down').disabled, button('up').disabled]).toEqual([false, true])
    expect(q('concurrency-clamped')).toBeNull()
    expect(q('concurrency-notices')).toBeNull()
  })
})
