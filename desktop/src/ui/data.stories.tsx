import type { Meta, StoryObj } from '@storybook/react-vite'
import { CodeView, DotChart, DotTimeline, EventLog, type Dot, type EventRow } from './data'
import { demoYaml } from '../storybook/fixtures'
import { overflowing } from '../storybook/overflow'

const meta: Meta = { title: 'UI/Data' }
export default meta
type S = StoryObj

const tones: Dot['tone'][] = ['p', 'p', 'x', 'p', 'w', 'p', 'b']
const dots: Dot[] = tones.map((tone, i) => ({ key: String(i), tone, label: `run ${i + 1}` }))

export const Outcomes: S = {
  render: () => (
    <div style={{ padding: 16 }}>
      <DotChart dots={dots} slots={14} label="Outcomes, last 7 days" />
    </div>
  ),
}
export const OutcomesEmpty: S = {
  render: () => (
    <div style={{ padding: 16 }}>
      <DotChart dots={[]} slots={14} label="Outcomes, last 7 days" />
    </div>
  ),
}

const rows: EventRow[] = [
  { sequence: 1, time: '14:02:10.1', type: 'run_started' },
  { sequence: 2, time: '14:02:10.2', type: 'node_started', node: 'flaky' },
  { sequence: 3, time: '14:02:31.5', type: 'gate_check', node: 'flaky', detail: 'red' },
  { sequence: 4, time: '14:02:59.3', type: 'approval_requested', node: 'approve', tone: 'w' },
]
export const Events: S = { render: () => <div style={{ padding: 16 }}><EventLog rows={rows} emptyLabel="No events" /></div> }
// #232: a fixed time column and one detail column for all rows; in a narrow card the detail goes under its event type.
// Long identifiers wrap, none overflows, and a long event type leaves the details their room.
const longRows: EventRow[] = [
  { sequence: 7, time: '10:22:23 AM', type: 'run_started' },
  { sequence: 8, time: '10:22:23 AM', type: 'attempt_started', node: 'flaky', detail: 'attempt 2/3', tone: 'b' },
  { sequence: 9, time: '10:22:24 AM', type: 'source_workspace_changed', node: 'generate_release_notes.for_every_package' },
  { sequence: 10, time: '10:22:24 AM', type: 'y'.repeat(120), node: 'flaky', detail: 'attempt 2/3' },
  { sequence: 1024, time: '10:22:24 AM', type: 'attempt_finished', node: 'x'.repeat(90), detail: 'execution_error', tone: 'x' },
]
const must = (ok: boolean, message: string) => {
  if (!ok) throw new Error(message)
}
const eventsAt = (width: number, detail: 'below' | 'beside'): S => ({
  render: () => (
    <div style={{ width }} data-testid="events-frame">
      <EventLog rows={longRows} emptyLabel="No events" />
    </div>
  ),
  play: async ({ canvasElement }) => {
    const wide = overflowing(canvasElement.querySelector<HTMLElement>('[data-testid="events-frame"]')!)
    must(wide.length === 0, `wider than the card: ${wide.join(', ')}`)
    const cells = [...canvasElement.querySelectorAll('.event-log li')].map((li) => [...li.children].map((c) => c.getBoundingClientRect()))
    must(new Set(cells.map(([, , , d]) => Math.round(d!.left))).size === 1, 'all details start at the same place')
    for (const [, time, type, d] of cells) {
      must(Math.round(time!.width) === 92, `the time column is 92 px wide, not ${time!.width}`)
      must(d!.width >= width / 4, `the detail keeps its room, not ${d!.width} px`)
      if (detail === 'below') must(d!.top >= type!.bottom && d!.left === type!.left, 'the detail is under its event type')
      else must(d!.top === type!.top && d!.left >= type!.right, 'the detail is beside its event type')
    }
  },
})
export const EventsNarrowLongIdentifiers: S = eventsAt(360, 'below')
export const EventsWideLongIdentifiers: S = eventsAt(750, 'beside')
export const EventsEmpty: S = { render: () => <div style={{ padding: 16 }}><EventLog rows={[]} emptyLabel="No events" /></div> }

export const Timeline: S = {
  render: () => (
    <div style={{ padding: 16 }}>
      <DotTimeline
        label="Timeline, one dot per second"
        rows={[
          { name: 'fast', active: Array.from({ length: 30 }, (_, i) => i < 4) },
          { name: 'flaky', active: Array.from({ length: 30 }, (_, i) => i > 2 && i < 25) },
        ]}
      />
    </div>
  ),
}

export const Yaml: S = { render: () => <div style={{ padding: 16 }}><CodeView text={demoYaml} /></div> }
