// The agent popover's rail (presentation only): one icon tile per agent, the
// picked one drawn selected, the status as a dot. Native buttons: Tab moves
// between tiles, Enter and Space pick one.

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

/** Two letters standing for an agent: the design's for the known ones, else the name's first two. */
export function monogram(id: string, name: string): string {
  return MONOGRAMS[id] ?? (name.replace(/[^\p{L}\p{N}]/gu, '').slice(0, 2) || '?')
}

export function AgentRail({ items, selected, onSelect, label }: { items: RailItem[]; selected: string; onSelect: (key: string) => void; label: string }) {
  return (
    <nav className="agent-rail" aria-label={label}>
      {items.map((item) => (
        <button
          key={item.key}
          type="button"
          aria-pressed={item.key === selected}
          aria-label={`${item.name}, ${item.status}`}
          title={item.name}
          className="agent-tab"
          data-testid={`agent-tab-${item.id}`}
          onClick={() => onSelect(item.key)}
        >
          <span aria-hidden="true">{monogram(item.id, item.name)}</span>
          <span className={`agent-dot ${item.tone}`} aria-hidden="true" />
        </button>
      ))}
    </nav>
  )
}
