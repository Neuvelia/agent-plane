import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { I18nProvider } from '../src/i18n/context'
import { PROFILE_NAME_MAX, ProfileNameProvider, loadProfileName, normalizeProfileName, profileInitials, saveProfileName } from '../src/profileName'
import { ThemeProvider } from '../src/theme'
import { ProfileMenu, type ProfileMenuState } from '../src/ui/profileMenu'
import { Sidebar } from '../src/ui/shell'

// F2.5h: the local profile name. Pure rules first, then the sidebar row and the menu header it feeds.
// Typing, Skip, Settings and reload run in a DOM in profile-name-dom.test.tsx.

class MemoryStorage {
  data = new Map<string, string>()
  getItem = (k: string) => this.data.get(k) ?? null
  setItem = (k: string, v: string) => void this.data.set(k, v)
  removeItem = (k: string) => void this.data.delete(k)
}
const throwing = {
  getItem: () => {
    throw new Error('blocked')
  },
  setItem: () => {
    throw new Error('blocked')
  },
  removeItem: () => {
    throw new Error('blocked')
  },
}

const FAMILY = '👨\u200D👩\u200D👧'

describe('profile name normalisation (F2.5h)', () => {
  it('trims and collapses whitespace [F2.5h-AC4]', () => {
    expect(normalizeProfileName('  Ada   Lovelace  ')).toBe('Ada Lovelace')
    expect(normalizeProfileName('Ada\u00A0\u00A0Lovelace')).toBe('Ada Lovelace')
  })
  it('turns line breaks and tabs into spaces and removes other control characters [F2.5h-AC4]', () => {
    expect(normalizeProfileName('Ada\nLovelace')).toBe('Ada Lovelace')
    expect(normalizeProfileName('Ada\tLovelace\r\n')).toBe('Ada Lovelace')
    expect(normalizeProfileName('A\u0000d\u0007a\u001b[31m')).toBe('Ada[31m')
    expect(normalizeProfileName('\u007fAda\u009f')).toBe('Ada')
  })
  it('removes bidirectional formatting characters but keeps zero-width joiners [F2.5h-AC4]', () => {
    expect(normalizeProfileName('Ada\u202ELovelace\u202C')).toBe('AdaLovelace')
    expect(normalizeProfileName('\u2066Ada\u2069')).toBe('Ada')
    expect(normalizeProfileName(FAMILY)).toBe(FAMILY)
  })
  it('cuts to 40 characters without splitting an emoji sequence or an accented letter [F2.5h-AC4]', () => {
    expect(PROFILE_NAME_MAX).toBe(40)
    expect(normalizeProfileName('a'.repeat(100))).toBe('a'.repeat(40))
    expect(normalizeProfileName(FAMILY.repeat(50))).toBe(FAMILY.repeat(40))
    const accented = 'é'
    expect(normalizeProfileName(accented.repeat(41))).toBe(accented.repeat(40))
  })
  it('removes invisible fillers inside a name and keeps ZWNJ [F2.5h-AC4]', () => {
    expect(normalizeProfileName('A\u200Bda')).toBe('Ada')
    expect(normalizeProfileName('A\u00ADd\u2060a')).toBe('Ada')
    expect(normalizeProfileName('a\u200Cb')).toBe('a\u200Cb')
  })
  it('trims again after cutting, so a name never ends in a space', () => {
    expect(normalizeProfileName(`${'a'.repeat(39)} bcd`)).toBe('a'.repeat(39))
  })
  it('treats a name that is empty after normalising as unset [F2.5h-AC4]', () => {
    for (const raw of ['', '   ', '\n\t', '\u0000\u0007', '\u202E', '\u200B\u00AD', '\u3164\uFFA0\u115F\u1160', '\u2060\u2064', '\u180E\uFEFF']) expect(normalizeProfileName(raw), JSON.stringify(raw)).toBe('')
  })
})

describe('profile name storage (F2.5h)', () => {
  it('saves the normalised name under agentplane.profileName and reads it back [F2.5h-AC2]', () => {
    const s = new MemoryStorage()
    expect(saveProfileName('  Ada   Lovelace ', s)).toBe('Ada Lovelace')
    expect(s.data.get('agentplane.profileName')).toBe('Ada Lovelace')
    expect(loadProfileName(s)).toBe('Ada Lovelace')
  })
  it('removes the key when the name is cleared [F2.5h-AC5]', () => {
    const s = new MemoryStorage()
    saveProfileName('Ada', s)
    expect(saveProfileName('   ', s)).toBe('')
    expect(s.data.has('agentplane.profileName')).toBe(false)
    expect(loadProfileName(s)).toBe('')
  })
  it('normalises what it reads, so a hand-edited value is never shown raw', () => {
    const s = new MemoryStorage()
    s.data.set('agentplane.profileName', `  ${'x'.repeat(80)}\n`)
    expect(loadProfileName(s)).toBe('x'.repeat(40))
    s.data.set('agentplane.profileName', '\u0000  \n')
    expect(loadProfileName(s)).toBe('')
  })
  it('is unset with no storage and never throws when storage does [F2.5h-AC4]', () => {
    expect(loadProfileName(undefined)).toBe('')
    expect(loadProfileName(throwing)).toBe('')
    expect(saveProfileName('Ada', throwing)).toBe('Ada')
    expect(saveProfileName('Ada', undefined)).toBe('Ada')
  })
})

