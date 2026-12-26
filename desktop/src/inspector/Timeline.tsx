import type { CSSProperties } from 'react'
import { useI18n } from '../i18n/context'
import { displayText } from '../editor/valueText'
import { SafeText } from '../safeText'
import type { MessageKey } from '../i18n'
import type { NodeStatus } from '../reducer'
import { clock, TYPE_KEYS, type AttemptStep, type Selection, type Step } from './model'
import { StatusGlyph } from './glyphs'

// "What happened": the steps in dependency order, loop attempts nested under
// their node with a bar and the check's reason. Rows are real buttons; the
// selected one carries aria-current="step".

const STATUS_WORD: Partial<Record<NodeStatus, MessageKey>> = {
  succeeded: 'ri.state.succeeded',
  failed: 'ri.state.failed',
  running: 'ri.state.running',
  retrying: 'ri.state.running',
  waiting_human: 'ri.state.waiting',
  skipped: 'ri.state.notStarted',
  pending: 'ri.state.notStarted',
  ready: 'ri.state.notStarted',
  cancelled: 'ri.state.cancelled',
  interrupted: 'ri.state.interrupted',
}

const NOT_RUN: ReadonlySet<NodeStatus> = new Set(['pending', 'ready', 'skipped', 'cancelled'])

function useTypeWord() {
  const { t } = useI18n()
  return (type: string) => (TYPE_KEYS[type] ? t(TYPE_KEYS[type]) : type || t('ri.type.unknown'))
}

function stepSubtitle(s: Step, t: ReturnType<typeof useI18n>['t'], typeWord: string, runActive: boolean): string {
  const word = s.status === 'pending' && runActive ? t('ri.state.waitingTurn') : t(STATUS_WORD[s.status] ?? 'ri.state.notStarted')
  const last = s.attempts[s.attempts.length - 1]
  if (!last || s.max <= 1) return t('ri.step.sub', { type: typeWord, state: word })
  if (last.state === 'running') return t('ri.step.subRunning', { type: typeWord, n: last.number, max: s.max })
  return t('ri.step.subAttempts', { type: typeWord, state: word, n: last.number, max: s.max })
}

function AttemptRow({ step, a, selected, onSelect }: { step: Step; a: AttemptStep; selected: boolean; onSelect: (s: Selection) => void }) {
  const { t } = useI18n()
  const label = a.state === 'running' ? t(a.number > 1 ? 'ri.attempt.working' : 'ri.attempt.workingFirst') : a.state === 'interrupted' ? t('ri.attempt.interrupted') : (a.reason ?? t(a.state === 'passed' ? 'ri.attempt.passed' : 'ri.attempt.failed'))
  const bar = { '--w': `${Math.round(24 + a.share * 96)}px` } as CSSProperties
  return (
    <li className="ri-enter">
      <button
        type="button"
        className={`ri-step ri-att${selected ? ' sel' : ''}`}
        aria-current={selected ? 'step' : undefined}
        onClick={() => onSelect({ kind: 'attempt', node: step.id, attempt: a.id })}
        data-testid={`ri-attempt-${a.number}`}
        data-state={a.state}
      >
        <span className="tx">
          <span className="nm">{t('ri.attempt.title', { n: a.number })}</span>
          {a.state === 'running' || a.state === 'interrupted' ? (
            <span className={`ty${a.state === 'running' ? ' live' : ''}`}><SafeText text={label} /></span>
          ) : (
            <span className={`ri-bars ${a.state}`}>
              <i style={bar} aria-hidden="true" />
              <span title={displayText(label)}><SafeText text={label} /></span>
            </span>
          )}
        </span>
        <span className="t">{a.state === 'running' ? t('ri.attempt.runningTime') : clock(a.durationMs)}</span>
      </button>
    </li>
  )
}

