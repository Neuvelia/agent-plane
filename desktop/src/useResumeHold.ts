import { useCallback, useState } from 'react'
import { withDecided, type InboxItem } from './inbox'
import type { ResumeRequest } from './useRunResume'

interface Held {
  item: InboxItem
  sending: boolean
}

export interface ResumeHold {
  /** The queue with the run whose resume is being checked left as it was. */
  queue: (live: InboxItem[]) => InboxItem[]
  /**
   * The item of the held run that the detail shows; undefined when no run is held.
   * `picked` is the selected key, `here` the approvals decided on this screen.
   */
  current: (live: InboxItem[], picked: string | null, here: Record<string, InboxItem>) => InboxItem | undefined
  /** Identifies the held run's detail while its item changes, so what it says stays. */
  detailKey?: string
  request: (item: InboxItem | undefined, state: ResumeRequest) => void
  /** The person picked something else. */
  release: () => void
}

/**
 * Keeps the Inbox on the run whose resume was asked for (F3.3a), whatever the
 * filter shows, until the person picks something else. While the engine checks
 * the request it holds the run's lock and lists the run as running, so the item
 * stays as it was. After the answer the detail follows the run ID: its approval
 * when it waits for one, else its row, else the item as it was asked for.
 */
export function useResumeHold(): ResumeHold {
  const [held, setHeld] = useState<Held | null>(null)
  const request = useCallback((item: InboxItem | undefined, state: ResumeRequest) => {
    setHeld((h) => {
      if (state !== 'sending') return h && { ...h, sending: false }
      return item ? { item, sending: true } : h
    })
  }, [])
  const release = useCallback(() => setHeld(null), [])
  return {
    queue: (live) => (held?.sending ? withDecided(live.filter((i) => i.runId !== held.item.runId), [held.item]) : live),
    current: (live, picked, here) => held && (held.sending ? held.item : follow(held.item, live, picked, here)) || undefined,
    detailKey: held?.item.key,
    request,
    release,
  }
}

function follow(asked: InboxItem, live: InboxItem[], picked: string | null, here: Record<string, InboxItem>): InboxItem {
  // An approval decided here stays shown until Next, also once the list has dropped it.
  const decided = picked ? here[picked] : undefined
  if (decided?.runId === asked.runId) return decided
  const own = live.filter((i) => i.runId === asked.runId)
  const approvals = own.filter((i) => i.kind === 'approval' && !here[i.key])
  return approvals.find((i) => i.key === picked) ?? approvals[0] ?? own.find((i) => i.kind !== 'approval') ?? asked
}
