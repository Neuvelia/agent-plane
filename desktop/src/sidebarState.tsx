import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useI18n } from './i18n'
import { Icon } from './ui/icons'

// F2.5j (ADR-0105): whether the side menu beside the icon rail is collapsed. A renderer
// preference in localStorage, like the theme; it holds nothing about runs or graphs.

const STORAGE_KEY = 'tarmind.sideMenu'
const COLLAPSED = 'collapsed'
/** A little longer than the slide in styles.css (.side-moving), which runs only while this lasts. */
const MOVE_MS = 300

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
  /** True while the menu slides, so that resizing the window never animates the layout. */
  moving: boolean
  toggle: () => void
  /** True once after a toggle: the button that replaces the pressed one takes the focus. */
  takeFocus: () => boolean
}

const Ctx = createContext<SidebarState>({ collapsed: false, moving: false, toggle: () => undefined, takeFocus: () => false })

export function SidebarStateProvider({ children }: { children: ReactNode }) {
  const [collapsed, setCollapsed] = useState(loadCollapsed)
  const [moving, setMoving] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  const toggled = useRef(false)
  const toggle = useCallback(() => {
    toggled.current = true
    saveCollapsed(!collapsed)
    setCollapsed(!collapsed)
    setMoving(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setMoving(false), MOVE_MS)
  }, [collapsed])
  const takeFocus = useCallback(() => {
    const was = toggled.current
    toggled.current = false
    return was
  }, [])
  const value = useMemo(() => ({ collapsed, moving, toggle, takeFocus }), [collapsed, moving, toggle, takeFocus])
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export function useSidebarState(): SidebarState {
  return useContext(Ctx)
}

/** One of the two places of the button. Both stay mounted so they can move; only the one in use can be reached. */
function ToggleButton({ inUse }: { inUse: boolean }) {
  const { t } = useI18n()
  const { collapsed, toggle, takeFocus } = useSidebarState()
  const button = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    if (inUse && takeFocus()) button.current?.focus({ preventScroll: true })
  }, [inUse, takeFocus])
  const label = t(collapsed ? 'nav.expandMenu' : 'nav.collapseMenu')
  return (
    <button ref={button} type="button" className="side-toggle" aria-label={label} title={label} aria-expanded={!collapsed} onClick={toggle} data-testid={inUse ? 'side-toggle' : undefined}>
      <Icon name="sidebar" size={18} />
    </button>
  )
}

/** The button above the open side menu; the menu around it is inert while collapsed. */
export function CollapseMenu() {
  return <ToggleButton inUse={!useSidebarState().collapsed} />
}

/** The same button at the start of a screen's header row, there while the side menu is collapsed. */
export function ExpandMenu() {
  const { collapsed } = useSidebarState()
  return (
    <span className="side-expand" inert={!collapsed}>
      <ToggleButton inUse={collapsed} />
    </span>
  )
}
