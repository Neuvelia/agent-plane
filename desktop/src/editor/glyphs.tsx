import { Icon, kindIcon } from '../ui/icons'

export { Icon as Glyph, type IconName as GlyphName } from '../ui/icons'

export const PlaySmall = ({ size = 12 }) => <Icon name="play" size={size} />
export const ErrorMark = ({ size = 14 }) => <Icon name="error" size={size} color="var(--bad)" className="g-err" />
export const WarnMark = ({ size = 14, color = 'var(--warn)' }) => <Icon name="warning" size={size} color={color} className="g-warn" />
export const OkMark = ({ size = 14 }) => <Icon name="ok" size={size} color="var(--ok)" />

export function KindGlyph({ type, size = 12 }: { type: string; size?: number }) {
  return <Icon name={kindIcon(type)} size={size} />
}
