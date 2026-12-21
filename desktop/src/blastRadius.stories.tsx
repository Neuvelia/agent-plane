import type { Meta, StoryObj } from '@storybook/react-vite'
import type { BridgeData, BridgeRun } from './storybook/bridge'
import { agentDiffGraph, agentDiffWaiting, agentDiffYaml, approvalsOf, blastAbsent, blastL1, blastL2, blastL3Omitted, blastL3Reasons, demoGraph, demoYaml, summaryOf, waitingForHuman } from './storybook/fixtures'
import { Inbox } from './inboxView'
import { Approvals } from './views'
import type { ApEvent, GraphSummary } from './types'

// F3.9d T4: the blast radius the engine recorded on an approval request, in the approval panel
// (Approvals screen, from GET /approvals) and in the Inbox detail. Each story checks that the
// recorded level is the one shown; the story smoke renders them in EN and PL, both themes, with axe.

const meta: Meta = { title: 'Screens/Blast radius' }
export default meta
type S = StoryObj

const noop = () => undefined
const waiting = (events: ApEvent[], graph: GraphSummary, yaml: string): BridgeRun => ({ summary: summaryOf(events, 'running'), graph, yaml, events, ending: 'open' })
const bridgeOf = (run: BridgeRun): BridgeData => ({ runs: [run], approvals: approvalsOf(run.events) })
const afterRecording = (events: ApEvent[]) => new Date(Date.parse(events[0]!.timestamp) + 3600 * 1000)

async function shows(root: HTMLElement, level: string, reasons: number): Promise<void> {
  const end = Date.now() + 3000
  for (;;) {
    const box = root.querySelector<HTMLElement>(`[data-testid="blast-radius"][data-level="${level}"]`)
    if (box && box.querySelectorAll('[data-testid="blast-reason"]').length === reasons) return
    if (Date.now() > end) throw new Error(`story: the recorded level ${level} with ${reasons} reasons never showed`)
    await new Promise((r) => setTimeout(r, 25))
  }
}

const panel = (run: BridgeRun, level: string, reasons: number): S => ({
  parameters: { bridge: bridgeOf(run) },
  render: () => <Approvals onOpen={noop} />,
  play: ({ canvasElement }) => shows(canvasElement, level, reasons),
})
const inbox = (run: BridgeRun, level: string, reasons: number): S => ({
  parameters: { bridge: bridgeOf(run) },
  render: () => (
    <div style={{ height: 'calc(100vh - 16px)' }}>
      <Inbox onOpenRun={noop} onNewRun={noop} onOpenGraph={noop} onAllRuns={noop} nowOverride={afterRecording(run.events)} />
    </div>
  ),
  play: ({ canvasElement }) => shows(canvasElement, level, reasons),
})

const l1 = waiting(blastL1, agentDiffGraph, agentDiffYaml)
const l2 = waiting(blastL2, demoGraph, demoYaml)
const l3 = waiting(blastL3Reasons, demoGraph, demoYaml)
// The engine's own record: attempt 2 restored outside.go, and the restore is an observed out-of-scope write.
const l3Recorded = waiting(agentDiffWaiting, agentDiffGraph, agentDiffYaml)
const omitted = waiting(blastL3Omitted, agentDiffGraph, agentDiffYaml)
const absent = waiting(blastAbsent, agentDiffGraph, agentDiffYaml)
const olderEngine = waiting(waitingForHuman, demoGraph, demoYaml)

export const PanelL1: S = panel(l1, 'L1', 1)
export const PanelL2: S = panel(l2, 'L2', 2)
export const PanelL3: S = panel(l3, 'L3', 2)
export const PanelL3RestoredFile: S = panel(l3Recorded, 'L3', 1)
export const PanelOmittedReasons: S = panel(omitted, 'L3', 8)
export const PanelNotComputed: S = panel(absent, 'not-computed', 0)
export const PanelOlderEngine: S = panel(olderEngine, 'not-computed', 0)
export const InboxL1: S = inbox(l1, 'L1', 1)
export const InboxL2: S = inbox(l2, 'L2', 2)
export const InboxL3: S = inbox(l3, 'L3', 2)
export const InboxL3RestoredFile: S = inbox(l3Recorded, 'L3', 1)
export const InboxOmittedReasons: S = inbox(omitted, 'L3', 8)
export const InboxNotComputed: S = inbox(absent, 'not-computed', 0)
export const InboxOlderEngine: S = inbox(olderEngine, 'not-computed', 0)
