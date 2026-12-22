import { useI18n } from '../../i18n/context'
import type { MessageKey } from '../../i18n'
import { useListedRepositories } from '../../repositoryList'
import type { RepositoryStatus } from '../../types'
import type { JsonValue } from '../types'

// "Choose from repository list" for the Agent workspace (F2.13 requirement 10). The list is read
// through the id-only bridge call; a path is display text and becomes the value of one edit only
// when the person chooses it. Typing a path by hand stays possible in the field above.

const STATUS_KEY: Record<RepositoryStatus, MessageKey> = {
  ready: 'settings.repositories.status.ready',
  missing: 'settings.repositories.status.missing',
  not_accessible: 'settings.repositories.status.not_accessible',
  not_git_repository: 'settings.repositories.status.not_git_repository',
  not_repository_root: 'settings.repositories.status.not_repository_root',
  no_commit: 'settings.repositories.status.no_commit',
  git_unavailable: 'settings.repositories.status.git_unavailable',
  unknown: 'settings.repositories.status.unknown',
}

interface Props {
  value: unknown
  id: string
  onChoose: (path: JsonValue) => unknown
}

export function WorkspacePicker({ value, id, onChoose }: Props) {
  const { t } = useI18n()
  const items = useListedRepositories()
  if (items === null) return null
  const matched = typeof value === 'string' ? items.find((e) => e.path === value) : undefined
  return (
    <div className="row" data-testid="workspace-picker">
      {items.length === 0 ? (
        <span className="mu" data-testid="workspace-picker-empty">
          {t('inspector.repo.empty')}
        </span>
      ) : (
        <select id={id} className="input" value="" aria-label={t('inspector.repo.choose')} aria-describedby={matched ? `${id}-from` : undefined} onChange={(e) => e.target.value && e.target.value !== value && onChoose(e.target.value)} data-testid="workspace-picker-select">
          <option value="">{t('inspector.repo.choose')}</option>
          {items.map((e) => (
            <option key={e.id} value={e.path} disabled={e.status !== 'ready'}>
              {e.status === 'ready' ? e.label : t('inspector.repo.notReady', { label: e.label, status: t(STATUS_KEY[e.status]) })}
            </option>
          ))}
        </select>
      )}
      {matched && (
        <span className="mu" id={`${id}-from`} data-testid="workspace-picker-from">
          {t('inspector.repo.from', { label: matched.status === 'ready' ? matched.label : t('inspector.repo.notReady', { label: matched.label, status: t(STATUS_KEY[matched.status]) }) })}
        </span>
      )}
    </div>
  )
}
