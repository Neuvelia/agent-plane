import { useEffect, useRef, useState } from 'react'

// A text control that commits, not types (F2.2 requirement 8): the draft is
// local until blur or Enter (Ctrl/Cmd+Enter in a text area); Escape restores
// the file's value. A commit of unchanged text sends nothing. When onCommit
// answers false (at once or through its promise: refused, or cancelled in a
// preview), the draft returns to the file's value instead of showing text the
// file does not hold. When it answers KEPT, the typed text stays in the field,
// still unsaved, because the value was not looked at or is to be corrected.

export const KEPT = 'kept'

interface Props {
  value: string
  onCommit: (text: string) => unknown
  /** Text kept after KEPT is the file's value again (retyped or Escape): the owner drops its reason. */
  onReverted?: () => void
  id?: string
  multiline?: boolean
  /** A new-entry row: after a commit the draft returns to `value` for the next entry. */
  keepDraft?: boolean
  disabled?: boolean
  readOnly?: boolean
  label?: string
  describedBy?: string
  invalid?: boolean
  required?: boolean
  numeric?: boolean
  placeholder?: string
  autoFocus?: boolean
  className?: string
  testId?: string
}

export function TextCommit({ value, onCommit, onReverted, id, multiline = false, keepDraft = false, disabled, readOnly, label, describedBy, invalid, required, numeric, placeholder, autoFocus, className = '', testId }: Props) {
  const [draft, setDraft] = useState(value)
  const committed = useRef(value)
  const latest = useRef(value)
  latest.current = value
  // Renders again when only `committed` changed, so the unsaved mark below is never stale.
  const [, setMarkedFor] = useState(value)
  useEffect(() => {
    committed.current = value
    setMarkedFor(value)
    setDraft(value)
  }, [value])
  // Commits not yet answered (the engine, or a confirmation the person has not given).
  const [sending, setSending] = useState(0)
  const kept = useRef(false)
  useEffect(() => {
    if (!kept.current || draft !== latest.current) return
    kept.current = false
    onReverted?.()
  }, [draft, onReverted])
  const settle = (answer: unknown, typed: string) => {
    if (answer === KEPT) kept.current = true
    if (answer !== false && answer !== KEPT) return
    committed.current = latest.current
    setDraft(answer === KEPT ? typed : latest.current)
  }
  const commit = () => {
    if (draft === committed.current) return
    const typed = draft
    if (keepDraft) {
      committed.current = value
      setDraft(value)
    } else committed.current = typed
    const r = onCommit(typed)
    if (!(r instanceof Promise)) return settle(r, typed)
    setSending((n) => n + 1)
    void r
      .then(
        (answer) => settle(answer, typed),
        () => settle(false, typed),
      )
      .finally(() => setSending((n) => n - 1))
  }
  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Escape') {
      setDraft(committed.current)
      return
    }
    if (e.key === 'Enter' && (!multiline || e.ctrlKey || e.metaKey)) {
      e.preventDefault()
      commit()
    }
  }
  const common = {
    id,
    disabled,
    readOnly,
    placeholder,
    autoFocus,
    'aria-label': label,
    'aria-describedby': describedBy || undefined,
    'aria-invalid': invalid || undefined,
    'aria-required': required || undefined,
    value: draft,
    // Typed and not yet in the file: leaving the app asks first.
    'data-unsaved': sending > 0 || draft !== committed.current || undefined,
    onBlur: commit,
    onKeyDown,
    'data-testid': testId,
  }
  if (multiline) return <textarea {...common} className={className} onChange={(e) => setDraft(e.target.value)} />
  return <input {...common} className={`input ${className}`.trim()} inputMode={numeric ? 'numeric' : undefined} onChange={(e) => setDraft(e.target.value)} />
}
