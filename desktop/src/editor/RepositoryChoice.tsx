import { useI18n } from '../i18n/context'
import { readyRepositories } from '../repositoryList'
import type { RepositoryEntry } from '../types'
import { Field } from '../ui/primitives'

// F2.13 requirement 11: the "Repository" choice of an agent template, in the
// New graph picker and in setup's first-graph step. "Fill in later" is the
// explicit default (no repository is preselected) and only `ready` entries are
// offered. With no ready entry there is nothing to choose, so nothing is shown
// and creating behaves exactly as F2.12.

/** The choice's state: the list as read (null while unread), the chosen entry id ("" is Fill in later) and its setter. */
export interface RepositoryChoiceState {
  items: RepositoryEntry[] | null
  value: string
  onChange: (id: string) => void
}

export function RepositoryChoice({ items, value, onChange }: RepositoryChoiceState) {
  const { t } = useI18n()
  const ready = readyRepositories(items)
  if (ready.length === 0) return null
  const id = 'template-repository'
  return (
    <div className="repo-choice" data-testid="template-repository">
      <Field label={t('picker.repo.label')} htmlFor={id}>
        <select id={id} className="input" value={ready.some((e) => e.id === value) ? value : ''} aria-describedby={`${id}-hint`} onChange={(e) => onChange(e.target.value)} data-testid="template-repository-select">
          <option value="">{t('picker.repo.later')}</option>
          {ready.map((e) => (
            <option key={e.id} value={e.id}>
              {e.label}
            </option>
          ))}
        </select>
      </Field>
      <span id={`${id}-hint`} className="mu">
        {t('picker.repo.hint')}
      </span>
    </div>
  )
}
