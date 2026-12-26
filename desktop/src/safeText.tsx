import { visibleParts } from './editor/valueText'

// Text from a run or a graph file is untrusted. It is rendered as text only, and
// every character that could reorder or hide it shows as a marked \uXXXX escape.
// Views that need a plain string (attributes, message parameters) use displayText.

/** `text` with its hidden characters made visible; text without any renders unchanged. */
export function SafeText({ text }: { text: string }) {
  return visibleParts(text).map((p, i) => (p.mark ? <span key={i} className="ev-mark">{p.text}</span> : p.text))
}
