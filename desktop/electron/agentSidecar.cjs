'use strict'
// How the sidecar is started for Agent nodes (F2.14 requirement 3, ADR-0060
// decisions 1 and 6, ADR-0062 decisions 4 to 6, ADR-0080): its adapter flags,
// its explicit environment (main's own, then the login shell's values) and
// redaction list, the retry after `serve` refused the agent configuration, and
// the restart that is refused while runs are active.
// Values stay in `env`, which goes only to spawn; nothing here logs.
const { catalogueNames, isSet, KNOWN_PROVIDER_ENV } = require('./agents.cjs')
const { agentNamesOf, binaryOf } = require('./agentSettings.cjs')
const { serveFlags } = require('./recording.cjs')

const USAGE_EXIT = 2

/** --redact-env names that recording passes (serveFlags args come in `--redact-env NAME` pairs). */
const redactedBy = (args) => args.filter((_, i) => i > 0 && args[i - 1] === '--redact-env')

/** The rows passed to `serve`, in table order, with their flags and agent environment names. */
function configuredRows(catalogue, config, env, exclude) {
  const rows = []
  for (const row of catalogue) {
    const entry = config.adapters[row.id]
    const binary = binaryOf(entry)
    if (!binary.path || exclude.has(row.id)) continue
    const args = ['--' + row.binFlag, binary.path]
    const model = row.option && entry && entry.model
    if (model) args.push('--' + row.option.flag, model)
    rows.push({ id: row.id, source: binary.source, hasOption: Boolean(model), args, names: agentNamesOf(row, entry) })
  }
  return rows
}

/** The agent environment names of the rows a start would configure (ADR-0062 decision 4): what the login shell is asked for. */
function agentEnvNames(catalogue, config, env) {
  return catalogue ? [...new Set(configuredRows(catalogue, config, env, new Set()).flatMap((r) => r.names))] : []
}

/**
 * Main's environment without the provider catalogue's names, plus the set agent
 * environment names of configured rows: main's value first, else the login
 * shell's (ADR-0080 decision 2). A shell value is never added for another name.
 */
function sidecarEnv(env, login, providerNames, agentNames) {
  const out = { ...env }
  for (const name of providerNames) delete out[name]
  for (const name of agentNames) {
    if (isSet(env, name)) out[name] = env[name]
    else if (isSet(login, name)) out[name] = login[name]
  }
  return out
}

/**
 * The arguments after `serve --store-dir DIR` and the environment for one start.
 * input: { catalogue (null when `adapters --json` failed), config, env, recording, exclude (Set of ids),
 * concurrency (optional `--max-concurrency N` pair, F2.5i), login (optional values the login shell
 * gave for names env lacks, ADR-0080) }.
 * Without a table no adapter is configured, and the known catalogue names
 * (KNOWN_PROVIDER_ENV) are removed exactly as the table's would be.
 * Recording's --redact-env names are checked against the sidecar's own
 * environment, so a catalogue name it lost is reported missing instead of
 * stopping `serve`; agent names already redacted by recording are not repeated.
 */
function sidecarPlan(input) {
  const rows = input.catalogue ? configuredRows(input.catalogue, input.config, input.env, input.exclude) : []
  const agentNames = [...new Set(rows.flatMap((r) => r.names))]
  const providerNames = input.catalogue ? catalogueNames(input.catalogue) : KNOWN_PROVIDER_ENV
  const env = sidecarEnv(input.env, input.login ?? {}, providerNames, agentNames)
  const recording = serveFlags(input.recording, env, input.platform)
  const already = redactedBy(recording.args)
  const redact = agentNames.filter((name) => isSet(env, name) && !already.includes(name))
  return {
    args: [...recording.args, ...(input.concurrency ?? []), ...rows.flatMap((r) => r.args), ...redact.flatMap((name) => ['--redact-env', name])],
    env,
    recording: { recording: recording.recording, diffs: recording.diffs, shellLogs: recording.shellLogs, resumable: recording.resumable, missing: recording.missing },
    configured: rows.map(({ id, source, hasOption }) => ({ id, source, hasOption })),
  }
}

const isUsageExit = (err) => Boolean(err) && err.exitCode === USAGE_EXIT

/**
 * Starts the sidecar with planFor(exclude) through start(plan). When `serve`
 * exits 2 before its announcement with adapters configured, it starts again
 * without one adapter at a time (rows with an option first, since main
 * already checks paths and only the engine validates the model), then
 * without any. Resolves { plan, invalid } naming the dropped rows. At most
 * one start per configured row plus two; any other failure rejects.
 */
async function startWithFallback(planFor, start) {
  const first = planFor(new Set())
  try {
    await start(first)
    return { plan: first, invalid: [] }
  } catch (err) {
    if (!isUsageExit(err) || first.configured.length === 0) throw err
  }
  const candidates = [...first.configured.filter((r) => r.hasOption), ...first.configured.filter((r) => !r.hasOption)]
  for (const row of candidates) {
    const plan = planFor(new Set([row.id]))
    try {
      await start(plan)
      return { plan, invalid: [row.id] }
    } catch (err) {
      if (!isUsageExit(err)) throw err
    }
  }
  const all = first.configured.map((r) => r.id)
  const plan = planFor(new Set(all))
  await start(plan)
  return { plan, invalid: all }
}

/**
 * Whether the running sidecar has an active run: 'none', 'active', or
 * 'unknown' when it does not answer. A sidecar that is not running has none.
 */
async function activeRuns(request, running) {
  if (!running()) return 'none'
  try {
    const response = await request('GET', '/runs')
    const runs = response && response.status === 200 && response.body ? response.body.runs : undefined
    if (!Array.isArray(runs)) return 'unknown'
    return runs.some((r) => r && r.status === 'running') ? 'active' : 'none'
  } catch {
    return 'unknown'
  }
}

/**
 * The restart action (ADR-0060 decision 6) and the run starts it must not race.
 * A restart is refused while a run is active, the answer is unknown, or a
 * `POST /runs` sent through startRun has not been answered yet, so nothing is
 * cancelled implicitly; one restart at a time. While a restart is pending,
 * startRun refuses new starts without sending them. Both checks run
 * synchronously on main's own state before any await, so no start can slip in
 * between the active-runs check and the stop.
 * deps.activeRuns() and deps.restart() are main's.
 */
function createRestartGate(deps) {
  let busy = false
  let booting = false
  let starting = 0
  async function requestRestart() {
    if (busy || booting) return { ok: false, reason: 'busy' }
    if (starting > 0) return { ok: false, reason: 'runs_active' }
    busy = true
    try {
      const state = await deps.activeRuns()
      if (state !== 'none') return { ok: false, reason: state === 'active' ? 'runs_active' : 'unknown' }
      await deps.restart()
      return { ok: true }
    } catch {
      return { ok: false, reason: 'failed' }
    } finally {
      busy = false
    }
  }
  /** Sends one run start through send(), or answers 409 `engine_restarting` while a restart is pending. */
  async function startRun(send) {
    if (busy) return { status: 409, body: { error: { code: 'engine_restarting', message: 'the engine is restarting to apply settings; start the run again when it is back' } } }
    starting++
    try {
      return await send()
    } finally {
      starting--
    }
  }
  /** Runs the app's first engine start: a restart asked for meanwhile is refused, so there is never a second engine. */
  async function firstStart(run) {
    booting = true
    try {
      return await run()
    } finally {
      booting = false
    }
  }
  return { requestRestart, startRun, firstStart }
}

module.exports = { agentEnvNames, sidecarPlan, startWithFallback, activeRuns, createRestartGate, USAGE_EXIT }