describe('profile initials (F2.5h)', () => {
  it('is empty for an unset name [F2.5h-AC3]', () => {
    expect(profileInitials('')).toBe('')
    expect(profileInitials('   ')).toBe('')
  })
  it('takes one letter from one word and the first letters of the first two words [F2.5h-AC4]', () => {
    expect(profileInitials('Ada')).toBe('A')
    expect(profileInitials('ada lovelace')).toBe('AL')
    expect(profileInitials('Ada Byron Lovelace')).toBe('AB')
    expect(profileInitials('  Ada   Lovelace ')).toBe('AL')
  })
  it('upper-cases letters of any script', () => {
    expect(profileInitials('łukasz żółć')).toBe('ŁŻ')
    expect(profileInitials('ünal özdemir')).toBe('ÜÖ')
    expect(profileInitials('ωmega')).toBe('Ω')
    expect(profileInitials('анна иванова')).toBe('АИ')
  })
  it('uses one cluster per word for non-Latin names, including combining marks [F2.5h-AC4]', () => {
    expect(profileInitials('山田 太郎')).toBe('山太')
    expect(profileInitials('山田太郎')).toBe('山')
    expect(profileInitials('élise dupont')).toBe('ÉD')
  })
  it('skips words that do not start with a letter or digit, and falls back to the first cluster of an emoji name [F2.5h-AC4]', () => {
    expect(profileInitials('Ana - Maria')).toBe('AM')
    expect(profileInitials('(Ada) Lovelace')).toBe('AL')
    expect(profileInitials('@grace')).toBe('G')
    expect(profileInitials('🙂 Ann')).toBe('A')
    expect(profileInitials('🙂')).toBe('🙂')
    expect(profileInitials(`${FAMILY} !!`)).toBe(FAMILY)
    expect(profileInitials('007 Bond')).toBe('0B')
  })
  it('is bounded for a long name [F2.5h-AC6]', () => {
    const long = `${'Longname'.repeat(2)} ${'Other'.repeat(3)} third and a much longer tail than forty characters`
    expect(profileInitials(long)).toBe('LO')
    expect(profileInitials('x'.repeat(200))).toBe('X')
  })
})

const noop = () => undefined
function html(initial: ProfileMenuState, locale: 'en' | 'pl', name: string | undefined) {
  return renderToStaticMarkup(
    <I18nProvider locale={locale}>
      <ThemeProvider initialChoice="dark">
        <ProfileNameProvider initialName={name}>
          <Sidebar entries={[]} deferred={[]} profile={<ProfileMenu appVersion="0.14.0" initial={initial} onSettings={noop} onShortcuts={noop} onAbout={noop} />} />
        </ProfileNameProvider>
      </ThemeProvider>
    </I18nProvider>,
  )
}
const header = (out: string) => /<b[^>]*data-testid="profile-menu-name"[^>]*>([^<]*)<\/b><span>([^<]*)<\/span>/.exec(out)

