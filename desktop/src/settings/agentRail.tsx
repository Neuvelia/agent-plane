import type { CSSProperties } from 'react'
import { AgentLogo } from './agentLogos'

// The agent popover's rail (presentation only): one tile per agent, the status
// as a dot, and a single thumb that slides to the picked tile. Native buttons:
// Tab moves between tiles, Enter and Space pick one.

export type RailTone = 'ok' | 'wn' | 'nt' | 'bad'

export interface RailItem {
  /** Unique among the items; never shown. */
  key: string
  id: string
  name: string
  tone: RailTone
  /** The status as words, for the tile's accessible name. */
  status: string
}

const MONOGRAMS: Record<string, string> = { codex: 'Cx', claude: 'Cl', 'cursor-agent': 'Cu', gemini: 'Ge', grok: 'Gk', copilot: 'Cp', opencode: 'Oc' }

/** Two letters standing for an agent without a logo: the design's for the known ones, else the name's first two. */
export function monogram(id: string, name: string): string {
  return MONOGRAMS[id] ?? (name.replace(/[^\p{L}\p{N}]/gu, '').slice(0, 2) || '?')
}

export function AgentRail({ items, selected, onSelect, label }: { items: RailItem[]; selected: string; onSelect: (key: string) => void; label: string }) {
  const index = Math.max(0, items.findIndex((item) => item.key === selected))
  return (
    <nav className="agent-rail" aria-label={label}>
      <span className="agent-thumb" aria-hidden="true" style={{ '--i': index } as CSSProperties} />
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          aria-pressed={item.key === selected}
          aria-label={item.status ? `${item.name}, ${item.status}` : item.name}
          title={item.name}
          className="agent-tab"
          data-testid={`agent-tab-${item.id}`}
          onClick={() => onSelect(item.key)}
        >
          <AgentLogo id={item.id} />
          <span className="agent-mono" aria-hidden="true">{monogram(item.id, item.name)}</span>
          <span className={`agent-dot ${item.tone}`} aria-hidden="true" />
        </button>
      ))}
    </nav>
  )
}
