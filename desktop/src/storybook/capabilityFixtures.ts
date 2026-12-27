import recorded from '../../test/fixtures/capabilities-linux.json'
import type { CapabilityReport, CapabilityTool } from '../capabilities'

// F2.11 capability reports for stories. `linux` is recorded from a real
// `agentplane serve` (GET /capabilities on Linux, no AGENTPLANE_CODEX_BIN). The
// others change only row fields to statuses and reasons the engine produces
// (internal/capability tests pin each mapping), so every screen state can be shown.
export const linux = recorded as CapabilityReport

export const withRows = (base: CapabilityReport, rows: Record<string, Partial<CapabilityTool>>, engine: Partial<CapabilityReport['engine']> = {}): CapabilityReport => ({
  ...base,
  engine: { ...base.engine, ...engine },
  tools: base.tools.map((t) => ({ ...t, ...(rows[t.id] ?? {}) })),
})

export const allAvailable = withRows(linux, { codex: { status: 'available', version: '0.163.0', reason: '' }, claude: { status: 'detected_no_adapter' }, 'cursor-agent': { status: 'detected_no_adapter' }, gemini: { status: 'detected_no_adapter' } })
// Claude Code connected: the only agent whose graph setup offers.
export const claudeConnected = withRows(allAvailable, { claude: { status: 'available', kind: 'agent_adapter', version: '2.1.355', reason: '' } })
export const gitMissing = withRows(linux, { git: { status: 'missing', version: '' } })
export const codexFoundOnPath = withRows(linux, { codex: { reason: 'found_on_path' } })
export const clisFound = withRows(linux, { claude: { status: 'detected_no_adapter' }, gemini: { status: 'detected_no_adapter' } })
export const codexUnsupportedVersion = withRows(linux, { codex: { status: 'unsupported_version', reason: 'missing_required_flags' } })
// An adapter whose binary is gone (a warning), next to an agent CLI that is missing (neutral): #220 D1.
export const codexMissing = withRows(linux, { codex: { status: 'missing', reason: 'not_executable' }, claude: { status: 'missing' } })
export const windows = withRows(
  linux,
  { git: { status: 'unsupported_platform', version: '', reason: 'platform_not_supported' }, codex: { status: 'unsupported_platform', reason: 'platform_not_supported' }, shell: { status: 'unsupported_platform', reason: 'platform_not_supported' }, claude: { status: 'detected_no_adapter' } },
  { os: 'windows', arch: 'amd64' },
)
export const detectionError = withRows(linux, { git: { status: 'error', version: '', reason: 'probe_timeout' }, codex: { status: 'error', reason: 'probe_failed' } })
export const shellMissing = withRows(linux, { shell: { status: 'missing', version: '' } })

/** A report whose engine states its max concurrency (ADR-0064). */
export const withMaxConcurrency = withRows(linux, {}, { max_concurrency: { default: 4, limit: 4 } })

const row = (id: string, status: string, version = '', reason = '', kind = 'agent_adapter'): CapabilityTool => ({ id, kind, status, version, reason })
const allAgents = (rows: CapabilityTool[]): CapabilityReport => ({ ...linux, tools: [...linux.tools.filter((t) => t.id === 'git'), ...rows, ...linux.tools.filter((t) => t.id === 'shell' || t.id === 'docker')] })

/** Setup's rows: one agent connected, one connected without its key, one installed, four not installed. */
export const setupMixed = allAgents([
  row('codex', 'available', '0.163.0'),
  row('copilot', 'not_configured', '', 'no_binary_configured'),
  row('claude', 'available', '2.1.355'),
  row('cursor-agent', 'detected_no_adapter', '', '', 'agent_cli'),
  row('gemini', 'missing', '', '', 'agent_cli'),
  row('grok', 'missing', '', '', 'agent_cli'),
  row('opencode', 'missing', '', '', 'agent_cli'),
])

/** A computer with no agent at all. */
export const setupNoAgents = allAgents([
  row('codex', 'not_configured', '', 'no_binary_configured'),
  row('copilot', 'not_configured', '', 'no_binary_configured'),
  ...['claude', 'cursor-agent', 'gemini', 'grok', 'opencode'].map((id) => row(id, 'missing', '', '', 'agent_cli')),
])

/** The engine on Windows, with every agent row as it reports them there. */
export const setupWindows = withRows(windows, {}, {})
