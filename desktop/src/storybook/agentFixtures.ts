import type { AgentRow, AgentSettings } from '../types'

const agentRow = (id: string, display: string, over: Partial<AgentRow> = {}): AgentRow => ({ id, display, file: null, source: 'none', option: null, model: null, extraNames: [], env: [], invalid: false, ...over })
export const configured: AgentSettings = {
  catalogue: 'ok',
  ignored: false,
  pending: false,
  adapters: [
    agentRow('codex', 'Codex', { file: 'codex', source: 'chosen' }),
    agentRow('claude', 'Claude Code', { file: 'claude', source: 'chosen', env: [{ name: 'ANTHROPIC_API_KEY', set: true }] }),
    agentRow('cursor-agent', 'Cursor CLI', { env: [{ name: 'CURSOR_API_KEY', set: false }] }),
    agentRow('gemini', 'Gemini CLI', { env: [{ name: 'GEMINI_API_KEY', set: false }] }),
    agentRow('grok', 'Grok Build', { file: 'grok', source: 'chosen', invalid: true, env: [{ name: 'XAI_API_KEY', set: true }] }),
    agentRow('copilot', 'GitHub Copilot', { env: [{ name: 'COPILOT_GITHUB_TOKEN', set: false }, { name: 'GH_TOKEN', set: true }] }),
    agentRow('opencode', 'OpenCode', { file: 'opencode', source: 'chosen', option: { placeholder: 'PROVIDER/MODEL' }, model: 'openai/gpt-5', extraNames: ['OPENAI_API_KEY'], env: [{ name: 'OPENAI_API_KEY', set: false }] }),
  ],
}
// "Connect" (ADR-0088): two programs found on this computer, and a connected agent that still needs a key.
export const found: AgentSettings = {
  ...configured,
  adapters: configured.adapters.map((r) => {
    if (r.id === 'codex') return { ...r, file: null, source: 'none' as const }
    if (r.id === 'claude') return { ...r, providerNames: ['ANTHROPIC_API_KEY', 'CLAUDE_CODE_OAUTH_TOKEN'], env: [{ name: 'ANTHROPIC_API_KEY', set: false }, { name: 'CLAUDE_CODE_OAUTH_TOKEN', set: false }] }
    return r
  }),
}
