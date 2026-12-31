import type { TemplateEntry } from './templates'

// F2.12 requirement 13: the small graph on a start card. Like FLOW in
// templates.ts these are plain facts about the bundled files, so the renderer
// parses no YAML; test/start-screen.test.tsx compares them with every file.

interface Shape {
  /** The `metadata.layout` position of each node, in file order. */
  at: [number, number][]
  /** Connected nodes, each pair once, as indexes into `at`. */
  edges: [number, number][]
}

export const SHAPES: Record<string, Shape> = {
  'parallel-shell': { at: [[0, 0], [0, 160], [320, 80]], edges: [[0, 2], [1, 2]] },
  'shell-check-loop': { at: [[0, 0]], edges: [] },
  'human-approval': { at: [[0, 0], [320, 0], [640, 0]], edges: [[0, 1], [1, 2]] },
  'modify-test-approve': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [0, 2], [1, 2], [2, 3]] },
  'agent-scoped-approval': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'fix-issue': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'code-review': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'dependency-update': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'repo-audit': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'write-tests': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'update-docs': { at: [[0, 0], [320, 0], [640, 0], [960, 0]], edges: [[0, 1], [1, 2], [2, 3]] },
  'two-reviews': { at: [[0, 200], [320, 0], [320, 400], [640, 200], [960, 200]], edges: [[0, 1], [0, 2], [1, 3], [2, 3], [3, 4]] },
  'parallel-windows': { at: [[0, 0], [0, 160], [320, 80]], edges: [[0, 2], [1, 2]] },
  'human-approval-windows': { at: [[0, 0], [320, 0], [640, 0]], edges: [[0, 1], [1, 2]] },
}

export const PREVIEW = { width: 280, height: 120 }
const BOX = { width: 46, height: 28 }
const GAP = { x: 22, y: 12 }

export interface Preview {
  boxes: { kind: string; x: number; y: number; width: number; height: number }[]
  lines: string[]
}

/** Columns or rows of the drawing: distinct coordinates, evenly spaced and centred. */
function spread(values: number[], size: number, gap: number, room: number): (v: number) => number {
  const distinct = [...new Set(values)].sort((a, b) => a - b)
  const [min, max] = [distinct[0]!, distinct.at(-1)!]
  const length = (distinct.length - 1) * (size + gap)
  const start = (room - length - size) / 2
  return (v) => start + (max === min ? 0 : ((v - min) / (max - min)) * length)
}

/** The drawing of a template's steps: its own layout, scaled to the card. Null when nothing is known of it. */
export function previewOf(t: Pick<TemplateEntry, 'id' | 'flow'>): Preview | null {
  const shape = SHAPES[t.id]
  if (!shape || shape.at.length === 0) return null
  const x = spread(shape.at.map((p) => p[0]), BOX.width, GAP.x, PREVIEW.width)
  const y = spread(shape.at.map((p) => p[1]), BOX.height, GAP.y, PREVIEW.height)
  const boxes = shape.at.map((p, i) => ({ kind: t.flow[i] ?? 'unknown', x: x(p[0]), y: y(p[1]), ...BOX }))
  const lines = shape.edges.map(([from, to]) => {
    const a = { x: boxes[from]!.x + BOX.width, y: boxes[from]!.y + BOX.height / 2 }
    const b = { x: boxes[to]!.x, y: boxes[to]!.y + BOX.height / 2 }
    const mid = (a.x + b.x) / 2
    return `M${a.x} ${a.y}C${mid} ${a.y} ${mid} ${b.y} ${b.x} ${b.y}`
  })
  return { boxes, lines }
}
