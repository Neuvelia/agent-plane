import { useMemo, useState } from 'react'
import { useI18n } from '../i18n'
import { NO_REPO, repoLabels, repoOf } from '../runsFilter'
import type { RunSummary } from '../types'
import { Icon } from './icons'

export function Projects({ runs, selected, onSelect }: {
  runs?: RunSummary[]
  selected?: string
  onSelect: (repo: string) => void
}) {
  const { t } = useI18n()
  const [query, setQuery] = useState('')
  const projects = useMemo(() => {
    const labels = repoLabels(runs ?? [])
    if (runs?.some(run => repoOf(run) === NO_REPO)) labels.set(NO_REPO, t('runs.noRepo'))
    return [...labels].sort((a, b) => a[1].localeCompare(b[1]))
  }, [runs, t])
  const matches = projects.filter(([, name]) => name.toLowerCase().includes(query.trim().toLowerCase()))
  return (
    <details className="side-fold" open>
      <summary className="side-sec" data-testid="side-projects-toggle">{t('nav.projects')}<Icon name="chevronUp" size={13} /></summary>
      <div className="projects" role="group" aria-label={t('nav.projects')}>
        {projects.length > 0 && (
          <label className="side-search">
            <Icon name="search" size={16} />
            <input type="search" value={query} onChange={event => setQuery(event.target.value)} placeholder={t('nav.findProject')} aria-label={t('nav.findProject')} />
          </label>
        )}
        <button type="button" aria-pressed={selected === ''} onClick={() => onSelect('')}>
          <Icon name="projects" size={18} />{t('nav.allProjects')}
        </button>
        {matches.map(([id, name]) => (
          <button type="button" key={id} aria-pressed={selected === id} onClick={() => onSelect(id)}>
            <span className="project-icon" aria-hidden="true">{Array.from(name)[0]}</span>
            <bdi title={name}>{name}</bdi>
          </button>
        ))}
        {projects.length > 0 && !matches.length && <span role="status">{t('nav.noMatches')}</span>}
      </div>
    </details>
  )
}
