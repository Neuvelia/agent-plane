import { createContext, useCallback, useContext, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useI18n } from './i18n'
import { Icon } from './ui/icons'

// F2.5j (ADR-0105): whether the side menu beside the icon rail is collapsed. A renderer
// preference in localStorage, like the theme; it holds nothing about runs or graphs.

const STORAGE_KEY = 'tarmind.sideMenu'
const COLLAPSED = 'collapsed'

/** Reads the saved choice. Missing, unknown or throwing storage yields an open menu. */
export function loadCollapsed(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === COLLAPSED
  } catch {
    return false
  }
}

function saveCollapsed(collapsed: boolean): void {
  try {
    if (collapsed) localStorage.setItem(STORAGE_KEY, COLLAPSED)
    else localStorage.removeItem(STORAGE_KEY)
  } catch {
    // Unavailable storage: the choice lasts for the session only.
  }
}

interface SidebarState {
  collapsed: boolean
  toggle: () => void
  /** True once after a toggle: the button that replaces the pressed one takes the focus. */
  takeFocus: () => boolean
}

const Ctx = createContext<SidebarState>({ collapsed: false, toggle: () => undefined, takeFocus: () => false })

export function SidebarStateProvider({ children }: { children: ReactNode }) {
  const [collapsed, setCollapsed] = useState(loadCollapsed)
  const toggled = useRef(false)
  const toggle = useCallback(() => {
    toggled.current = true
    saveCollapsed(!collapsed)
    setCollapsed(!collapsed)
  }, [collapsed])
  const takeFocus = useCallback(() => {
    const was = toggled.current
    toggled.current = false
    return was
  }, [])
  const value = useMemo(() => ({ collapsed, toggle, takeFocus }), [collapsed, toggle, takeFocus])
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useSidebarState(): SidebarState {
  return useContext(Ctx)
}

function ToggleButton() {
  const { t } = useI18n()
  const { collapsed, toggle, takeFocus } = useSidebarState()
  const button = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    if (takeFocus()) button.current?.focus({ preventScroll: true })
  }, [takeFocus])
  const label = t(collapsed ? 'nav.expandMenu' : 'nav.collapseMenu')
  return (
    <button ref={button} type="button" className="side-toggle" aria-label={label} title={label} aria-expanded={!collapsed} onClick={toggle} data-testid="side-toggle">
      <Icon name="sidebar" size={18} />
    </button>
  )
}

/** The button above the open side menu. */
export function CollapseMenu() {
  return useSidebarState().collapsed ? null : <ToggleButton />
}

/** The same button at the start of a screen's header row while the side menu is collapsed. */
export function ExpandMenu() {
  return useSidebarState().collapsed ? <ToggleButton /> : null
}
