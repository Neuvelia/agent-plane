import { useCallback, useState } from 'react'
import { withDecided, type InboxItem } from './inbox'
import type { ResumeRequest } from './useRunResume'

interface Held {
  item: InboxItem
  sending: boolean
}

export interface ResumeHold {
  /** The queue with the item whose resume is being checked left as it was. */
  queue: (live: InboxItem[]) => InboxItem[]
  /** The item the detail keeps showing for a request; undefined when the usual choice applies. */
  current: (live: InboxItem[]) => InboxItem | undefined
  request: (item: InboxItem | undefined, state: ResumeRequest) => void
  /** The person picked another item. */
  release: () => void
}

/**
 * Keeps the Inbox on the run whose resume was asked for (F3.3a). While the
 * engine checks the request it holds the run's lock and lists the run as
 * running, so the item stays as it was. After a refusal the item stays selected,
 * as the engine now lists it, whatever the filter shows, so the answer is read.
 */
export function useResumeHold(picked: string | null): ResumeHold {
  const [held, setHeld] = useState<Held | null>(null)
  const active = held && held.item.key === picked ? held : null
  const request = useCallback((item: InboxItem | undefined, state: ResumeRequest) => {
    setHeld((h) => {
      if (state === 'accepted') return null
      if (state === 'refused') return h && { ...h, sending: false }
      return item ? { item, sending: true } : h
    })
  }, [])
  const release = useCallback(() => setHeld(null), [])
  return {
    queue: (live) => (active?.sending ? withDecided(live.filter((i) => i.key !== active.item.key), [active.item]) : live),
    current: (live) => active && (active.sending ? active.item : (live.find((i) => i.key === active.item.key) ?? active.item)) || undefined,
    request,
    release,
  }
}
