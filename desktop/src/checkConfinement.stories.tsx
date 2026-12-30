import type { Meta, StoryObj } from '@storybook/react-vite'
import { permissionsOutcome, type CheckConfinement, type PermissionsReady } from './permissionsModel'
import { PermissionsPanel } from './permissionsView'

// F3.9f requirement 12: what the permissions panel says of a protected test
// command. The answers have the engine's typed shape.

const meta: Meta = { title: 'Screens/Protected test command' }
export default meta
type S = StoryObj

const limits: CheckConfinement = { required: true, held: true, network: true, writes: true, credentials: true, localhost: 'private' }
const refusal = 'node "work": its check cannot be held to confinement: required: the network cannot be taken away: the system does not allow a new namespace'
const network = { name: 'network', request: 'unrestricted (not declared)', value: [], state: 'unobserved', applied: false }

function answer(mode: string, check: CheckConfinement): PermissionsReady {
  const node = { id: 'work', type: 'shell', secrets: [], check, permissions: [network] }
  const blockers = check.code ? [{ code: check.code, node: 'work', path: 'nodes.work', message: check.message, suggestion: '' }] : []
  const outcome = permissionsOutcome(200, { status: 'valid', hash: 'h', report: { version: 1, mode, nodes: [node] }, blockers, sources: {} })
  if (outcome.kind !== 'ready') throw new Error(`story: ${outcome.kind}`)
  return outcome
}

const panel = (mode: string, check: CheckConfinement): S => ({
  render: () => (
    <div style={{ padding: 20, maxWidth: 620 }}>
      <PermissionsPanel view={answer(mode, check)} />
    </div>
  ),
  play: ({ canvasElement }) => {
    const items = canvasElement.querySelectorAll('[data-testid="permission-check"] li')
    if (items.length < 3) throw new Error(`story: ${items.length} limits shown`)
  },
})

export const Held: S = panel('enforce', limits)
export const CannotBeHeld: S = panel('enforce', { ...limits, held: false, localhost: undefined, code: 'E_CONFINEMENT_UNAVAILABLE', message: refusal })
export const NoLocalhost: S = panel('enforce', { ...limits, required: false, credentials: false, localhost: 'unavailable' })
export const AuditMode: S = panel('audit', limits)
