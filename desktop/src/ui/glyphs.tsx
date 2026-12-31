import { Icon, type IconName } from './icons'
import type { NodeStatus } from '../reducer'

export type GlyphKind = 'ok' | 'bad' | 'warn' | 'paused' | 'approval' | 'running' | 'idle'

const shapes: Record<GlyphKind, [IconName, string]> = {
  ok: ['ok', 'ok'],
  bad: ['error', 'bad'],
  warn: ['warning', 'warn'],
  paused: ['paused', 'warn'],
  approval: ['approval', 'warn'],
  running: ['running', 'brand'],
  idle: ['idle', 'muted'],
}

export function Glyph({ kind }: { kind: GlyphKind }) {
  const [name, tone] = shapes[kind]
  return <Icon name={name} color={'var(--' + tone + ')'} size={12} className={kind === 'running' ? 'glyph glyph-spin' : 'glyph'} />
}

const NODE_GLYPH: Record<NodeStatus, GlyphKind> = {
  pending: 'idle',
  ready: 'idle',
  running: 'running',
  retrying: 'running',
  waiting_human: 'approval',
  succeeded: 'ok',
  failed: 'bad',
  skipped: 'idle',
  cancelled: 'idle',
  interrupted: 'paused',
}

export const nodeGlyph = (status: NodeStatus): GlyphKind => NODE_GLYPH[status]
