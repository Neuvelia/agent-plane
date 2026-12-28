// @vitest-environment jsdom
// F2.5 requirement 11: what a view read from the engine is read again once it is back,
// and New run follows the engine's state.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useRunStream } from '../src/hooks'
import { NewRun } from '../src/NewRun'
import { useListedRepositories } from '../src/repositoryList'
import { ConcurrencyNotices } from '../src/settings/execution'
import { executionNotices } from '../src/settings/executionModel'
import { useRecording } from '../src/settings/recording'
import { useAgentSettings, type AgentSettingsState } from '../src/settings/useAgentSettings'
import { useEngineReport } from '../src/settings/useEngineReport'
import { useExecutionSettings, type ExecutionSettingsState } from '../src/settings/useExecutionSettings'
import { createBridge } from '../src/storybook/bridge'
import type { EngineStateName } from '../src/types'
import { useRunValues } from '../src/useRunValues'
import { useSessionRecording } from '../src/useSessionRecording'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })

let root: Root
let host: HTMLDivElement
let engine: (s: EngineStateName) => Promise<void>
type Call = 'agentSettings' | 'executionSettings' | 'recordingSettings' | 'repositories' | 'request' | 'subscribe'
let bridge: typeof window.agentplane
const spy = (name: Call) => vi.spyOn(bridge, name)

beforeEach(() => {
  const listeners = new Set<(s: EngineStateName) => void>()
  engine = (s) => act(async () => listeners.forEach((l) => l(s)))
  bridge = {
    ...createBridge({ runs: [] }),
    onEngineState: (l) => (listeners.add(l), () => void listeners.delete(l)),
    engineState: async () => 'running',
  }
  Object.assign(window, { agentplane: bridge })
  host = document.createElement('div')
  document.body.append(host)
  root = createRoot(host)
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
})

const probe = (use: () => unknown) => {
  const Probe = () => (use(), null)
  return act(async () => root.render(createElement(Probe)))
}
const away = async () => {
  await engine('stopped')
  await engine('starting')
  await engine('running')
}

describe('read again when the engine is back', () => {
  it.each<[string, Call, () => unknown]>([
    ['Settings, Agents', 'agentSettings', () => useAgentSettings(() => undefined)],
    ['Settings, Execution', 'executionSettings', () => useExecutionSettings(() => undefined)],
    ['the capability report', 'request', () => useEngineReport()],
    ['the repository list', 'repositories', () => useListedRepositories()],
    ['the recording settings', 'recordingSettings', () => useRecording()],
    ["the session's recording", 'recordingSettings', () => useSessionRecording()],
    ["a run's values", 'subscribe', () => useRunValues('r1')],
    ["a run's stream", 'subscribe', () => useRunStream('r1')],
  ])('%s', async (_what, call, use) => {
    const calls = spy(call)
    await probe(use)
    const before = calls.mock.calls.length
    expect(before).toBeGreaterThan(0)
    await away()
    expect(calls.mock.calls.length).toBe(before + 1)
    // A view that mounted during the start heard no word before "running".
    await act(async () => root.render(null))
    await engine('starting')
    await probe(use)
    const mounted = calls.mock.calls.length
    await engine('running')
    expect(calls.mock.calls.length).toBe(mounted + 1)
  })
})

describe('New run', () => {
  it('keeps the chosen graph, and asks for it again only when it did not come back (#505)', async () => {
    let lose!: (grants: string[]) => void
    bridge.onGraphsLost = (l) => ((lose = l), () => undefined)
    await act(async () => root.render(createElement(NewRun, { onStarted: () => undefined, initialGraph: { grant: 'g', label: 'a.yaml' } })))
    await away()
    expect(host.querySelector('[data-testid="graph-cut"]')).toBeNull()
    await act(async () => lose(['g']))
    expect(host.querySelector('[data-testid="graph-cut"]')!.textContent).toContain('Choose it again to run it.')
  })
})

describe('a setting saved while the engine is stopped', () => {
  const stopped = 'The engine is stopped, so this is used the next time it starts.'
  const settings = { saved: 1, file: 'ok', cores: 8, used: 2, clamped: false, pending: true } as const

  it('says when the value is used, not that a run may be going', async () => {
    expect(executionNotices(settings, { kind: 'pending', reason: 'stopped' }, false)).toEqual([{ id: 'pending', tone: 'status', text: 'settings.restart.stopped' }])
    expect(executionNotices(settings, null, false, true)[0]!.text).toBe('settings.restart.stopped')
    bridge.executionSettings = async () => settings
    bridge.engineState = async () => 'stopped'
    const Probe = () => createElement(ConcurrencyNotices, { execution: useExecutionSettings(() => undefined) })
    await act(async () => root.render(createElement(Probe)))
    expect(host.textContent).toContain(stopped)
  })

  it('what the save said goes once the engine runs again', async () => {
    let execution!: ExecutionSettingsState
    let agents!: AgentSettingsState
    bridge.executionSettings = async () => ({ ...settings, pending: false, saved: null })
    bridge.setMaxConcurrency = async () => ({ ok: true, applied: 'pending', reason: 'stopped', settings })
    bridge.restartEngine = async () => ({ ok: false, reason: 'failed', settings: await bridge.agentSettings() })
    await probe(() => {
      execution = useExecutionSettings(() => undefined)
      agents = useAgentSettings(() => undefined)
    })
    await act(async () => execution.step(2, -1))
    await act(async () => agents.restartEngine())
    expect([execution.outcome?.kind, agents.restart]).toEqual(['pending', 'failed'])
    await away()
    expect([execution.outcome, agents.restart]).toEqual([null, null])
  })
})
