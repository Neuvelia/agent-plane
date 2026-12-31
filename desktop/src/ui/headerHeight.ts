// Editor and inspector actions can wrap. Keep the projects edge aligned even
// when a long file name, an error or a narrow window adds another row.
export function syncHeaderHeight(bar: HTMLElement | null) {
  const shell = bar?.closest<HTMLElement>('.app')
  if (!bar || !shell || typeof ResizeObserver === 'undefined') return
  const measure = () => shell.style.setProperty('--header-height', bar.offsetHeight + 'px')
  const observer = new ResizeObserver(measure)
  observer.observe(bar)
  measure()
  return () => {
    observer.disconnect()
    shell.style.removeProperty('--header-height')
  }
}
