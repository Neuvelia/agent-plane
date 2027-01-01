// @vitest-environment jsdom
// Settings, Recording in a DOM (F2.5f requirement 3): what each switch stores
// unredacted is visible without opening anything, and a switch that is on but
// not active names the unset variables for as long as that is so.
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { en } from '../src/i18n/en'
import { inactiveSwitches, RecordingGroup, useRecording } from '../src/settings/recording'
import type { RecordingPreference, RecordingSettings } from '../src/types'
import { ToastStack } from '../src/ui/toast'

const off: RecordingSettings = { enabled: false, redactEnv: ['GITHUB_TOKEN', 'NPM_TOKEN'], diffs: false, shellLogs: false, resumable: false, active: false, diffsActive: false, shellLogsActive: false, resumableActive: false, resumableSupported: true, missing: [] }
const allOn: RecordingSettings = { ...off, enabled: true, diffs: true, shellLogs: true, resumable: true }
const SWITCHES = [
  { row: 'settings-run-values', box: 'values-record', warning: en['settings.values.warning'] },
  { row: 'settings-diffs', box: 'diffs-record', warning: en['settings.diffs.warning'] },
  { row: 'settings-shell-logs', box: 'shell-logs-record', warning: en['settings.shellLogs.warning'] },
  { row: 'settings-resumable', box: 'resumable-record', warning: en['settings.resumable.warning'] },
]

let root: Root
let host: HTMLElement
const at = (id: string) => host.querySelector<HTMLElement>(`[data-testid="${id}"]`)
/** The text of every element the control names in aria-describedby. */
const description = (box: string) => at(box)!.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!.textContent)

function Pane() {
  const recording = useRecording()
  return (
    <>
      <RecordingGroup recording={recording} />
      <ToastStack toasts={recording.toasts} onDismiss={recording.dismissToast} />
    </>
  )
}
async function mount() {
  root = createRoot(host)
  await act(async () => root.render(<Pane />))
}
function bridge(settings: RecordingSettings) {
  let current = settings
  window.tarmind = {
    recordingSettings: async () => current,
    setRecordingSettings: async (next: RecordingPreference) => {
      current = { ...current, ...next }
      return { ok: true, settings: current }
    },
    onEngineBack: () => () => undefined,
  } as unknown as typeof window.tarmind
}

beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true)
  host = document.body.appendChild(document.createElement('div'))
})
afterEach(async () => {
  await act(async () => root.unmount())
  host.remove()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('what each Recording switch stores unredacted', () => {
  it.each(SWITCHES)('[F2.5f-AC8] $row shows one warning outside the tip and describes its switch with it', async ({ row, box, warning }) => {
    bridge(off)
    await mount()
    const shown = at(row)!.querySelectorAll('.st-warn')
    expect([...shown].map((e) => e.textContent)).toEqual([warning])
    expect(shown[0]!.closest('[role="tooltip"], details')).toBeNull()
    expect(description(box)).toContain(warning)
  })

  it.each(SWITCHES)('[F2.5f-AC8] $row keeps the longer text in a tip on a focusable button', async ({ row }) => {
    bridge(off)
    await mount()
    const button = at(row)!.querySelector<HTMLButtonElement>('.tip > button')!
    const tip = document.getElementById(button.getAttribute('aria-describedby')!)!
    button.focus()
    expect(document.activeElement).toBe(button)
    expect(tip.getAttribute('role')).toBe('tooltip')
    expect(tip.textContent).toMatch(/run history on this computer/)
  })
})

describe('a switch that is on but not active', () => {
  it.each(SWITCHES)('[F2.5f-AC9] $row names the unset variables with no toast, also after a remount', async ({ row, box }) => {
    bridge({ ...allOn, missing: ['GITHUB_TOKEN', 'NPM_TOKEN'] })
    await mount()
    const check = () => {
      expect(host.querySelector('.toast')).toBeNull()
      expect(at(`${row}-state`)!.textContent).toMatch(/not active in this session.*GITHUB_TOKEN, NPM_TOKEN/)
      expect(description(box)).toContain(at(`${row}-state`)!.textContent)
    }
    check()
    await act(async () => root.unmount())
    await mount()
    check()
  })

  it('[F2.5f-AC9] stays in the row after the toasts of a save have gone', async () => {
    vi.useFakeTimers()
    bridge({ ...off, diffs: true, missing: ['NPM_TOKEN'] })
    await mount()
    expect(at('settings-run-values-state')).toBeNull()
    await act(async () => at('values-record')!.click())
    expect(at('values-saved')).not.toBeNull()
    await act(async () => vi.advanceTimersByTime(60_000))
    expect(host.querySelector('.toast')).toBeNull()
    expect(at('settings-run-values-state')!.textContent).toContain('NPM_TOKEN')
  })

  it('[F2.5f-AC9] says nothing for a switch that is off, active, unsupported or waits only for a restart', () => {
    const none = { values: false, diffs: false, shellLogs: false, resumable: false }
    expect(inactiveSwitches({ ...off, missing: ['NPM_TOKEN'] })).toEqual(none)
    expect(inactiveSwitches(allOn)).toEqual(none)
    expect(inactiveSwitches({ ...allOn, missing: ['NPM_TOKEN'], active: true, diffsActive: true, shellLogsActive: true, resumableActive: true })).toEqual(none)
    expect(inactiveSwitches({ ...off, resumable: true, resumableSupported: false, missing: ['NPM_TOKEN'] })).toEqual(none)
  })
})
