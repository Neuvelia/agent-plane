// @vitest-environment jsdom
// The app says the engine stopped, on every screen, and one button brings it back (F2.5 requirement 11, #506).
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../src/App'
import { markWelcomeDone } from '../src/capabilities'
import { createBridge } from '../src/storybook/bridge'
import { ThemeProvider } from '../src/theme'
import { EngineNotice } from '../src/ui/engineNotice'
import type { EngineRestartResult, EngineStateName } from '../src/types'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

let host: HTMLDivElement
let root: Root
let listeners: Set<(s: EngineStateName) => void>
let now: EngineStateName | 'recovering'
let answer: (r: EngineRestartResult) => void
const restartEngine = vi.fn(() => new Promise<EngineRestartResult>((resolve) => (answer = resolve)))

beforeEach(() => {
  listeners = new Set()
  now = 'running'
  restartEngine.mockClear()
  Object.assign(window, {
    tarmind: {
      ...createBridge({ runs: [] }),
      engineState: async () => now,
      onEngineState: (l: (s: EngineStateName) => void) => (listeners.add(l), () => void listeners.delete(l)),
      restartEngine,
    },
  })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(() => {
  act(() => root.unmount())
  host.remove()
  localStorage.clear()
})

const open = async (setUp = true) => {
  if (setUp) markWelcomeDone()
  await act(async () => root.render(<ThemeProvider><App /></ThemeProvider>))
}
const engine = (s: EngineStateName) => act(async () => listeners.forEach((l) => l((now = s))))
const q = <T extends HTMLElement = HTMLElement>(id: string) => host.querySelector<T>(`[data-testid="${id}"]`)
const click = (id: string) => act(async () => q(id)!.click())
const reply = (r: Partial<EngineRestartResult>) => act(async () => answer(r as EngineRestartResult))

describe('the engine notice', () => {
  it('shows on the inbox, the editor, settings and New run, beside one lost indicator', async () => {
    await open()
    expect(q('engine-notice')).toBeNull()
    await engine('stopped')
    for (const screen of ['nav-inbox', 'nav-editor', 'nav-settings', 'nav-new']) {
      await click(screen)
      expect(host.querySelectorAll('[data-testid="engine-notice"]'), screen).toHaveLength(1)
      expect(q('engine-notice')!.querySelector('[role="alert"]')!.textContent).toContain('The engine stopped.')
    }
    expect(q('engine-notice')!.textContent).toContain('A command it had started may still be running.')
    expect(q('connection-indicator')!.textContent).toBe('Connection lost')
  })

  it('shows on setup too', async () => {
    await open(false)
    await engine('stopped')
    expect(q('welcome')).not.toBeNull()
    expect(q('engine-notice')).not.toBeNull()
  })

  it('is right after a reload: the state is asked for', async () => {
    now = 'stopped'
    await open()
    expect(q('engine-notice')).not.toBeNull()
  })

  it('does not show for a planned restart', async () => {
    await open()
    await engine('starting')
    expect(q('engine-notice')).toBeNull()
    await engine('running')
    expect(q('engine-announce')!.textContent).toBe('')
  })

  it('restarts only when asked, once for two clicks, and goes when the engine is back', async () => {
    await open()
    await engine('stopped')
    expect(restartEngine).not.toHaveBeenCalled()
    q('engine-restart')!.focus()
    await click('engine-restart')
    await click('engine-restart')
    expect(restartEngine).toHaveBeenCalledTimes(1)
    await engine('starting')
    expect(q('engine-restart')!.textContent).toBe('Restarting…')
    expect(q('engine-restart')!.getAttribute('aria-disabled')).toBe('true')
    await engine('running')
    await reply({ ok: true })
    expect(q('engine-notice')).toBeNull()
    expect(q('engine-announce')!.textContent).toBe('The engine is running again.')
    expect(document.activeElement?.id).toBe('content')
  })

  it('says a failed restart and offers it again; a later crash shows without the old failure', async () => {
    await open()
    await engine('stopped')
    await click('engine-restart')
    await engine('starting')
    await engine('stopped')
    await reply({ ok: false, reason: 'failed' })
    expect(q('engine-restart-failed')!.textContent).toContain('did not start')
    expect(q('engine-restart')!.getAttribute('aria-disabled')).toBeNull()
    await click('engine-restart')
    expect(restartEngine).toHaveBeenCalledTimes(2)
    await engine('starting')
    await engine('running')
    await reply({ ok: true })
    await engine('stopped')
    expect(q('engine-notice')).not.toBeNull()
    expect(q('engine-restart-failed')).toBeNull()
    expect(q('engine-restart')!.getAttribute('aria-disabled')).toBeNull()
  })

  it('takes a rejected restart call as a failed restart', async () => {
    restartEngine.mockImplementationOnce(() => Promise.reject(new Error('gone')))
    await open()
    await engine('stopped')
    await click('engine-restart')
    expect(q('engine-restart-failed')).not.toBeNull()
    expect(q('engine-restart')!.getAttribute('aria-disabled')).toBeNull()
  })
})

describe('what the notice says about an open graph', () => {
  it('it can be saved after the restart, and text still in a field is not kept (#505)', async () => {
    const notice = (graphOpen: boolean) => act(async () => root.render(<EngineNotice busy={false} failed={false} graphOpen={graphOpen} onRestart={() => undefined} />))
    await notice(true)
    expect(q('engine-notice')!.textContent).toContain('The graph open in the editor stays open with its changes and can be saved after Restart engine. Text typed in a step field but not yet in the graph is not kept if you select another step or leave this screen.')
    await notice(false)
    expect(q('engine-notice')!.textContent).not.toContain('graph')
  })
})

describe('a rejected bridge call outside the editor', () => {
  it('Open graph on the empty inbox says why nothing opened', async () => {
    window.tarmind.openGraph = () => Promise.reject(new Error("Error invoking remote method 'ap:openGraph': Error: down"))
    await open()
    await click('quick-open')
    expect(q('open-error')!.textContent).toBe('The graph could not be opened: the app could not reach its engine. If it says the engine stopped, restart it and try again.')
  })
})

describe('a page that loaded while the engine was being started', () => {
  it('during a restart after a stop: says so, not "Engine connected"', async () => {
    now = 'recovering'
    await open()
    expect(q('engine-restart')!.textContent).toBe('Restarting…')
    expect(q('connection-indicator')!.textContent).toBe('Connection lost')
    await engine('running')
    expect(q('engine-notice')).toBeNull()
    expect(q('connection-indicator')!.textContent).toBe('Engine connected')
  })

  it('during an ordinary start: the loader alone, with no notice and no shell', async () => {
    now = 'starting'
    await open()
    expect(q('startup-loader')).not.toBeNull()
    expect(q('engine-notice')).toBeNull()
    expect(q('connection-indicator')).toBeNull()
  })

  it('a change heard before the answer wins over it', async () => {
    let say: (s: EngineStateName) => void = () => undefined
    // The first ask (the start-up loader's) stays open; the shell, mounted later, asks again and is told what is true now.
    let asked = 0
    window.tarmind.engineState = () => (asked++ === 0 ? new Promise((resolve) => (say = resolve)) : Promise.resolve('running'))
    await open()
    await engine('running')
    await act(async () => say('stopped'))
    expect(q('engine-notice')).toBeNull()
  })
})

describe('the rest of the screen while the engine is stopped', () => {
  it('Settings says a saved change waits for the next start, not for a run', async () => {
    const settings = await window.tarmind.agentSettings()
    window.tarmind.agentSettings = async () => ({ ...settings, pending: true })
    await open()
    await click('nav-settings')
    await click('settings-nav-agents')
    await engine('stopped')
    expect(q('agents-pending')!.textContent).toContain('The engine is stopped')
  })

  it('Settings counts it as disconnected although no stream was lost', async () => {
    await open()
    await click('nav-settings')
    await click('settings-nav-agents')
    await engine('stopped')
    expect(q('agents-disconnected')!.textContent).toContain('Press Restart engine at the top')
  })
})
