import { useReactFlow } from '@xyflow/react'
import { useCallback, useRef, useState } from 'react'
import { useI18n } from '../i18n/context'
import { addAfterOps, layoutFor, NEW_CARD, offer, sourceOf, spotAfter, type Plan, type Source } from './addAfter'
import { KindGlyph } from './glyphs'
import { NODE_TYPES, NODE_W } from './layout'
import { Menu, MenuItem, type Anchor, type MenuFocus } from './Menu'
import type { DocState } from './doc'
import type { Op } from './types'
import type { OpenAdd } from './AddPlus'
import type { GraphDocument } from './useGraphDocument'

// The menu behind a card's plus: it asks the engine which kinds can follow, then
// sends the chosen batch and leaves the new step selected, focused and on screen.

interface Open {
  source: Source
  anchor: Anchor
  focus: MenuFocus
  plans: Plan[]
}

interface Args {
  g: GraphDocument
  doc: DocState
  run: (ops: Op[]) => Promise<{ ok: boolean }>
  onAdded: (id: string) => void
  /** Shows why the engine could not be asked; null clears an earlier notice. */
  notify: (message: string | null) => void
}

export function useAddAfter({ g, doc, run, onAdded, notify }: Args) {
  const { t } = useI18n()
  const flow = useReactFlow()
  const [menu, setMenu] = useState<Open | null>(null)
  const asked = useRef(0)
  /** The step just added, until it is measured and can be brought into view. */
  const reveal = useRef<string | null>(null)
  const def = doc.analysis.definition

  const close = useCallback((opts?: { refocus: boolean }) => {
    asked.current++
    setMenu((m) => {
      if (opts?.refocus && m?.anchor.kind === 'element') m.anchor.el.focus()
      return null
    })
  }, [])

  const open = useCallback<OpenAdd>(
    (node, port, el, focus) => {
      const source = def && sourceOf(def, doc.analysis.nodeTypes, node, port)
      if (!def || !source) return
      const mine = ++asked.current
      notify(null)
      // One kind without a verdict fails the whole question: a shorter menu would read as the engine's answer.
      void Promise.all(NODE_TYPES.map((kind) => offer(def, source, kind, g.previewOps, doc.analysis.diagnostics))).then(
        (plans) => {
          if (mine !== asked.current) return
          setMenu({ source, focus, anchor: { kind: 'element', el, align: 'start' }, plans: plans.filter((p): p is Plan => p !== null) })
        },
        (e: unknown) => {
          if (mine !== asked.current) return
          notify(t('editor.v2.addAfterFailed', { message: e instanceof Error ? e.message : String(e) }))
        },
      )
    },
    [def, doc.analysis.nodeTypes, doc.analysis.diagnostics, g.previewOps, notify, t],
  )

  const add = (plan: Plan) => {
    close()
    if (!def) return
    const rects = flow.getNodes().map((n) => ({ id: n.id, x: n.position.x, y: n.position.y, w: n.measured?.width ?? NODE_W, h: n.measured?.height ?? NEW_CARD.h }))
    const from = rects.find((r) => r.id === plan.source.node)
    if (!from) return
    const shown = Object.fromEntries(rects.map((r) => [r.id, { x: r.x, y: r.y }]))
    const layout = layoutFor(def, shown, plan.id, spotAfter(from, rects, NEW_CARD))
    reveal.current = plan.id
    void run(addAfterOps(plan, layout)).then((r) => {
      if (!r.ok) {
        reveal.current = null
        return
      }
      onAdded(plan.id)
    })
  }

  const openKey = menu ? `${menu.source.node}|${menu.source.create ? '' : menu.source.port}` : null
  // The items stay while the menu animates out.
  const last = useRef<Open | null>(null)
  if (menu) last.current = menu
  const shown = last.current
  const label = shown ? t('editor.v2.addAfter', { step: shown.source.node }) : t('editor.v2.addStep')
  const view = (
    <Menu open={!!menu} anchor={menu?.anchor ?? null} onClose={close} label={label} width={300} initialFocus={menu?.focus} testId="add-after-menu">
      {shown && shown.plans.length === 0 && <p className="v2-mempty mu">{t('editor.v2.addAfterNone')}</p>}
      {shown?.plans.map((plan) => {
        const kind = plan.kind as (typeof NODE_TYPES)[number]
        return (
          <MenuItem
            key={kind}
            icon={<KindGlyph type={kind} size={14} />}
            label={
              <span className="v2-mi-two">
                <b>{t(`editor.type.${kind}`)}</b>
                <span>{t(`editor.v2.typeHint.${kind}`)}</span>
              </span>
            }
            onSelect={() => add(plan)}
            testId={`add-after-${kind}`}
          />
        )
      })}
    </Menu>
  )
  return { open, close, openKey, view, reveal }
}
