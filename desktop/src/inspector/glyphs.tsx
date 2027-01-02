import { useI18n } from '../i18n'
import type { NodeStatus } from '../reducer'
import { Icon } from '../ui/icons'

export function Check({ size = 16, stroke = 'var(--ok)' }) {
  return <Icon name="ok" size={size} color={stroke} />
}

export function Cross({ size = 16, stroke = 'var(--bad)' }) {
  return <Icon name="error" size={size} color={stroke} />
}

export function Spinner({ size = 16 }) {
  return <Icon name="running" size={size} color="var(--brand)" className="ri-spin" />
}

export function Ring({ stroke = 'var(--muted)' }) {
  return <Icon name="idle" color={stroke} />
}

function Diamond() {
  return <Icon name="approval" color="var(--warn)" />
}

const LABEL: Record<NodeStatus, 'ri.state.succeeded' | 'ri.state.failed' | 'ri.state.running' | 'ri.state.waiting' | 'ri.state.notStarted' | 'ri.state.cancelled' | 'ri.state.interrupted'> = {
  succeeded: 'ri.state.succeeded',
  failed: 'ri.state.failed',
  running: 'ri.state.running',
  retrying: 'ri.state.running',
  waiting_human: 'ri.state.waiting',
  pending: 'ri.state.notStarted',
  ready: 'ri.state.notStarted',
  skipped: 'ri.state.notStarted',
  cancelled: 'ri.state.cancelled',
  interrupted: 'ri.state.interrupted',
}

/** The node glyph of the timeline, with its status as the accessible name. */
export function StatusGlyph({ status }: { status: NodeStatus }) {
  const { t } = useI18n()
  const shape =
    status === 'succeeded' ? <Check /> : status === 'failed' ? <Cross /> : status === 'running' || status === 'retrying' ? <Spinner /> : status === 'waiting_human' ? <Diamond /> : status === 'interrupted' || status === 'cancelled' ? <Ring stroke="var(--warn)" /> : <Ring />
  return (
    <span role="img" aria-label={t(LABEL[status])} className="ri-glyph" data-status={status}>
      {shape}
    </span>
  )
}
