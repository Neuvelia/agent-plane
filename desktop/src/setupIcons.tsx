import type { ReactNode } from 'react'

// Stroke glyphs of the setup screens, drawn as on the canvas. All are
// decorative: the text next to them says the same.

const NODE_PATHS: Record<string, { stroke: string; d: ReactNode }> = {
  shell: { stroke: 'var(--fg)', d: <path d="M2 3l3 3-3 3M6.5 9H10" strokeLinecap="round" /> },
  agent: { stroke: 'var(--brand)', d: <circle cx="6" cy="6" r="4" /> },
  gate: { stroke: 'var(--fg)', d: <path d="M6 1.5 10.5 6 6 10.5 1.5 6z" strokeLinejoin="round" /> },
  human: {
    stroke: 'var(--fg)',
    d: (
      <>
        <circle cx="6" cy="4" r="1.8" />
        <path d="M2.5 10c.5-2 2-3 3.5-3s3 1 3.5 3" strokeLinecap="round" />
      </>
    ),
  },
}

/** The glyph of a node kind; an unknown kind draws the gate's neutral diamond. */
export function NodeGlyph({ kind, size = 18 }: { kind: string; size?: number }) {
  const g = NODE_PATHS[kind] ?? NODE_PATHS.gate!
  return (
    <svg width={size} height={size} viewBox="0 0 12 12" fill="none" stroke={g.stroke} strokeWidth="1.3" aria-hidden="true" focusable="false">
      {g.d}
    </svg>
  )
}

const line = { fill: 'none', stroke: 'currentColor', strokeLinecap: 'round', strokeLinejoin: 'round' } as const

export function Arrow() {
  return (
    <svg width="14" height="14" viewBox="0 0 24 24" {...line} strokeWidth="2.2" aria-hidden="true" focusable="false">
      <path d="M5 12h14M13 6l6 6-6 6" />
    </svg>
  )
}
