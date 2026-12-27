import { useI18n } from '../i18n/context'
import { Glyph } from './glyphs'
import { focusForClick, focusForKey, type MenuFocus } from './Menu'

// The plus at the end of a step (F2.1b requirement 6). It is drawn outside the
// card's box, so measured card sizes and the automatic layout do not change.

export type OpenAdd = (node: string, port: string | undefined, el: HTMLElement, focus: MenuFocus) => void

interface Props {
  node: string
  /** The output it continues from; absent on a step without outputs. */
  port?: string
  /** More than one output: the name says which. */
  named?: boolean
  /** The output is read already: shown on hover, focus and selection only. */
  used?: boolean
  open: boolean
  onOpen: OpenAdd
}

export function AddPlus({ node, port, named, used, open, onOpen }: Props) {
  const { t } = useI18n()
  const label = named && port ? t('editor.v2.addAfterPort', { step: node, port }) : t('editor.v2.addAfter', { step: node })
  return (
    <span className={`v2-plus${port === undefined ? ' end' : ''}${used ? ' used' : ''}${open ? ' open' : ''}`}>
      <button
        type="button"
        className="nodrag nopan"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={label}
        title={label}
        onClick={(e) => {
          e.stopPropagation()
          onOpen(node, port, e.currentTarget, focusForClick(e))
        }}
        onKeyDown={(e) => {
          const focus = focusForKey(e.key)
          // Enter and Space click the button; the card and the canvas must not act on them too.
          if (e.key === 'Enter' || e.key === ' ') e.stopPropagation()
          if (!focus) return
          e.preventDefault()
          e.stopPropagation()
          onOpen(node, port, e.currentTarget, focus)
        }}
        data-testid={port === undefined ? `add-after-${node}` : `add-after-${node}.${port}`}
      >
        <Glyph name="plus" size={12} width={2.4} />
      </button>
    </span>
  )
}
