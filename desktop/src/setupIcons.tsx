import { Icon, kindIcon } from './ui/icons'

export function NodeGlyph({ kind, size = 18 }: { kind: string; size?: number }) {
  return <Icon name={kindIcon(kind)} size={size} color={kind === 'agent' ? 'var(--brand)' : 'var(--fg)'} />
}

export function Arrow() {
  return <Icon name="arrowRight" size={14} />
}
