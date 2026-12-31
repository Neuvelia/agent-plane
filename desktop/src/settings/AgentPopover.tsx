import { useState, type ReactNode } from 'react'
import { useI18n } from '../i18n'
import { AgentsPane } from './agents'
import { useAgentSettings } from './useAgentSettings'
import { useEngineReport } from './useEngineReport'

// Settings provides its own pane so both surfaces share pending edits and checks.
// Elsewhere, read the local adapter table only when the popover opens.
export function AgentPopover({ lost, children }: { lost: boolean; children?: ReactNode }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  return (
    <div id="agent-popover" popover="auto" role="dialog" aria-label={t('settings.nav.agents')}
      className="agent-popover st" onToggle={event => setOpen(event.newState === 'open')}>
      {open && (children ?? <LocalAgents lost={lost} />)}
    </div>
  )
}

function LocalAgents({ lost }: { lost: boolean }) {
  const engine = useEngineReport()
  const agents = useAgentSettings(engine.reload)
  return <AgentsPane compact view={engine.view} lost={lost} onCheck={engine.check} onRetry={engine.reload} agents={agents} />
}