describe('sidebar row and menu header (F2.5h)', () => {
  it('show a named profile with its initials, the name and Local [F2.5h-AC2]', () => {
    const out = html('open', 'en', 'Ada Lovelace')
    expect(out).toMatch(/class="av"[^>]*>AL</)
    expect(out).toMatch(/class="me-name"[^>]*>Ada Lovelace</)
    expect(out).toContain('>Local<')
    expect(header(out)?.slice(1)).toEqual(['Ada Lovelace', 'Local profile · stored on this computer'])
    expect(out).not.toContain('Local user')
  })
  it('show the neutral local user and a person icon, not initials, when no name is set, in English [F2.5h-AC3]', () => {
    const out = html('open', 'en', '')
    expect(out).toMatch(/class="me-name"[^>]*>Local user</)
    expect(out).toMatch(/class="av"[^>]*><svg[^>]*>/)
    expect(header(out)?.[1]).toBe('Local user')
    expect(out).not.toMatch(/class="av"[^>]*>[A-Z]{1,2}</)
  })
  it('show Użytkownik lokalny in Polish [F2.5h-AC3]', () => {
    const out = html('open', 'pl', undefined)
    expect(out).toMatch(/class="me-name"[^>]*>Użytkownik lokalny</)
    expect(header(out)?.[1]).toBe('Użytkownik lokalny')
    expect(out).toContain('>Lokalny<')
    expect(out).not.toContain('Local user')
  })
  it('show a typed name as typed in both languages, never translated', () => {
    for (const locale of ['en', 'pl'] as const) expect(html('closed', locale, 'Zoë'), locale).toMatch(/class="me-name"[^>]*>Zoë</)
  })
  it('carry the whole long name as the title and cut it with an ellipsis in CSS [F2.5h-AC6]', () => {
    const shown = normalizeProfileName('Maximilian-Alexander Featherstonehaugh the Third of Many')
    expect([...shown].length).toBe(40)
    const out = html('open', 'en', shown)
    expect(out).toContain(`<span class="me-name" title="${shown}" dir="auto">${shown}</span>`)
    expect(out).toContain(`<b title="${shown}"`)
    const css = readFileSync(fileURLToPath(new URL('../src/styles.css', import.meta.url)), 'utf8')
    for (const selector of ['.me-name', '.pm-who b', '.side-me-name']) {
      const rule = css.split('\n').find((l) => l.startsWith(`${selector}{`))
      expect(rule, selector).toBeDefined()
      expect(rule, selector).toMatch(/overflow:hidden/)
      expect(rule, selector).toMatch(/text-overflow:ellipsis/)
      expect(rule, selector).toMatch(/white-space:nowrap/)
    }
  })
  it('give the standalone sidebar row the same name and icon', () => {
    const bare = (locale: 'en' | 'pl', name?: string) =>
      renderToStaticMarkup(
        <I18nProvider locale={locale}>
          <ProfileNameProvider initialName={name}>
            <Sidebar entries={[]} deferred={[]} />
          </ProfileNameProvider>
        </I18nProvider>,
      )
    expect(bare('en', 'Grace Hopper')).toMatch(/class="avatar" aria-hidden="true"[^>]*>GH<.*<span class="sr-only">Profile: <\/span>Grace Hopper/)
    expect(bare('pl')).toMatch(/class="avatar" aria-hidden="true"[^>]*><svg.*<span class="sr-only">Profil: <\/span>Użytkownik lokalny/)
  })
})

describe('no hard-coded identity (F2.5h)', () => {
  function* walk(dir: string): Generator<string> {
    for (const name of readdirSync(dir)) {
      const p = join(dir, name)
      if (statSync(p).isDirectory()) yield* walk(p)
      else yield p
    }
  }
  it('leaves no personal name, initials constant or placeholder in the renderer [F2.5h-AC1]', () => {
    const src = fileURLToPath(new URL('../src', import.meta.url))
    for (const f of walk(src)) {
      if (!/\.(ts|tsx|css)$/.test(f)) continue
      const text = readFileSync(f, 'utf8')
      expect(text, f).not.toMatch(/Kacper|PROFILE_NAME\b|PROFILE_INITIALS|'KW'|>KW</)
    }
  })
  it('keeps the name out of the bridge, the API wrappers and the console [F2.5h-AC1]', () => {
    for (const file of ['../src/profileName.tsx', '../src/ui/profileAvatar.tsx']) {
      const text = readFileSync(fileURLToPath(new URL(file, import.meta.url)), 'utf8')
      expect(text, file).not.toMatch(/window\.agentplane|fetch\(|XMLHttpRequest|console\./)
    }
    const api = readFileSync(fileURLToPath(new URL('../src/api.ts', import.meta.url)), 'utf8')
    expect(api).not.toMatch(/profileName/)
  })
})

describe('profile name stories (F2.5h)', () => {
  const read = (file: string) => readFileSync(fileURLToPath(new URL(file, import.meta.url)), 'utf8')
  it('cover named, unnamed and long-name states, and the story smoke requires them in EN/PL and both themes [F2.5h-AC6]', () => {
    const smoke = read('../scripts/stories-smoke.cjs')
    for (const id of ['ui-shell--profile-menu-closed', 'ui-shell--profile-menu-open', 'ui-shell--profile-row-named', 'ui-shell--profile-menu-named', 'ui-shell--profile-menu-named-light', 'ui-shell--profile-menu-long-name', 'screens-welcome--step-welcome', 'screens-welcome--step-welcome-name-entered', 'screens-settings--language', 'screens-settings--profile-name-set']) expect(smoke, id).toContain(`'${id}'`)
    const shell = read('../src/ui/shell.stories.tsx')
    for (const name of ['ProfileRowNamed', 'ProfileMenuNamed', 'ProfileMenuNamedLight', 'ProfileMenuLongName']) expect(shell, name).toContain(`export const ${name}`)
    expect(shell).toMatch(/ProfileMenuLongName.*profileName: '.{41,}'/)
    expect(read('../src/welcome.stories.tsx')).toContain('export const StepWelcomeNameEntered')
    expect(read('../src/settings/settings.stories.tsx')).toContain('export const ProfileNameSet')
  })
  it('pins the name through the story parameter, never through storage [F2.5h-AC6]', () => {
    const preview = read('../.storybook/preview.tsx')
    expect(preview).toContain('<ProfileNameProvider')
    expect(preview).toContain('ctx.parameters.profileName')
  })
})
