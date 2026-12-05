import type { AttemptDiffFile, AttemptDiffSummary, AttemptInputView, ChangedFilesScopeView, CheckView, EvidenceReference } from './reducer'

// Typed views of event payloads the run view keeps (gate_check, attempt_input).
// Payloads are untrusted JSON: every field is checked for its type and a missing
// or malformed one becomes empty, never a thrown error.

/** A number field, or `fallback` when the field is missing or not a number. */
export const num = (v: unknown, fallback = 0): number => (typeof v === 'number' ? v : fallback)
/** A string field, or '' when the field is missing or not a string. */
export const str = (v: unknown): string => (typeof v === 'string' ? v : '')

/** Decodes a base64 byte field (log data, evidence output) as UTF-8 text. */
export function decode(base64: unknown): string {
  if (typeof base64 !== 'string' || base64 === '') return ''
  const binary = atob(base64)
  const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0))
  return new TextDecoder().decode(bytes)
}

function reference(v: unknown): EvidenceReference | undefined {
  if (!v || typeof v !== 'object') return undefined
  const r = v as Record<string, unknown>
  return { kind: str(r.kind), state: str(r.state), reason: r.reason ? str(r.reason) : undefined }
}

export function checkView(p: Record<string, unknown>): CheckView {
  const evidence = (Array.isArray(p.evidence) ? p.evidence : []) as Record<string, unknown>[]
  const scope = (p.scope && typeof p.scope === 'object' ? p.scope : {}) as Record<string, unknown>
  return {
    checkId: str(p.check_id),
    kind: str(p.kind),
    verdict: str(p.verdict),
    reason: str(p.reason),
    durationMs: Math.round(num(p.duration_ns) / 1e6),
    checkedInputs: strings(scope.checked_inputs),
    changedFilesScope: changedFilesScope(p.changed_files_scope),
    evidence: evidence.map((e) => ({
      kind: str(e.kind),
      source: str(e.source),
      path: e.path ? str(e.path) : undefined,
      exitCode: typeof e.exit_code === 'number' ? e.exit_code : undefined,
      stdout: e.stdout ? decode(e.stdout) : undefined,
      stderr: e.stderr ? decode(e.stderr) : undefined,
      omitted: typeof e.omitted === 'number' ? e.omitted : undefined,
      reference: reference(e.reference),
    })),
  }
}

const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])

function changedFilesScope(v: unknown): ChangedFilesScopeView | undefined {
  if (!v || typeof v !== 'object') return undefined
  const c = v as Record<string, unknown>
  return { mode: str(c.mode), allowedPaths: strings(c.allowed_paths), scopeRedacted: c.scope_redacted === true, observedCount: num(c.observed_count) }
}

export function attemptInput(p: Record<string, unknown>): AttemptInputView {
  return {
    taskFingerprint: str(p.task_fingerprint),
    intendedScope: strings(p.intended_scope),
    scopePresent: p.scope_present === true,
    scopeOmitted: p.scope_omitted === true,
    contextRefsPresent: p.context_refs_present === true,
    environmentRefsPresent: p.environment_refs_present === true,
    referencesOmitted: p.references_omitted === true,
  }
}

/** The engine bounds one attempt_diff event to 16 KiB; a longer patch here is cut, never trusted. */
const MAX_PATCH_CHARS = 16 * 1024

export function attemptDiffFile(p: Record<string, unknown>): AttemptDiffFile {
  const patch = str(p.patch)
  const cut = patch.length > MAX_PATCH_CHARS
  return {
    path: str(p.path),
    change: str(p.change),
    addedLines: num(p.added_lines),
    deletedLines: num(p.deleted_lines),
    binary: p.binary === true,
    truncated: p.truncated === true || cut,
    redacted: p.redacted === true,
    patch: cut ? patch.slice(0, MAX_PATCH_CHARS) : patch,
    omittedReason: str(p.omitted_reason) || undefined,
  }
}

export function attemptDiffSummary(p: Record<string, unknown>): AttemptDiffSummary {
  return { files: num(p.files), omittedFiles: num(p.omitted_files), addedLines: num(p.added_lines), deletedLines: num(p.deleted_lines), diagnosticCode: str(p.diagnostic_code) || undefined }
}
