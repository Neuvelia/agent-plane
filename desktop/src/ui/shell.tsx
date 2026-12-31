import type { ReactNode } from 'react'
import { useI18n } from '../i18n'
import type { MessageKey } from '../i18n'
import { Icon, type IconName } from './icons'
import { AvatarFace, useProfileDisplay } from './profileAvatar'

export interface NavEntry {
  id: string
  icon: IconName
  label: MessageKey
  badge?: number
  active?: boolean
  onSelect?: () => void
  /** Deferred surface: shown greyed out, not a link, not a tab stop, does nothing. */
  disabled?: boolean
}

function Entry({ e }: { e: NavEntry }) {
  const { t } = useI18n()
  if (e.disabled) {
    // aria-disabled on a non-interactive element: skipped by Tab, no handler.
    return (
      <div className="nav disabled" aria-disabled="true" title={t('nav.soonHint')} data-testid={`nav-${e.id}`}>
        <span className="nav-label">{t(e.label)}</span>
        <span className="soon">{t('nav.soon')}</span>
      </div>
    )
  }
  return (
    <button type="button" className={e.active ? 'nav on' : 'nav'} aria-current={e.active ? 'page' : undefined} onClick={e.onSelect} data-testid={`nav-${e.id}`}>
      <Icon name={e.icon} size={21} />
      <span className="nav-label">{t(e.label)}</span>
      {e.badge ? (
        <span className="nav-count" data-testid="approvals-badge">
          {e.badge}
        </span>
      ) : null}
    </button>
  )
}

export interface SidebarProps {
  /** The primary action on the rail ("New run"). */
  primary?: NavEntry
  entries: NavEntry[]
  /** Recent runs, supplied by the app (the shell holds no data). */
  recent?: ReactNode
  projects?: ReactNode
  deferred: NavEntry[]
  footer?: NavEntry[]
  /** The profile row at the foot (F2.5c profile menu); without it the static placeholder row is drawn. */
  profile?: ReactNode
}

/** Sidebar of the Tarmind Dashboard UX canvas (F2.5b): New run, navigation, recent runs, later surfaces, footer with the profile. */
export function Sidebar({ primary, entries, projects, recent, deferred, footer = [], profile }: SidebarProps) {
  const { t } = useI18n()
  const me = useProfileDisplay()
  return (
    <nav className="side" aria-label={t('nav.main')}>
      <div className="side-drag" aria-hidden="true" />
      {primary && (
        <button type="button" className={primary.active ? 'side-new on' : 'side-new'} aria-current={primary.active ? 'page' : undefined} onClick={primary.onSelect} data-testid={`nav-${primary.id}`}>
          <Icon name={primary.icon} size={21} />
          <span className="nav-label">{t(primary.label)}</span>
        </button>
      )}
      <div className="side-group">
        {entries.map((e) => (
          <Entry key={e.id} e={e} />
        ))}
      </div>
      <div className="side-context">
        {projects}
        {recent}
        {deferred.length > 0 && (
          <details className="side-fold">
            <summary className="side-sec" data-testid="side-later-toggle" id="side-later">{t('nav.later')}<Icon name="chevronUp" size={13} /></summary>
            <div className="side-group" role="group" aria-labelledby="side-later">
              {deferred.map((e) => (
                <Entry key={e.id} e={{ ...e, disabled: true }} />
              ))}
            </div>
          </details>
        )}
      </div>
      <div className="side-foot">
        {footer.map((e) => (
          <Entry key={e.id} e={e} />
        ))}
        {profile ?? (
          <div className="side-me">
            <span className="avatar" aria-hidden="true" data-testid="profile">
              <AvatarFace initials={me.initials} />
            </span>
            <span className="side-me-name" title={me.shown} dir="auto">
              <span className="sr-only">{t('topbar.profile')}: </span>
              {me.shown}
            </span>
          </div>
        )}
      </div>
    </nav>
  )
}

/** Narrow rail for canvas screens: icons only, each with an accessible name. */
export function IconRail({ entries }: { entries: NavEntry[] }) {
  const { t } = useI18n()
  return (
    <nav className="rail" aria-label={t('nav.main')}>
      {entries.map((e) => (
        <button key={e.id} type="button" className={e.active ? 'rail-item on' : 'rail-item'} title={t(e.label)} aria-current={e.active ? 'page' : undefined} onClick={e.onSelect} data-testid={`nav-${e.id}`}>
          <Icon name={e.icon} size={18} />
          <span className="sr-only">{t(e.label)}</span>
          {e.badge ? (
            <span className="badge rail-badge" data-testid="approvals-badge">
              {e.badge}
            </span>
          ) : null}
        </button>
      ))}
    </nav>
  )
}

/** The command palette trigger (F2.5d): its shortcut as written on screen and for assistive technology. */
export interface SearchTrigger {
  onOpen: () => void
  /** "Ctrl K" or "⌘ K". */
  keys: string
  /** aria-keyshortcuts value, e.g. "Control+K". */
  ariaKeys: string
}

/** Bar above the page content: connection state and Search (F2.5d) at the right (the profile sits in the sidebar footer).
 *  On macOS the window has no native title bar, so this bar (with the sidebar's
 *  drag strip) is the drag area (see styles.css `.mac`). */
export function GlobalBar({ lost, starting = false, crumbs, search }: { lost: boolean; starting?: boolean; crumbs?: ReactNode[]; search?: SearchTrigger }) {
  const { t } = useI18n()
  return (
    <header className="global-bar">
      {crumbs ? <TopBar crumbs={crumbs} /> : <span />}
      <div className="g-right">
        <button type="button" popoverTarget="agent-popover" aria-haspopup="dialog" title={t('settings.nav.agents')} className={`conn ${lost ? 'bad' : starting ? '' : 'ok'}`} data-testid="connection-indicator">
          <span className="dot sm" aria-hidden="true" />
          {t(starting ? 'topbar.starting' : lost ? 'topbar.lost' : 'topbar.connected')}
          <Icon name="chevronUp" size={12} />
        </button>
        {search && (
          <span className="search-trigger">
            <button type="button" className="ib-btn ghost sm" onClick={search.onOpen} aria-label={t('palette.triggerLabel')} aria-keyshortcuts={search.ariaKeys} aria-haspopup="dialog" title={`${t('palette.triggerLabel')} (${search.keys})`} data-testid="palette-open">
              <Icon name="search" size={14} />
              {t('palette.trigger')}
            </button>
            <kbd aria-hidden="true">{search.keys}</kbd>
          </span>
        )}
      </div>
    </header>
  )
}

export function TopBar({ crumbs }: { crumbs: ReactNode[] }) {
  const { t } = useI18n()
  return (
    // A nav, not a header: the global bar is the page's only banner landmark.
    <nav className="topbar" aria-label={t('topbar.breadcrumb')}>
      <div className="crumbs">
        {crumbs.map((c, i) => (
          <span key={i} className={i === crumbs.length - 1 ? 'crumb cur' : 'crumb'}>
            {c}
          </span>
        ))}
      </div>
    </nav>
  )
}
