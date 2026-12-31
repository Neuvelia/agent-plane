import { useEffect, useLayoutEffect, useRef, useState } from 'react'

// A wordmark whose letters turn into dashed vector outlines, one after another, with a frame that
// glides from letter to letter. After the "Tech Text" component of React Bits (MIT), reduced to what
// the start-up loader needs: SVG text, an automatic sweep and no pointer handling.

const FONT_SIZE = 96
const PAD = 14
const TICK_MS = 230

interface Extent {
  x: number
  y: number
  width: number
  height: number
}

/** The letter being outlined, stepping along the word and resting one beat past its end. Null when still. */
function useSweep(length: number, running: boolean): number | null {
  const [step, setStep] = useState(0)
  useEffect(() => {
    if (!running || length === 0) return
    const id = setInterval(() => setStep((s) => (s + 1) % (length + 1)), TICK_MS)
    return () => clearInterval(id)
  }, [length, running])
  return running && step < length ? step : null
}

/** Where each letter sits, measured once the font is there. Empty where the browser cannot tell. */
function useExtents(ref: React.RefObject<SVGTextElement | null>, text: string): Extent[] {
  const [extents, setExtents] = useState<Extent[]>([])
  useLayoutEffect(() => {
    let alive = true
    const measure = () => {
      const el = ref.current
      if (!alive || !el || typeof el.getExtentOfChar !== 'function') return
      setExtents(Array.from(text, (_, i) => {
        const r = el.getExtentOfChar(i)
        return { x: r.x, y: r.y, width: r.width, height: r.height }
      }))
    }
    measure()
    // The letters move when the web font replaces the fallback.
    void document.fonts?.ready.then(measure)
    return () => {
      alive = false
    }
  }, [ref, text])
  return extents
}

export function TechText({ text, animate = true }: { text: string; animate?: boolean }) {
  const outline = useRef<SVGTextElement>(null)
  const extents = useExtents(outline, text)
  const active = useSweep(extents.length, animate)
  const letters = Array.from(text)
  const last = extents[extents.length - 1]
  const width = last ? last.x + last.width : FONT_SIZE * text.length * 0.6
  const top = extents.length ? Math.min(...extents.map((e) => e.y)) : -FONT_SIZE
  const height = extents.length ? Math.max(...extents.map((e) => e.y + e.height)) - top : FONT_SIZE * 1.2
  const frame = active === null ? null : extents[active]
  const label = frame ? `${letters[active ?? 0]} · ${Math.round(frame.width)} × ${Math.round(frame.height)}` : ''

  return (
    <svg
      className="tt"
      aria-hidden="true"
      width={width + PAD * 2}
      height={height + PAD * 2}
      viewBox={`${-PAD} ${top - PAD} ${width + PAD * 2} ${height + PAD * 2}`}
      style={{ fontSize: FONT_SIZE }}
    >
      <text className="tt-solid" y={0}>
        {letters.map((c, i) => (
          <tspan key={i} className={i === active ? 'on' : undefined}>{c}</tspan>
        ))}
      </text>
      <text ref={outline} className="tt-outline" y={0}>
        {letters.map((c, i) => (
          <tspan key={i} className={i === active ? 'on' : undefined}>{c}</tspan>
        ))}
      </text>
      {frame && (
        <g className="tt-frame" style={{ transform: `translate(${frame.x}px, ${frame.y}px)` }}>
          <rect style={{ width: frame.width, height: frame.height }} />
          {[0, 1, 2, 3].map((c) => (
            <rect key={c} className="tt-handle" x={(c % 2) * frame.width - 2.5} y={Math.floor(c / 2) * frame.height - 2.5} width={5} height={5} />
          ))}
          <text className="tt-label" y={-8}>{label}</text>
        </g>
      )}
    </svg>
  )
}
