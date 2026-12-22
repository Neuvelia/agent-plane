import { Fragment } from 'react'

/** `text` cut after each run of `_`, `.` or `/` that stands between two other characters. Joined, the parts are `text`. */
export const breakParts = (text: string): string[] => text.split(/(?=[^\s_./])(?<=[^\s_./][_./]+)/)

/**
 * An identifier or path that prefers to wrap after `_`, `.` and `/` (F2.8 FR3a). The break points are
 * `<wbr>` elements, so copied and accessible text is exactly `text`. A part longer than its line still
 * wraps, by the container's `overflow-wrap`. Never a direct child of a flex or grid container: each part
 * would become its own box there, with gaps between them.
 */
export function Breakable({ text }: { text: string }) {
  return breakParts(text).map((part, i) => (
    <Fragment key={i}>
      {i > 0 && <wbr />}
      {part}
    </Fragment>
  ))
}
