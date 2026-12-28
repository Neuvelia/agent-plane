import { useEffect, useState } from 'react'
import { useI18n } from '../i18n'
import { Button } from '../ui/primitives'
import { setSelectOp, type Binding } from './bindings'
import type { GraphDocument } from './useGraphDocument'

// The select field of a selected edge or graph input binding (F2.3b, ADR-0040).
// It sends set_edge_select and shows the engine's refusal as text: whether the
// pointer is valid and whether the selected member fits the target is the
// validator's answer, never decided here.

interface Props {
  g: GraphDocument
  binding: Binding
  readOnly: boolean
}

export function SelectEditor({ g, binding, readOnly }: Props) {
  const { t } = useI18n()
  const current = binding.select ?? ''
  const [text, setText] = useState(current)
  const [refusal, setRefusal] = useState<string | null>(null)
  // Another binding, or an undo: the field shows what the file says.
  useEffect(() => setText(current), [current, binding.from, binding.to])

  const apply = async (pointer: string) => {
    setRefusal(null)
    const r = await g.applyOps([setSelectOp(binding, pointer)], { quiet: true })
    if (!r.ok) setRefusal(r.message)
    else setText(pointer)
  }

  return (
    <div className="ed-select" data-testid="select-editor">
      <div className="row">
        <label htmlFor="edge-select-pointer">{t('editor.select.label')}</label>
        <input
          id="edge-select-pointer"
          className="input mono"
          value={text}
          data-unsaved={text !== current || undefined}
          placeholder="/result/count"
          disabled={readOnly}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && text !== current) void apply(text)
          }}
          aria-describedby="edge-select-help"
          data-testid="edge-select-input"
        />
        <Button size="sm" disabled={readOnly || text === current} onClick={() => void apply(text)} data-testid="edge-select-apply">
          {t('editor.select.apply')}
        </Button>
        {current !== '' && (
          <Button size="sm" disabled={readOnly} onClick={() => void apply('')} data-testid="edge-select-clear">
            {t('editor.select.clear')}
          </Button>
        )}
      </div>
      <p id="edge-select-help" className="mu">
        {t('editor.select.help')}
      </p>
      {refusal && (
        <p className="ed-refusal" role="alert" data-testid="edge-select-refusal">
          {t('editor.select.refused', { message: refusal })}
        </p>
      )}
    </div>
  )
}
