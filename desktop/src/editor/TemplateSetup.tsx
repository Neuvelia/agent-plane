import { useEffect, useRef, useState } from 'react'
import type { CapabilityReport } from '../capabilities'
import { useI18n } from '../i18n'
import type { MessageKey } from '../i18n'
import { useListedRepositories } from '../repositoryList'
import { offersAgent, offersRepository } from '../templateFill'
import { templateDraft, type TemplateEntry } from '../templates'
import { Button } from '../ui/primitives'
import { AgentChoice } from './AgentChoice'
import { RepositoryChoice } from './RepositoryChoice'
import { fillFor, useAgentChoice, type CreateChoice } from './TemplatePicker'

// The question between a start card and its new graph (F2.12 requirement 13): the
// same "AI agent" and "Repository" choices as the New graph picker, for one
// template. Both may be left for later. Escape and Cancel create nothing.

interface TemplateSetupProps {
  entry: TemplateEntry
  report: CapabilityReport | null
  onCreate: CreateChoice
  onCancel: () => void
}

export function TemplateSetup({ entry, report, onCreate, onCancel }: TemplateSetupProps) {
  const { t } = useI18n()
  const ref = useRef<HTMLDialogElement>(null)
  const items = useListedRepositories()
  const [repository, setRepository] = useState('')
  const agent = useAgentChoice(report)
  useEffect(() => {
    const d = ref.current
    if (d && !d.open && typeof d.showModal === 'function') d.showModal()
    d?.querySelector('select')?.focus()
    return () => d?.close()
  }, [])
  // Closing the dialog before the parent unmounts it is what returns focus to the card.
  const leave = (then: () => void) => {
    ref.current?.close()
    then()
  }
  return (
    <dialog
      ref={ref}
      className="picker"
      aria-labelledby="template-setup-title"
      aria-describedby="template-setup-intro"
      data-testid="template-setup"
      onCancel={(e) => {
        e.preventDefault()
        leave(onCancel)
      }}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault()
          leave(() => onCreate((label) => templateDraft(entry, label), fillFor(entry, agent, items, repository)))
        }}
      >
        <h2 id="template-setup-title">{t(`templates.${entry.id}.title` as MessageKey)}</h2>
        <p id="template-setup-intro" className="mu">
          {t('start.setup.intro')}
        </p>
        <div className="picker-fill">
          {offersAgent(entry.id) && <AgentChoice {...agent} />}
          {offersRepository(entry.id) && <RepositoryChoice items={items} value={repository} onChange={setRepository} />}
        </div>
        <div className="row picker-actions">
          <Button onClick={() => leave(onCancel)} data-testid="setup-cancel">
            {t('picker.cancel')}
          </Button>
          <Button type="submit" variant="primary" data-testid="setup-create">
            {t('picker.create')}
          </Button>
        </div>
      </form>
    </dialog>
  )
}
