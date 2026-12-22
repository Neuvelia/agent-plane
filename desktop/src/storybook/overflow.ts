/** The elements of `root` that reach past its right edge or hold content wider than they are. Hidden-text elements do not count. */
export function overflowing(root: HTMLElement): string[] {
  const edge = root.getBoundingClientRect().right
  return [...root.querySelectorAll<HTMLElement>('*')]
    .filter((e) => !e.closest('.sr-only') && (e.getBoundingClientRect().right > edge + 0.5 || (e.clientWidth > 0 && e.scrollWidth > e.clientWidth + 1)))
    .map((e) => `${e.tagName.toLowerCase()} "${(e.textContent ?? '').slice(0, 40)}"`)
}
