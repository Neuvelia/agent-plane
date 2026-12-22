/** A small, static fork and join for empty states. It describes no run state. */
export function GraphIllustration() {
  return (
    <svg className="graph-illustration" viewBox="0 0 200 88" width="200" height="88" fill="none" aria-hidden="true">
      <g stroke="currentColor" strokeWidth="1.6">
        <path d="M25 44h16c18 0 16-24 34-24h51c18 0 16 24 34 24h15" />
        <path d="M41 44c18 0 16 24 34 24h51c18 0 16-24 34-24" strokeDasharray="3 3" />
        <g fill="var(--bg)">
          <circle cx="24" cy="44" r="10" />
          <circle cx="176" cy="44" r="10" />
          <rect x="78" y="6" width="44" height="28" rx="8" />
          <rect x="78" y="54" width="44" height="28" rx="8" />
        </g>
        <path d="m92 15 5 5-5 5m9 0h7M94 68l4 4 8-8" strokeLinecap="round" strokeLinejoin="round" />
      </g>
      <circle cx="24" cy="44" r="4" fill="currentColor" />
      <circle cx="176" cy="44" r="4" fill="currentColor" />
    </svg>
  )
}
