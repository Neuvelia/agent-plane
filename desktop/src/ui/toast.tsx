import { useCallback, useEffect, useRef, useState } from 'react'
import { useI18n } from '../i18n'

/** What a toast tells the person: `ok` and `warn` fade out on their own, `bad` stays longer. */
export interface ToastSpec {
  tone: 'ok' | 'warn' | 'bad'
  text: string
  testId?: string
}

export interface ToastItem extends ToastSpec {
  id: number
}

const MAX_VISIBLE = 3
const LIFETIME_MS = { ok: 5000, warn: 8000, bad: 8000 } as const

/** The toasts on screen, newest first, at most three. State lives with the caller so a toast outlives a pane switch. */
export function useToasts(): { toasts: ToastItem[]; push: (spec: ToastSpec) => void; dismiss: (id: number) => void } {
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const next = useRef(0)
  const push = useCallback((spec: ToastSpec) => {
    next.current += 1
    const item = { ...spec, id: next.current }
    setToasts((all) => [item, ...all].slice(0, MAX_VISIBLE))
  }, [])
  const dismiss = useCallback((id: number) => setToasts((all) => all.filter((t) => t.id !== id)), [])
  return { toasts, push, dismiss }
}

function ToastView({ toast, onDismiss }: { toast: ToastItem; onDismiss: (id: number) => void }) {
  const { t } = useI18n()
  const [held, setHeld] = useState(false)
  // The timer stops while the pointer or focus is on the toast, so it can be read.
  useEffect(() => {
    if (held) return
    const timer = setTimeout(() => onDismiss(toast.id), LIFETIME_MS[toast.tone])
    return () => clearTimeout(timer)
  }, [held, toast.id, toast.tone, onDismiss])
  return (
    <div className={`toast ${toast.tone}`} role={toast.tone === 'bad' ? 'alert' : 'status'} data-testid={toast.testId} onMouseEnter={() => setHeld(true)} onMouseLeave={() => setHeld(false)} onFocus={() => setHeld(true)} onBlur={() => setHeld(false)}>
      <span className="dot" aria-hidden="true" />
      <p>{toast.text}</p>
      <button type="button" aria-label={t('toast.dismiss')} onClick={() => onDismiss(toast.id)}>
        ×
      </button>
    </div>
  )
}

/** A stack of toasts at the top centre, below the top bar, newest first: clear of the switches at the right edge. */
export function ToastStack({ toasts, onDismiss }: { toasts: ToastItem[]; onDismiss: (id: number) => void }) {
  if (toasts.length === 0) return null
  return (
    <div className="toasts">
      {toasts.map((toast) => (
        <ToastView key={toast.id} toast={toast} onDismiss={onDismiss} />
      ))}
    </div>
  )
}
