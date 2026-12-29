'use strict'
// The exact API surface the renderer may reach (ADR-0021). Anything else,
// including /graphs/grants (which only the main process calls), is refused here
// and never forwarded to the sidecar. Ids are the characters the engine issues;
// they cannot contain '.', '%' or '/' in a way that would climb out of a route
// ("..", "%2e%2e") because an id must start with a letter or digit.
const ID = '[A-Za-z0-9][A-Za-z0-9._-]*'

const RULES = [
  ['GET', /^\/runs$/],
  ['POST', /^\/runs$/],
  ['GET', new RegExp(`^/runs/${ID}$`)],
  ['POST', new RegExp(`^/runs/${ID}/decisions/${ID}$`)],
  // Cancel one run (ADR-0079): no body, see BODY_RULES.
  ['POST', new RegExp(`^/runs/${ID}/cancel$`)],
  // Resume one interrupted run (F3.3a): only `retry`, see BODY_RULES.
  ['POST', new RegExp(`^/runs/${ID}/resume$`)],
  ['GET', /^\/approvals$/],
  ['POST', /^\/graphs\/(validate|open|stat|edit)$/],
  ['PUT', /^\/graphs\/save$/],
  // Read-only requested permissions of a graph (F3.9c, ADR-0039).
  ['POST', /^\/graphs\/permissions$/],
  // Read-only capability report (F2.11, ADR-0025).
  ['GET', /^\/capabilities$/],
  ['POST', /^\/capabilities\/check$/],
]

function isAllowed(method, requestPath) {
  if (typeof method !== 'string' || typeof requestPath !== 'string') return false
  return RULES.some(([m, re]) => m === method && re.test(requestPath))
}

// The two routes whose body can name a graph file accept exactly these keys from
// the renderer, so a file is addressed by grant (or validated as text) and never
// by path. This is a key allow-list, not a deny-list: the Go API decodes JSON keys
// case-insensitively, so "GRAPH_PATH" would reach `graph_path`.
// An empty key list means the route takes no body at all: the request is
// forwarded only when the renderer sent none (ADR-0079 decision 1: the client
// chooses nothing about a cancel; even `{}` or `null` would be a body).
const BODY_RULES = [
  // graph_version: the reviewed graph; the engine refuses another one (ADR-0021).
  // max_concurrency: the per-run, lower-only bound of ADR-0064; the engine checks its value.
  ['POST', /^\/runs$/, ['graph_grant', 'graph_version', 'inputs', 'max_concurrency']],
  ['POST', /^\/graphs\/validate$/, ['grant', 'text']],
  // A saved file only: the engine probes the folders it names, never those of
  // unsaved text (ADR-0039). No policy_mode: the view shows what the engine's
  // own mode and the graph give.
  ['POST', /^\/graphs\/permissions$/, ['grant']],
  ['POST', new RegExp(`^/runs/${ID}/cancel$`), []],
  // The desktop decides no approval here: the approval panel does (F3.3a).
  ['POST', new RegExp(`^/runs/${ID}/resume$`), ['retry']],
]

function isBodyAllowed(method, requestPath, body) {
  const rule = BODY_RULES.find(([m, re]) => m === method && re.test(requestPath))
  if (!rule) return true
  if (rule[2].length === 0) return body === undefined
  if (body === null || typeof body !== 'object' || Array.isArray(body)) return false
  return Object.keys(body).every((key) => rule[2].includes(key))
}

const RESUME_PATH = new RegExp(`^/runs/${ID}/resume$`)

/** A request that makes the engine execute a run: a restart must not cancel it (ADR-0060 decision 6). */
function startsRun(method, requestPath) {
  return method === 'POST' && (requestPath === '/runs' || RESUME_PATH.test(requestPath))
}

module.exports = { isAllowed, isBodyAllowed, startsRun, ID }
