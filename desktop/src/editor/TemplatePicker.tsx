import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { getCapabilities, rowText, toolName, type CapabilityReport } from '../capabilities'
import { useI18n } from '../i18n'
import type { MessageKey } from '../i18n'
import { useAgentSettings } from '../settings/useAgentSettings'
import { agentsRunOn } from '../settings/agentConfig'
import { readyRoot, useListedRepositories } from '../repositoryList'
import { BLANK } from '../setup'
import { templateAgents } from '../templateAgent'
import { agentFill, offersAgent, offersRepository, repositoryFill } from '../templateFill'
import { noticesFor, TEMPLATES, templateDraft, templatesFor, type Notice, type TemplateEntry } from '../templates'
import { Button } from '../ui/primitives'
import { AgentChoice, type AgentChoiceState } from './AgentChoice'
import { RepositoryChoice, type RepositoryChoiceState } from './RepositoryChoice'
import type { Op } from './types'

// F2.12 "New graph" picker: Blank graph plus the bundled templates. A modal
// <dialog> (focus stays inside; Escape and Cancel close it), entries as a native
// radio group (arrow keys move the choice). Only the list scrolls; the choices and
// the buttons stay under it. Graphs of other systems are folded at its end.
// A notice says only what is wrong or missing and disables nothing. An agent template also offers
// the "AI agent" choice (ADR-0089) and the F2.13 "Repository" choice. The
// choices become the edits of
// ../templateFill.ts, applied to the new draft before its first save.

/** Builds the draft text for the file name the person chose; null when the template is unusable. */
export type DraftMaker = (label: string) => string | null

/** What "Create" asks for: the draft maker (undefined: Blank) and the edits that fill it (empty: nothing chosen). */
export type CreateChoice = (make: DraftMaker | undefined, fill: Op[]) => void

/** The template's text can become a draft. */
export const usable = (e: TemplateEntry) => templateDraft(e, 'probe.yaml') !== null

export function TemplatePicker({ onChoose, onCancel }: { onChoose: CreateChoice; onCancel: () => void }) {
  const { t } = useI18n()
  const ref = useRef<HTMLDialogElement>(null)
  const [choice, setChoice] = useState<string>(BLANK)
  const report = useReport()
  const items = useListedRepositories()
  const [repository, setRepository] = useState('')
  const agent = useAgentChoice(report)

  useEffect(() => {
    const d = ref.current
    if (d && !d.open && typeof d.showModal === 'function') d.showModal()
    d?.querySelector<HTMLInputElement>('input[type="radio"]')?.focus()
    return () => d?.close()
  }, [])
  // Closing the dialog before the parent unmounts it is what returns focus to the trigger.
  const cancel = () => {
    ref.current?.close()
    onCancel()
  }
  const submit = () => {
    if (choice === BLANK) {
      ref.current?.close()
      return onChoose(undefined, [])
    }
    const e = TEMPLATES.find((x) => x.id === choice)
    if (e && usable(e)) {
      ref.current?.close()
      onChoose((label) => templateDraft(e, label), fillFor(e, agent, items, repository))
    }
  }
  return (
    <dialog
      ref={ref}
      className="picker"
      aria-labelledby="picker-title"
      aria-describedby="picker-intro"
      data-testid="template-picker"
      onCancel={(e) => {
        e.preventDefault()
        cancel()
      }}
    >
      <PickerForm report={report} choice={choice} onChoice={setChoice} onSubmit={submit} onCancel={cancel} repository={{ items, value: repository, onChange: setRepository }} agent={agent} />
    </dialog>
  )
}

/** The engine's capability report. One that cannot be read leaves the notices at "not checked"; nothing waits for it. */
export function useReport(): CapabilityReport | null {
  const [report, setReport] = useState<CapabilityReport | null>(null)
  useEffect(() => {
    let alive = true
    void getCapabilities().then((r) => alive && setReport(r.kind === 'ok' ? r.report : null))
    return () => {
      alive = false
    }
  }, [])
  return report
}

/** The edits for the chosen agent and repository, applied to the new draft before its first save. */
export const fillFor = (e: TemplateEntry, agent: AgentChoiceState, items: RepositoryChoiceState['items'], repository: string): Op[] => [
  ...agentFill(e.id, agent.agents.find((a) => a.id === agent.value) ?? null),
  ...repositoryFill(e.id, readyRoot(items, repository)),
]

/**
 * The agent choice: with exactly one connected agent it is chosen
 * already, with several the person picks, and "Choose later" always stays.
 */
export function useAgentChoice(report: CapabilityReport | null): AgentChoiceState {
  const { settings } = useAgentSettings(noRecheck)
  const [picked, setPicked] = useState<string | null>(null)
  const agents = templateAgents(report, settings)
  const status = report && !agentsRunOn(report.engine.os) ? 'windows' : report && settings ? 'ready' : 'unread'
  const value = picked ?? (agents.length === 1 ? agents[0]!.id : '')
  return { agents, value, onChange: setPicked, status }
}

/** The picker changes no agent setting, so no restart can ask for a new report. */
const noRecheck = () => undefined

interface PickerFormProps {
  report: CapabilityReport | null
  choice: string
  onChoice: (id: string) => void
  onSubmit: () => void
  onCancel: () => void
  /** The F2.13 repository choice, shown when ../templateFill.ts offers it for the selected template; absent: not offered. */
  repository?: RepositoryChoiceState
  /** The agent choice, shown when the selected template has an agent to choose; absent: not offered. */
  agent?: AgentChoiceState
}

