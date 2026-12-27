import { toolName } from '../capabilities'
import { useI18n } from '../i18n/context'
import { missingSignIn, type TemplateAgent } from '../templateAgent'
import { Field } from '../ui/primitives'

// F2.12 requirement 12 (ADR-0089): the "AI agent" choice of an agent template in
// the New graph picker, next to "Repository". "Choose later" is always offered;
// the one sentence under it says why there is nothing to choose, or what the
// chosen agent still needs.

/** The choice's state: the connected agents, the chosen id ("" is Choose later) and why none is offered. */
export interface AgentChoiceState {
  agents: TemplateAgent[]
  value: string
  onChange: (id: string) => void
  /** `unread`: the report or the settings are not there, so nothing is said about agents. */
  status: 'unread' | 'ready' | 'windows'
}

export function AgentChoice({ agents, value, onChange, status }: AgentChoiceState) {
  const { t } = useI18n()
  const id = 'template-agent'
  const chosen = agents.find((a) => a.id === value)
  const note = status === 'windows' ? 'picker.agent.windows' : status === 'ready' && agents.length === 0 ? 'picker.agent.none' : chosen ? missingSignIn(chosen) : null
  const name = (agentId: string) => {
    const n = toolName(agentId)
    return 'key' in n ? t(n.key) : n.raw
  }
  return (
    <div className="repo-choice" data-testid="template-agent">
      <Field label={t('picker.agent.label')} htmlFor={id}>
        <select id={id} className="input" value={chosen?.id ?? ''} aria-describedby={note ? `${id}-note` : undefined} onChange={(e) => onChange(e.target.value)} data-testid="template-agent-select">
          <option value="">{t('picker.agent.later')}</option>
          {agents.map((a) => (
            <option key={a.id} value={a.id}>
              {name(a.id)}
            </option>
          ))}
        </select>
      </Field>
      {note && (
        <span id={`${id}-note`} className="mu" data-testid="template-agent-note">
          {t(note)}
        </span>
      )}
    </div>
  )
}