function StepRow({ s, selection, onSelect, runActive }: { s: Step; selection: Selection | null; onSelect: (s: Selection) => void; runActive: boolean }) {
  const { t } = useI18n()
  const typeWord = useTypeWord()(s.type)
  const nested = s.attempts.length > 0 && s.max > 1
  const selected = selection?.kind === 'node' && selection.node === s.id
  return (
    <li className="ri-node" data-testid={`ri-step-${s.id}`} data-status={s.status}>
      <button type="button" className={`ri-step${NOT_RUN.has(s.status) ? ' skip' : ''}${selected ? ' sel' : ''}`} aria-current={selected ? 'step' : undefined} onClick={() => onSelect({ kind: 'node', node: s.id })}>
        <span className="gl">
          <StatusGlyph status={s.status} />
        </span>
        <span className="tx">
          <span className="nm">{s.id}</span>
          <span className="ty">{stepSubtitle(s, t, typeWord, runActive)}</span>
        </span>
        {s.status !== 'running' && s.status !== 'retrying' && clock(s.durationMs) && <span className="t">{clock(s.durationMs)}</span>}
      </button>
      {nested && (
        <ol aria-label={t('ri.attempts', { node: s.id })}>
          {s.attempts.map((a) => (
            <AttemptRow key={a.id} step={s} a={a} selected={selection?.kind === 'attempt' && selection.attempt === a.id} onSelect={onSelect} />
          ))}
          {s.upcoming !== undefined && (
            <li className="ri-enter">
              <div className="ri-step ri-att skip" data-testid="ri-attempt-upcoming">
                <span className="tx">
                  <span className="nm">{t('ri.attempt.title', { n: s.upcoming })}</span>
                  <span className="ty">{t('ri.attempt.onlyIf', { n: s.upcoming - 1 })}</span>
                </span>
              </div>
            </li>
          )}
          {s.exhausted && (
            <li className="ri-stop ri-enter" data-testid="ri-stop">
              <svg width="14" height="14" viewBox="0 0 12 12" aria-hidden="true">
                <circle cx="6" cy="6" r="5.5" fill="currentColor" />
                <path d="M6 3.2v3.4M6 8.6v.1" stroke="var(--bg)" strokeWidth="1.5" strokeLinecap="round" />
              </svg>
              {t('ri.stopped')}
            </li>
          )}
        </ol>
      )}
    </li>
  )
}

export function Timeline({ list, selection, onSelect, note, runActive }: { list: readonly Step[]; selection: Selection | null; onSelect: (s: Selection) => void; note?: { node: string; kept: string[] }; runActive: boolean }) {
  const { t } = useI18n()
  return (
    <nav className="ri-tl" aria-label={t('ri.happened')} data-testid="ri-timeline">
      <h2>{t('ri.happened')}</h2>
      {list.length === 0 ? (
        <p className="ri-note">{t('ri.noSteps')}</p>
      ) : (
        <ol>
          {list.map((s) => (
            <StepRow key={s.id} s={s} selection={selection} onSelect={onSelect} runActive={runActive} />
          ))}
        </ol>
      )}
      {note && (
        <p className="ri-note" data-testid="ri-retry-note">
          {t('ri.retryNote.before')}
          <span className="mono">{note.node}</span>
          {t('ri.retryNote.middle')}
          <span className="mono">{note.kept.join(', ')}</span>
          {t(note.kept.length === 1 ? 'ri.retryNote.afterOne' : 'ri.retryNote.afterMany')}
        </p>
      )}
      <button type="button" className={`ri-step ri-ov${selection?.kind === 'overview' ? ' sel' : ''}`} aria-current={selection?.kind === 'overview' ? 'step' : undefined} onClick={() => onSelect({ kind: 'overview' })} data-testid="ri-overview">
        <span className="gl">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
            <path d="M4 19V9M10 19V5M16 19v-7M22 19H2" />
          </svg>
        </span>
        <span className="tx">
          <span className="nm">{t('ri.overview')}</span>
          <span className="ty">{t('ri.overviewSub')}</span>
        </span>
      </button>
    </nav>
  )
}
