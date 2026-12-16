import { useMemo } from 'react'
import type { AriaLabelConfig } from '@xyflow/react'
import { useI18n } from './i18n/context'

// React Flow's own screen-reader texts, in the interface language (audit 2026-11-29: the
// defaults were English in the Polish UI). Used by the run map and the graph editor canvas.
export function useFlowAriaLabels(): Partial<AriaLabelConfig> {
  const { t } = useI18n()
  return useMemo(
    () => ({
      'node.a11yDescription.default': t('flow.node'),
      'node.a11yDescription.keyboardDisabled': t('flow.nodeMove'),
      'node.a11yDescription.ariaLiveMessage': ({ direction, x, y }: { direction: string; x: number; y: number }) => t('flow.moved', { direction, x, y }),
      'edge.a11yDescription.default': t('flow.edge'),
      'controls.ariaLabel': t('flow.controls'),
      'controls.zoomIn.ariaLabel': t('flow.zoomIn'),
      'controls.zoomOut.ariaLabel': t('flow.zoomOut'),
      'controls.fitView.ariaLabel': t('flow.fit'),
      'controls.interactive.ariaLabel': t('flow.interactive'),
      'minimap.ariaLabel': t('flow.minimap'),
      'handle.ariaLabel': t('flow.handle'),
    }),
    [t],
  )
}
