import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { GlobalBar, Sidebar, type NavEntry } from '../src/ui/shell'

const active: NavEntry[] = [{ id: 'runs', icon: 'runs', label: 'nav.runs', active: true, onSelect: () => undefined }, { id: 'approvals', icon: 'approvals', label: 'nav.approvals', badge: 2, onSelect: () => undefined }]
const primary: NavEntry = { id: 'new', icon: 'new', label: 'nav.new', onSelect: () => undefined }
const footer: NavEntry[] = [{ id: 'settings', icon: 'settings', label: 'nav.settings', onSelect: () => undefined }]
const deferred: NavEntry[] = ['projects', 'runners', 'docs'].map((id) => ({ id, icon: id as 'projects', label: `nav.${id}` as 'nav.projects' }))

function html() {
  return renderToStaticMarkup(
    <>
      <Sidebar title="Home" primary={primary} entries={active} recent={<div data-testid="recent-slot" />} deferred={deferred} footer={footer} />
    </>,
  )
}

describe('Sidebar deferred entries', () => {
  it('renders each deferred surface as aria-disabled, non-interactive, with a Soon tag', () => {
    const out = html()
    for (const id of ['projects', 'runners', 'docs']) {
      const m = new RegExp(`<div[^>]*data-testid="nav-${id}"[^>]*>`).exec(out)
      expect(m, id).not.toBeNull()
      expect(m![0]).toContain('aria-disabled="true"')
      expect(m![0]).not.toContain('tabindex')
      // Not a button or link, so it cannot take focus or fire navigation.
      expect(out).not.toMatch(new RegExp(`<(button|a)[^>]*data-testid="nav-${id}"`))
    }
    expect((out.match(/Soon/g) ?? []).length).toBe(3)
  })
  it('starts with the brand mark, then the entries and the footer on the rail, then the titled side menu [F2.5b-AC4] [F2.5j-AC4]', () => {
    const out = html()
    const order = ['side-drag', 'class="side-logo"', 'data-testid="nav-runs"', 'data-testid="nav-settings"', 'data-testid="profile"', 'data-testid="side-toggle"', '>Home</strong>', 'data-testid="nav-new"', 'data-testid="recent-slot"', 'data-testid="nav-projects"'].map((m) => out.indexOf(m))
    expect(order.every((i) => i > -1)).toBe(true)
    expect([...order].sort((a, b) => a - b)).toEqual(order)
  })
  it('renders New run as a real button and the approvals count as plain text [F2.5b-AC4]', () => {
    const out = html()
    expect(out).toMatch(/<button[^>]*class="side-new"[^>]*data-testid="nav-new"/)
    expect(out).toMatch(/class="nav-count" data-testid="approvals-badge">2</)
  })
  it('groups the deferred surfaces under Later', () => {
    expect(html()).toMatch(/id="side-later">Later</)
  })
  it('shows the neutral local user with a person icon and an accessible name in the footer when no name is set [F2.5h-AC3]', () => {
    expect(html()).toMatch(/class="avatar" aria-hidden="true"[^>]*><svg.*<span class="sr-only">Profile: <\/span>Local user/)
  })
  it('keeps Settings an enabled, real button', () => {
    expect(html()).toMatch(/<button[^>]*data-testid="nav-settings"/)
  })
  it('keeps the active entry a real button marked as current', () => {
    expect(html()).toMatch(/<button[^>]*aria-current="page"[^>]*data-testid="nav-runs"/)
  })
})

describe('GlobalBar', () => {
  const bar = (lost: boolean) =>
    renderToStaticMarkup(
      <>
        <GlobalBar lost={lost} />
      </>,
    )
  it('does not carry the brand (it lives at the top of the sidebar)', () => {
    const out = bar(false)
    expect(out).not.toContain('<img')
    expect(out).not.toContain('>Tarmind<')
  })
  it('carries no profile (it lives in the sidebar footer)', () => {
    expect(bar(false)).not.toContain('data-testid="profile"')
  })
  it('reports the connection state', () => {
    expect(bar(false)).toContain('Engine connected')
    expect(bar(true)).toContain('Connection lost')
  })
  it('has no toggle buttons', () => {
    expect(bar(false)).not.toContain('aria-pressed')
  })
})

describe('sidebar header alignment', () => {
  const css = readFileSync(join(__dirname, '..', 'src', 'styles.css'), 'utf8')
  const rule = (selector: string) => css.split('\n').find((l) => l.startsWith(`${selector}{`)) ?? ''

  it('keeps the project list scrollable beside the icon rail [F2.5j-AC1]', () => {
    expect(rule('.side-context')).toContain('overflow:auto')
    expect(html()).toContain('class="nav-label">Runs</span>')
  })
  it('keeps the macOS window controls clear and the title area draggable [F2.5j-AC3]', () => {
    expect(css).toContain('.mac .global-bar,.mac .side-drag{-webkit-app-region:drag}')
    expect(rule('.side-drag')).toContain('height:var(--bar-height)')
    expect(css).toContain('.mac:not(.full-screen) .side-collapsed{--rail-width:88px}')
    expect(readFileSync(join(__dirname, '..', 'electron', 'main.cjs'), 'utf8')).toContain('trafficLightPosition: { x: 14, y: 16 }')
    expect(css).toContain('.mac:not(.full-screen) .side-rail{padding-top:var(--bar-height)}')
    expect(css).toContain('.mac .side-top button{-webkit-app-region:no-drag}')
  })
  it('frames the content of every screen but setup [F2.5j-AC4]', () => {
    expect(rule('.app:not(.setup-mode)>.col')).toMatch(/border:1px solid var\(--card-line\);border-radius:14px/)
  })
})
