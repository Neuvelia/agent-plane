import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ChangeEvent, type ReactNode } from 'react'

// F2.5h: the local profile name. A renderer preference in localStorage, like the
// theme and the language: it is shown in the sidebar row and the profile menu,
// never sent to the engine, an event or the bridge. Empty means unset.

const STORAGE_KEY = 'agentplane.profileName'
/** The longest name, in characters (extended grapheme clusters). */
export const PROFILE_NAME_MAX = 40

type Segmenter = { segment: (s: string) => Iterable<{ segment: string }> }

/** Extended grapheme clusters, so an emoji sequence or a letter with a combining mark is one unit. */
function clusters(text: string): string[] {
  const Seg = (Intl as unknown as { Segmenter?: new (locale?: string, options?: { granularity: 'grapheme' }) => Segmenter }).Segmenter
  if (!Seg) return Array.from(text)
  return Array.from(new Seg(undefined, { granularity: 'grapheme' }).segment(text), (s) => s.segment)
}

/**
 * The one rule for a name: line breaks and tabs become spaces, other control and
 * bidirectional formatting characters are removed (zero-width joiners stay, so emoji
 * sequences stay whole), whitespace collapses, the result is trimmed and cut to
 * PROFILE_NAME_MAX clusters. Empty after that means unset.
 */
export function normalizeProfileName(raw: string): string {
  if (typeof raw !== 'string') return ''
  const spaced = raw.replace(/[\t\n\r\v\f\u2028\u2029]/g, ' ')
  const stripped = spaced.replace(/[\p{Cc}\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069\u00AD\u180E\u200B\u2060-\u2064\u115F\u1160\u3164\uFFA0\uFEFF]/gu, '')
  const collapsed = stripped.replace(/\s+/gu, ' ').trim()
  const parts = clusters(collapsed)
  return parts.length > PROFILE_NAME_MAX ? parts.slice(0, PROFILE_NAME_MAX).join('').trim() : collapsed
}

/**
 * The initials drawn in the avatar: the first letter or digit of each of the first two words
 * that have one, upper-cased (punctuation before it is skipped); a name
 * with none (an emoji) uses its first cluster. Empty for an unset name.
 */
export function profileInitials(name: string): string {
  const words = normalizeProfileName(name)
    .split(' ')
    .filter((w) => w !== '')
  const lead = (w: string) => clusters(w).find((c) => /^[\p{L}\p{N}]/u.test(c))
  const picked = words.map(lead).filter((c): c is string => c !== undefined).slice(0, 2)
  if (picked.length === 0) return clusters(words[0] ?? '')[0] ?? ''
  return picked.map((c) => c.toUpperCase()).join('')
}

function safeStorage(): Storage | undefined {
  try {
    return typeof localStorage === 'undefined' ? undefined : localStorage
  } catch {
    return undefined
  }
}

/** Reads the saved name. Missing, unusable or throwing storage yields "" (unset). */
export function loadProfileName(storage: Pick<Storage, 'getItem'> | undefined = safeStorage()): string {
  try {
    return normalizeProfileName(storage?.getItem(STORAGE_KEY) ?? '')
  } catch {
    return ''
  }
}

/** Saves the normalised name and returns it; an unset name removes the key. */
export function saveProfileName(raw: string, storage: Pick<Storage, 'setItem' | 'removeItem'> | undefined = safeStorage()): string {
  const name = normalizeProfileName(raw)
  try {
    if (name === '') storage?.removeItem(STORAGE_KEY)
    else storage?.setItem(STORAGE_KEY, name)
  } catch {
    // Unavailable storage: the name lasts for the session only (the provider holds it).
  }
  return name
}

interface ProfileNameState {
  /** The normalised name; "" when unset. */
  name: string
  /** Normalises, saves and shows the name in every reader at once. Returns the normalised value. */
  setName: (raw: string) => string
}

const Ctx = createContext<ProfileNameState | null>(null)

/** Holds the name above the app. `initialName` (Storybook, tests) replaces the saved one at mount and is not saved. */
export function ProfileNameProvider({ children, initialName }: { children: ReactNode; initialName?: string }) {
  const [name, setNameState] = useState<string>(() => (initialName === undefined ? loadProfileName() : normalizeProfileName(initialName)))
  const setName = useCallback((raw: string) => {
    const saved = saveProfileName(raw)
    setNameState(saved)
    return saved
  }, [])
  const value = useMemo<ProfileNameState>(() => ({ name, setName }), [name, setName])
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

const UNSET: ProfileNameState = { name: '', setName: (raw) => normalizeProfileName(raw) }

/** The profile name; unset outside a provider (unit tests, isolated renders). */
export function useProfileName(): ProfileNameState {
  return useContext(Ctx) ?? UNSET
}

/**
 * The text of a name field. It keeps what was typed (so a space between two words survives), saves the
 * normalised name as it is typed, follows a change made elsewhere (another field, Skip) and tidies on blur.
 */
export function useProfileNameField() {
  const { name, setName } = useProfileName()
  const [text, setText] = useState(name)
  useEffect(() => setText((t) => (normalizeProfileName(t) === name ? t : name)), [name])
  return {
    text,
    onChange: (e: ChangeEvent<HTMLInputElement>) => {
      setText(e.target.value)
      setName(e.target.value)
    },
    onBlur: () => setText(name),
    /** Clears the field and the saved name. */
    clear: () => {
      setText('')
      setName('')
    },
  }
}
