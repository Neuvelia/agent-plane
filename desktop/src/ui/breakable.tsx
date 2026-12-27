import { Fragment } from 'react'
import { SafeText } from '../safeText'

/** `text` cut after each run of `_`, `.` or `/` that stands between two other characters. Joined, the parts are `text`. */
export const breakParts = (text: string): string[] => text.split(/(?=[^\s_./])(?<=[^\s_./][_./]+)/)

/** A place where a line may end. Hidden from the accessibility tree: Chromium reads a bare `<wbr>` as a space in a name computed from content. */
export const BreakPoint = () => <wbr aria-hidden="true" />

/**
 * An identifier or path that prefers to wrap after `_`, `.` and `/` (F2.8 FR3a). The break points are
 * `BreakPoint` elements, so copied and accessible text is exactly `text` (with hidden characters escaped). A part longer than its line still
 * wraps, by the container's `overflow-wrap`. Never a direct child of a flex or grid container: each part
 * would become its own box there, with gaps between them.
 */
export function Breakable({ text }: { text: string }) {
  return breakParts(text).map((part, i) => (
    <Fragment key={i}>
      {i > 0 && <BreakPoint />}
      <SafeText text={part} />
    </Fragment>
  ))
}
