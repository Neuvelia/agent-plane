'use strict'
// Agent environment names read from the person's login shell (F2.14a, ADR-0080,
// amending ADR-0062 decision 1). An app started from the Finder or the Dock
// does not see variables exported in shell startup files; main asks the login
// shell for exactly the agent environment names its own environment lacks.
//
// The shell runs once per set of missing names (normally once per app run):
// argv only, stdin closed, no terminal, its own process group killed on the
// timeout. The script prints only the requested names, between two random
// marker tokens, so startup-file output before or after them is ignored. Values
// stay in this module and go only to the sidecar's environment: nothing here
// logs, and lookup() returns names and reason codes, never a value.
const childProcess = require('node:child_process')
const crypto = require('node:crypto')
const path = require('node:path')

const TIMEOUT_MS = 5000
const MAX_OUTPUT_BYTES = 256 * 1024
const NAME = /^[A-Za-z_][A-Za-z0-9_]{0,127}$/
// Shells whose `-l -i -c SCRIPT ARG0 ARGS...` and builtins the script relies on are POSIX-like.
const SHELLS = new Set(['sh', 'bash', 'zsh', 'dash', 'ksh', 'mksh'])
const PLATFORMS = new Set(['darwin', 'linux'])
// $1 is the marker, the rest are names. `command` skips aliases and functions
// that interactive startup files define; printenv separates unset from empty.
const SCRIPT = [
  'm=$1; shift',
  "command printf '\\n%s\\0' \"$m\"",
  'for n in "$@"; do',
  '  if command printenv "$n" >/dev/null 2>&1; then',
  "    command printf '%s\\0' \"$n\"; command printenv \"$n\"; command printf '\\0'",
  '  fi',
  'done',
  "command printf '%s\\0' \"$m\"",
].join('\n')

const isSet = (env, name) => Object.prototype.hasOwnProperty.call(env, name) && typeof env[name] === 'string'

/**
 * The values between the two marker tokens: `NAME\0VALUE\n\0` per set name.
 * Returns a Map, or null when the markers are missing or the body is malformed.
 */
function parseOutput(text, marker, names) {
  const token = `${marker}\0`
  const start = text.indexOf(token)
  if (start < 0) return null
  const from = start + token.length
  const end = text.indexOf(token, from)
  if (end < 0) return null
  const parts = text.slice(from, end).split('\0')
  if (parts.pop() !== '' || parts.length % 2 !== 0) return null
  const values = new Map()
  for (let i = 0; i < parts.length; i += 2) {
    const [name, value] = [parts[i], parts[i + 1]]
    if (!names.includes(name) || values.has(name) || !value.endsWith('\n')) return null
    values.set(name, value.slice(0, -1))
  }
  return values
}

/** Why the shell cannot be asked at all, or null when it can. */
function shellRefusal(shell) {
  if (typeof shell !== 'string' || !path.isAbsolute(shell)) return 'no_shell'
  return SHELLS.has(path.basename(shell)) ? null : 'unsupported_shell'
}

/** Kills the shell's process group (it leads its own, detached), ignoring one already gone. */
function killGroup(child, kill) {
  try {
    kill(-child.pid, 'SIGKILL')
  } catch {
    // the group has already exited
  }
}

/**
 * Runs the login shell once for names. Resolves { values: Map, reason: null }
 * or { values: empty Map, reason } with reason one of timed_out, exit_failed, unreadable.
 * deps: { spawn, kill, timeoutMs }.
 */
function runShell(shell, names, env, deps) {
  const marker = `agentplane-${crypto.randomBytes(16).toString('hex')}`
  return new Promise((resolve) => {
    let child
    const chunks = [] // raw bytes: a UTF-8 character may span two chunks
    let bytes = 0
    let exitCode
    let settled = false
    let timer = null
    const settle = (values, reason) => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      child?.stdout?.destroy()
      resolve({ values: values ?? new Map(), reason })
    }
    const fail = (reason) => {
      if (child?.pid) killGroup(child, deps.kill)
      settle(null, reason)
    }
    const check = () => {
      if (exitCode === undefined) return
      if (exitCode !== 0) return settle(null, 'exit_failed')
      const values = parseOutput(Buffer.concat(chunks, bytes).toString('utf8'), marker, names)
      if (values) settle(values, null)
    }
    try {
      child = deps.spawn(shell, ['-l', '-i', '-c', SCRIPT, 'agentplane-env', marker, ...names], { stdio: ['ignore', 'pipe', 'ignore'], detached: true, env, windowsHide: true })
    } catch {
      return settle(null, 'exit_failed')
    }
    timer = setTimeout(() => fail('timed_out'), deps.timeoutMs)
    child.on('error', () => fail('exit_failed'))
    child.stdout.on('data', (chunk) => {
      bytes += chunk.length
      if (bytes > MAX_OUTPUT_BYTES) return fail('unreadable')
      chunks.push(chunk)
      check()
    })
    child.on('exit', (code) => {
      exitCode = code === null ? -1 : code
      check()
    })
    child.on('close', () => {
      check()
      settle(null, 'unreadable')
    })
  })
}

/**
 * deps: { platform, env (main's own environment), spawn?, kill?, timeoutMs? }.
 * The returned object remembers, for the app's lifetime, the value or the
 * failure reason of every name it asked the shell for (ADR-0080 decision 4).
 */
function createLoginShell(deps) {
  const run = { spawn: deps.spawn ?? childProcess.spawn, kill: deps.kill ?? process.kill, timeoutMs: deps.timeoutMs ?? TIMEOUT_MS }
  const values = new Map() // name -> value found in the login shell
  const reasons = new Map() // name -> reason code, or null when the shell was read
  const missing = (names) => [...new Set(names)].filter((n) => NAME.test(n) && !isSet(deps.env, n) && !reasons.has(n))

  /** Asks the shell for the names main's environment lacks and that were never asked for; no shell runs when there are none. */
  async function resolve(names) {
    const wanted = missing(names)
    if (wanted.length === 0 || !PLATFORMS.has(deps.platform)) return
    const refusal = shellRefusal(deps.env.SHELL)
    const read = refusal ? { values: new Map(), reason: refusal } : await runShell(deps.env.SHELL, wanted, deps.env, run)
    for (const name of wanted) {
      reasons.set(name, read.reason)
      if (read.values.has(name)) values.set(name, read.values.get(name))
    }
  }

  return {
    resolve,
    /** The shell's values for names, for the sidecar's environment only (main's own environment wins). */
    valuesFor(names) {
      const out = {}
      for (const name of names) if (!isSet(deps.env, name) && values.has(name)) out[name] = values.get(name)
      return out
    },
    /** For the bridge view: whether the shell set name, and the reason code of a failed read. No value. */
    lookup(name) {
      return { set: values.has(name), reason: reasons.get(name) ?? null }
    },
  }
}

module.exports = { createLoginShell, parseOutput, SCRIPT, TIMEOUT_MS }
