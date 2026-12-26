import { useState, type ReactNode } from 'react'
import { MAX_CONTEXT_FILES } from './approvalContext'
import { useI18n } from './i18n/context'
import { SafeText } from './safeText'
import { Button, Tag } from './ui/primitives'

// The changed files of one node a human gate depends on (F2.10): the first
// MAX_CONTEXT_FILES, and all of them on request. The caller draws each line.

export function ContextFileLines({ files, outside, line }: { files: string[]; outside: number; line: (key: string, content: ReactNode) => ReactNode }) {
  const { t } = useI18n()
  const [all, setAll] = useState(false)
  const hidden = files.length - MAX_CONTEXT_FILES
  return (
    <>
      {(all ? files : files.slice(0, MAX_CONTEXT_FILES)).map((f, i) =>
        line(
          `file:${f}`,
          <span data-testid="context-file">
            <SafeText text={f} />
            {i < outside && <> <Tag>{t('approval.context.outside')}</Tag></>}
          </span>,
        ),
      )}
      {hidden > 0 &&
        line(
          'toggle',
          <span className="context-toggle">
            {!all && <span className="mu">{t('approval.context.more', { count: hidden })}</span>}
            <Button size="sm" aria-expanded={all} onClick={() => setAll(!all)} data-testid="context-files-toggle">
              {all ? t('approval.context.showFewer') : t('approval.context.showAll', { count: files.length })}
            </Button>
          </span>,
        )}
    </>
  )
}
