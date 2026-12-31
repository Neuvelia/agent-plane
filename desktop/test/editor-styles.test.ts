import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// Both stylesheets are global, so a class styled by both changes screens that have nothing to do with the
// editor: the start screen once restyled the agent popover and Settings through a shared `st-` prefix.
const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

/** The classes a stylesheet's selectors start with: the elements it styles or scopes its rules to. */
function leadingClasses(css: string): Set<string> {
  const found = new Set<string>()
  for (const [, selectors] of css.matchAll(/([^{}]+)\{/g)) {
    for (const selector of selectors!.split(',')) {
      const name = /^\s*\.([\w-]+)/.exec(selector)?.[1]
      if (name) found.add(name)
    }
  }
  return found
}

// Scopes both files may start a selector with, and React Flow's own class.
const SHARED = ['app', 'ev2', 'mac', 'react-flow__handle']

describe('the graph editor stylesheet', () => {
  it('styles no class that the app stylesheet styles', () => {
    const app = leadingClasses(read('../src/styles.css'))
    expect(app.has('st-body')).toBe(true)
    const both = [...leadingClasses(read('../src/editor/editor-v2.css'))].filter((name) => app.has(name))
    expect(both.sort()).toEqual(SHARED)
  })
})
