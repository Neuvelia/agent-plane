import index from '../../.agents/templates/index.json'
import type { Op } from './editor/types'
import { catalogues } from './i18n'
import type { TemplateAgent } from './templateAgent'

// F2.13 requirement 11 and F2.12 requirement 11: what a repository, an AI agent
// and the app's language do to the draft of a new template. The places to fill
// come only from the template index's `placeholders` (F2.12 requirement 3); the
// template text is never parsed here and the engine applies and validates the
// edits like any other operation.

const PLACEHOLDER = /^nodes\.([^.]+)\.config\.(\w+)$/

type IndexEntry = { id: string; placeholders: { path: string }[] }
const entryOf = (templateId: string) => (index.templates as IndexEntry[]).find((t) => t.id === templateId)

/** The nodes whose `config[key]` the index lists as a placeholder of the template, in index order. */
function placeholderNodes(templateId: string, key: 'workspace' | 'adapter'): string[] {
  return (entryOf(templateId)?.placeholders ?? []).flatMap((p) => {
    const m = PLACEHOLDER.exec(p.path)
    return m && m[2] === key ? [m[1]!] : []
  })
}

/** Whether creating the template offers the "Repository" choice: it has a workspace placeholder. */
export const offersRepository = (templateId: string): boolean => placeholderNodes(templateId, 'workspace').length > 0

/** Whether creating the template offers the "AI agent" choice: it has an adapter placeholder. */
export const offersAgent = (templateId: string): boolean => placeholderNodes(templateId, 'adapter').length > 0

/**
 * The edits that fill the template's workspace placeholders with a chosen
 * repository root: one `set_config` per placeholder. Empty for "Choose later"
 * (null).
 */
export function repositoryFill(templateId: string, root: string | null): Op[] {
  if (root === null) return []
  return placeholderNodes(templateId, 'workspace').map((node) => ({ op: 'set_config', node, path: ['workspace'], value: root }))
}

/**
 * The edits that fill a chosen agent: its `adapter` and, when what it needs is
 * set up, its one sign-in name (never a value) in `environment_refs`. Empty for "Choose
 * later" (null).
 */
export function agentFill(templateId: string, agent: TemplateAgent | null): Op[] {
  if (agent === null) return []
  return placeholderNodes(templateId, 'adapter').flatMap((node): Op[] => {
    const adapter: Op = { op: 'set_config', node, path: ['adapter'], value: agent.id }
    return agent.envNames.length === 0 ? [adapter] : [adapter, { op: 'set_config', node, path: ['environment_refs'], value: [...agent.envNames] }]
  })
}

/**
 * The edit that names a new draft in the app's language. A template file's
 * `name` is the English title, so English needs no edit; neither does Blank.
 */
export function titleFill(templateId: string, title: string): Op[] {
  const english = (catalogues.en as Record<string, string>)[`templates.${templateId}.title`]
  return entryOf(templateId) && title !== english ? [{ op: 'set_name', name: title }] : []
}
