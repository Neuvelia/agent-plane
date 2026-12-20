import index from '../../.agents/templates/index.json'
import type { Op } from './editor/types'

// F2.13 requirement 11: what a repository chosen for an agent template does to
// the new draft. The places to fill come only from the template index's
// `placeholders` (F2.12 requirement 3); the template text is never parsed here
// and the engine applies and validates the edits like any other operation.

const WORKSPACE_PLACEHOLDER = /^nodes\.([^.]+)\.config\.workspace$/

type IndexEntry = { id: string; placeholders: { path: string }[] }

/** The nodes whose `config.workspace` the index lists as a placeholder of the template, in index order. */
export function workspaceNodes(templateId: string): string[] {
  const entry = (index.templates as IndexEntry[]).find((t) => t.id === templateId)
  return (entry?.placeholders ?? []).flatMap((p) => WORKSPACE_PLACEHOLDER.exec(p.path)?.slice(1, 2) ?? [])
}

/** Whether creating the template offers the "Repository" choice: it has a workspace placeholder. */
export const offersRepository = (templateId: string): boolean => workspaceNodes(templateId).length > 0

/**
 * The edits that fill the template's workspace placeholders with a chosen
 * repository root: one `set_config` per placeholder. Empty for "Fill in later"
 * (null), so the draft stays exactly F2.12's.
 */
export function repositoryFill(templateId: string, root: string | null): Op[] {
  if (root === null) return []
  return workspaceNodes(templateId).map((node) => ({ op: 'set_config', node, path: ['workspace'], value: root }))
}
