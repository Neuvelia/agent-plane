import { useState, type ReactNode } from 'react'
import { agentsRunOn } from '../settings/agentConfig'
import type { CapabilityReport } from '../capabilities'
import { useI18n } from '../i18n'
import type { MessageKey } from '../i18n'
import { offersAgent, offersRepository } from '../templateFill'
import { PREVIEW, previewOf } from '../templatePreview'
import { noticesFor, startTemplates, templateDraft, type Notice, type TemplateEntry } from '../templates'
import { Glyph } from './glyphs'
import { chord } from './Menu'
import { NoticeText, useAgentChoice, useReport, usable, type CreateChoice } from './TemplatePicker'
import { TemplateSetup } from './TemplateSetup'
import type { GraphDocument } from './useGraphDocument'

// The editor with no graph open (F2.12 requirement 13): the templates as cards
// with a small drawing of their steps, a blank graph, and the recent graphs.
// A card creates its graph at once; one with an agent or a repository to choose
// asks for them first. Notices inform and disable nothing, as in the picker.

export function StartScreen({ g, banners }: { g: GraphDocument; banners: ReactNode }) {
  const { t } = useI18n()
  const report = useReport()
  const [all, setAll] = useState(false)
  const [setup, setSetup] = useState<TemplateEntry | null>(null)
  const { first, rest } = startTemplates(report?.engine.os)
  const create: CreateChoice = (make, fill) => g.create(make, fill)
  const pick = (e: TemplateEntry) => {
    if (offersAgent(e.id) || offersRepository(e.id)) setSetup(e)
    else create((label) => templateDraft(e, label), [])
  }
  return (
    <div className="ev2-start" data-testid="editor-empty">
      {banners}
      <div className="ges-top">
        <button type="button" className="btn" onClick={g.open} disabled={g.busy === 'opening'} data-testid="editor-open">
          <Glyph name="folder" />
          {g.busy === 'opening' ? t('editor.opening') : t('editor.open')} <kbd>{chord('O')}</kbd>
        </button>
      </div>
      <div className="ges-body">
        <h2>{t('start.title')}</h2>
        <Cards templates={all ? [...first, ...rest] : first} report={report} onPick={pick} onBlank={() => create(undefined, [])} />
        <button type="button" className="btn ghost ges-more" aria-expanded={all} aria-controls="start-cards" onClick={() => setAll(!all)} data-testid="start-show-all">
          {t(all ? 'start.showLess' : 'start.showAll')}
        </button>
        <Recent g={g} />
      </div>
      {setup && (
        <TemplateSetup
          entry={setup}
          report={report}
          onCancel={() => setSetup(null)}
          onCreate={(make, fill) => {
            setSetup(null)
            create(make, fill)
          }}
        />
      )}
    </div>
  )
}

interface CardsProps {
  templates: TemplateEntry[]
  report: CapabilityReport | null
  onPick: (e: TemplateEntry) => void
  onBlank: () => void
}

function Cards({ templates, report, onPick, onBlank }: CardsProps) {
  const { t } = useI18n()
  const agent = useAgentChoice(report)
  const agents = agent.status === 'ready' && report && agentsRunOn(report.engine.os) ? agent.agents.length : null
  return (
    <ul id="start-cards" className="ges-cards">
      {templates.map((e) => (
        <li key={e.id}>
          <TemplateCard entry={e} notices={noticesFor(e, report, agents)} onPick={() => onPick(e)} />
        </li>
      ))}
      <li>
        <button type="button" className="ges-card" onClick={onBlank} data-testid="start-blank">
          <span className="ges-preview blank">
            <span className="ges-plus">
              <Glyph name="plus" />
            </span>
          </span>
          <span className="ges-name">{t('picker.blank.title')}</span>
          <span className="ges-desc">{t('picker.blank.description')}</span>
        </button>
      </li>
    </ul>
  )
}

function TemplateCard({ entry, notices, onPick }: { entry: TemplateEntry; notices: Notice[]; onPick: () => void }) {
  const { t } = useI18n()
  return (
    <button type="button" className="ges-card" onClick={onPick} disabled={!usable(entry)} data-testid={`start-${entry.id}`}>
      <Drawing entry={entry} />
      <span className="ges-name">
        {t(`templates.${entry.id}.title` as MessageKey)}
      </span>
      <span className="ges-desc">
        {t(`templates.${entry.id}.description` as MessageKey)}
        {!usable(entry) && <span className="picker-notice">{t('picker.unavailable')}</span>}
        {notices.map((n, i) => (
          <span key={i} className={n.kind === 'requires' ? 'picker-notice' : 'ges-note'} data-testid="start-notice">
            <NoticeText n={n} />
          </span>
        ))}
      </span>
    </button>
  )
}

/** The template's steps as boxes. Decoration: the card's text says what the graph does. */
function Drawing({ entry }: { entry: TemplateEntry }) {
  const drawing = previewOf(entry)
  return (
    <span className="ges-preview" aria-hidden="true">
      {drawing && (
        <svg viewBox={`0 0 ${PREVIEW.width} ${PREVIEW.height}`} focusable="false">
          {drawing.lines.map((d) => (
            <path key={d} d={d} />
          ))}
          {drawing.boxes.map(({ kind, ...box }, i) => (
            <rect key={i} className={`k-${kind}`} rx={5} {...box} />
          ))}
        </svg>
      )}
    </span>
  )
}

function Recent({ g }: { g: GraphDocument }) {
  const { t } = useI18n()
  return (
    <section className="ev2-recent" data-testid="editor-recent" aria-labelledby="ev2-recent-h">
      <h3 id="ev2-recent-h">{t('editor.recent')}</h3>
      {g.recent.length === 0 && <p className="er-help">{t('editor.recentEmpty')}</p>}
      <ul>
        {g.recent.map((r) => (
          <li key={r.id}>
            <button type="button" className="ev2-recent-row" onClick={() => g.openRecent(r.id)} data-testid="recent-graph">
              <Glyph name="file" />
              <span className="mono">{r.label}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
