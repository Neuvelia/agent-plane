import { useI18n } from '../i18n/context'
import type { NodeStatus } from '../reducer'

// Status is always a shape plus a word (the word is next to it or its label),
// never colour alone.

export function Check({ size = 16, stroke = 'var(--ok)' }: { size?: number; stroke?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke={stroke} strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M4 12.5 9 17.5 20 6.5" />
    </svg>
  )
}

export function Cross({ size = 16, stroke = 'var(--bad)' }: { size?: number; stroke?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 12 12" fill="none" stroke={stroke} strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
      <path d="M2.5 2.5l7 7M9.5 2.5l-7 7" />
    </svg>
  )
}

export function Spinner({ size = 16 }: { size?: number }) {
  return <span className="ri-spin" style={{ width: size, height: size }} aria-hidden="true" />
}

function Ring({ stroke = 'var(--muted)' }: { stroke?: string }) {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke={stroke} strokeWidth="2" strokeLinecap="round" aria-hidden="true">
      <circle cx="12" cy="12" r="8" />
    </svg>
  )
}

function Diamond() {
  return (
    <svg width="14" height="14" viewBox="0 0 12 12" aria-hidden="true">
      <path d="M6 1 11 6 6 11 1 6z" fill="var(--warn)" />
    </svg>
  )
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
