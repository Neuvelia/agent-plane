import { useEffect, useState } from 'react'
import { useEngineBack } from './engine'

/** Whether this app session's engine records run values; undefined until known or when the setting cannot be read. */
export function useSessionRecording(): boolean | undefined {
  const [active, setActive] = useState<boolean | undefined>(undefined)
  const [restarts, setRestarts] = useState(0)
  useEngineBack(() => setRestarts((n) => n + 1))
  useEffect(() => {
    let alive = true
    window.agentplane
      .recordingSettings()
      .then((s) => alive && setActive(s.active))
      .catch(() => alive && setActive(undefined))
    return () => {
      alive = false
    }
  }, [restarts])
  return active
}