export function PickerForm({ report, choice, onChoice, onSubmit, onCancel, repository, agent }: PickerFormProps) {
  const { t } = useI18n()
  const selected = TEMPLATES.find((x) => x.id === choice)
  const { list, suggested } = templatesFor(report?.engine.os)
  const here = report ? list.filter((e) => e.platforms.includes(report.engine.os)) : list
  const elsewhere = list.filter((e) => !here.includes(e))
  const agentCount = agent?.status === 'ready' ? agent.agents.length : null
  const listRef = useRef<HTMLDivElement>(null)
  // The choices appear under the list and make it shorter: keep the chosen entry in view.
  useEffect(() => {
    listRef.current?.querySelector('input:checked')?.closest('label')?.scrollIntoView?.({ block: 'nearest' })
  }, [choice, agent?.status, repository?.items])
  const submit = (ev: FormEvent) => {
    ev.preventDefault()
    onSubmit()
  }
  const onKey = (ev: KeyboardEvent<HTMLInputElement>) => {
    if (ev.key === 'Enter') {
      ev.preventDefault()
      onSubmit()
    }
  }
  const entry = (e: TemplateEntry) => <Entry key={e.id} entry={e} notices={noticesFor(e, report, agentCount)} suggested={e.id === suggested} checked={choice === e.id} onPick={() => onChoice(e.id)} onKey={onKey} />
  return (
    <form onSubmit={submit}>
      <h2 id="picker-title">{t('picker.title')}</h2>
      <p id="picker-intro" className="mu">
        {t('picker.intro')}
      </p>
      <div ref={listRef} className="picker-scroll" data-testid="picker-scroll">
        <fieldset className="picker-list">
          <legend className="sr-only">{t('picker.legend')}</legend>
          <label className="picker-entry" data-testid="picker-entry-blank">
            <input type="radio" name="start" value={BLANK} checked={choice === BLANK} onChange={() => onChoice(BLANK)} onKeyDown={onKey} aria-describedby="picker-blank-desc" data-testid="template-blank" />
            <span className="picker-text">
              <span className="picker-title">{t('picker.blank.title')}</span>
              <span id="picker-blank-desc" className="mu">
                {t('picker.blank.description')}
              </span>
            </span>
          </label>
          {here.map(entry)}
          {elsewhere.length > 0 && <OtherSystems holdsChoice={elsewhere.some((e) => e.id === choice)}>{elsewhere.map(entry)}</OtherSystems>}
        </fieldset>
      </div>
      {selected && (agent || repository) && (
        <div className="picker-fill">
          {agent && offersAgent(selected.id) && <AgentChoice {...agent} />}
          {repository && offersRepository(selected.id) && <RepositoryChoice {...repository} />}
        </div>
      )}
      <div className="row picker-actions">
        <Button onClick={onCancel} data-testid="picker-cancel">
          {t('picker.cancel')}
        </Button>
        <Button type="submit" variant="primary" disabled={selected !== undefined && !usable(selected)} data-testid="picker-create">
          {t('picker.create')}
        </Button>
      </div>
    </form>
  )
}

/** The graphs of other systems, closed until asked for. It cannot close over the chosen entry. */
function OtherSystems({ holdsChoice, children }: { holdsChoice: boolean; children: ReactNode }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  return (
    <details className="picker-other" data-testid="picker-other" open={open || holdsChoice} onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary onClick={(e) => holdsChoice && e.preventDefault()}>{t('picker.otherSystems')}</summary>
      <div className="picker-other-list">{children}</div>
    </details>
  )
}

function Entry({ entry, notices, suggested, checked, onPick, onKey }: { entry: TemplateEntry; notices: Notice[]; suggested: boolean; checked: boolean; onPick: () => void; onKey: (e: KeyboardEvent<HTMLInputElement>) => void }) {
  const { t } = useI18n()
  const descId = `tpl-${entry.id}-desc`
  return (
    <label className="picker-entry" data-testid={`picker-entry-${entry.id}`}>
      <input type="radio" name="start" value={entry.id} checked={checked} onChange={onPick} onKeyDown={onKey} aria-describedby={descId} data-testid={`template-${entry.id}`} />
      <span className="picker-text">
        <span className="picker-title">
          {t(`templates.${entry.id}.title` as MessageKey)}
          {suggested && <span className="tag">{t('picker.suggested')}</span>}
        </span>
        <span id={descId} className="picker-desc">
          <span className="mu">{t(`templates.${entry.id}.description` as MessageKey)}</span>
          {!usable(entry) && <span className="picker-notice">{t('picker.unavailable')}</span>}
          {notices.map((n, i) => (
            <span key={i} className={n.kind === 'requires' ? 'picker-notice' : 'mu'} data-testid="picker-notice">
              <NoticeText n={n} />
            </span>
          ))}
        </span>
      </span>
    </label>
  )
}

/** One notice as a sentence. */
export function NoticeText({ n }: { n: Notice }) {
  const { t } = useI18n()
  if (n.kind === 'platform') return <>{t(n.windows ? 'picker.platformWindows' : 'picker.platform')}</>
  if (n.kind === 'agent') return <>{t('picker.needsAgent')}</>
  const r = n.tool ? rowText(n.tool) : null
  const nm = toolName(n.id)
  const name = 'key' in nm ? t(nm.key) : nm.raw
  const status = !r ? t('picker.notReported') : 'key' in r.status ? t(r.status.key) : r.status.raw
  return <>{t('picker.requires', { tool: name, status })}</>
}
