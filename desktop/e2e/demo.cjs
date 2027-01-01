'use strict'
// End-to-end check of the real Electron app against the real Go sidecar.
//   xvfb-run -a node e2e/demo.cjs [screenshot-dir]
// Requires `make build` (bin/tarmind, bin/tarmind.exe on Windows) and `npm run build` (dist/).
const { _electron } = require('playwright')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { binaryName } = require('../electron/sidecar.cjs')

const root = path.resolve(__dirname, '..', '..')
const shots = process.argv[2]
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'ap-e2e-'))
const engine = path.join(root, 'bin', binaryName(process.platform))
const env = { ...process.env, TARMIND_BIN: engine, TARMIND_STORE_DIR: path.join(work, 'runs') }
delete env.NODE_OPTIONS
// F2.14a (ADR-0080): the app asks $SHELL for agent keys it lacks. Without SHELL it reads none, so no
// step runs the developer's own login shell or picks up a key from their startup files; loginShellKeys
// sets a fake one for its own launches.
delete env.SHELL
const win = process.platform === 'win32'
const q = JSON.stringify
// The demo graph and the editor round trip run POSIX tools by absolute path. Windows has none,
// so there the same graph structure runs the node binary that runs this script instead.
const nodeBin = q(process.execPath)
const nodeCmd = (script) => `command: ${nodeBin}\n      args: ["-e", ${q(script)}]`
const shellConfig = win ? `{command: ${nodeBin}, args: ["-e", ${q("process.stdout.write('hello\\n')")}]}` : '{command: /usr/bin/printf, args: ["hello\\n"]}'
function demoGraph() {
  const file = path.join(root, '.agents', 'graphs', 'demo-vertical.yaml')
  if (!win) return file
  const swap = (text, pattern, script) => {
    assert.match(text, pattern, 'the demo graph changed: update the Windows variant in demo.cjs')
    return text.replace(pattern, nodeCmd(script))
  }
  let text = fs.readFileSync(file, 'utf8')
  text = swap(text, /command: \/usr\/bin\/printf\n\s+args: \["fast branch done"\]/, "process.stdout.write('fast branch done')")
  text = swap(text, /command: \/bin\/sh\n\s+args:\n\s+- -c\n\s+- '.*'/, "console.log(JSON.stringify({ready: process.env.TARMIND_ATTEMPT !== '1'}))")
  text = swap(text, /command: \/usr\/bin\/printf\n\s+args: \["applied\\n"\]/, "console.log('applied')")
  const out = path.join(work, 'demo-vertical.yaml')
  fs.writeFileSync(out, text)
  return out
}
const graph = demoGraph()

// #379: a wait that never answers fails with the name of its step instead of hanging the job.
// Playwright's page waits time out by default (30 s); a main-process evaluate and app.close() do not.
const mainEvaluateMs = 10000
const closeMs = 30000
// Sync child processes block the event loop, so the watchdog cannot fire during one: bound them too.
const syncBound = { timeout: 60000, killSignal: 'SIGKILL' }
let lastStep = 'start'
let liveApp // the most recently launched app: the one the watchdog kills
const stepReached = (step) => { lastStep = step }
// Callers that start a new step call stepReached() first; a bounded call inside a step names it without replacing it.
async function bounded(step, promise, ms) {
  let timer
  const expiry = new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(`${step}: no answer within ${ms} ms`)), ms) })
  try {
    return await Promise.race([promise, expiry])
  } finally {
    clearTimeout(timer)
  }
}
// A main-process evaluate bounded and named after the current step and what it does there.
const inMain = (app, what, fn, arg) => bounded(`${lastStep}: ${what}`, app.evaluate(fn, arg), mainEvaluateMs)
const clipboardText = (app, step) => (stepReached(step), bounded(step, app.evaluate(({ clipboard }) => clipboard.readText()), mainEvaluateMs))
// SIGKILL to the launched Electron process and every descendant (the sidecar and anything it started).
function killTree(app) {
  const pid = app.process()?.pid
  if (!pid) return
  const run = require('node:child_process').spawnSync
  if (win) return void run('taskkill', ['/PID', String(pid), '/T', '/F'], syncBound)
  const rows = (run('ps', ['-e', '-o', 'pid=,ppid='], { encoding: 'utf8', ...syncBound }).stdout ?? '').split('\n')
  const children = new Map()
  for (const [child, parent] of rows.map((l) => l.trim().split(/\s+/).map(Number)).filter(([c, p]) => c > 0 && p >= 0)) {
    children.set(parent, [...(children.get(parent) ?? []), child])
  }
  const tree = [pid]
  for (let i = 0; i < tree.length; i++) tree.push(...(children.get(tree[i]) ?? []).filter((c) => !tree.includes(c)))
  for (const p of tree) {
    try {
      process.kill(p, 'SIGKILL')
    } catch {} // already gone
  }
}
// app.close() with a bound: on expiry the Electron process tree is killed, so later steps and cleanup do not hang.
async function closeApp(app, step) {
  stepReached(step)
  let proc
  try {
    try {
      proc = app.process()
    } catch {
      return // closed by an earlier call
    }
    await bounded(step, app.close(), closeMs)
    // A second app on one user-data directory exits at once (#507): the next launch needs this one gone.
    await until(`${step}: the app process to exit`, () => proc.exitCode !== null || proc.signalCode !== null)
  } catch (err) {
    // app.process() throws once Playwright has closed the app: kill by the process kept above.
    killTree(proc ? { process: () => proc } : app)
    throw err
  }
}
// The whole script: about 1-1.5 min in the CI desktop job (December 2026), so 10 min means a hang.
const watchdogMs = 10 * 60 * 1000
const watchdog = setTimeout(() => {
  console.error(`desktop e2e: watchdog: not finished after ${watchdogMs / 60000} min; last step reached: ${lastStep}`)
  if (liveApp) killTree(liveApp)
  fs.rmSync(work, { recursive: true, force: true })
  process.exit(1)
}, watchdogMs)

// roadmap: REL1-AC6
// REL1 requirement 8 (#389): every launch writes a Chromium net-log, which records the browser
// process's own requests too (the spellchecker's dictionary download was one); a renderer
// request hook does not see those. Engine calls from main use Node's fetch and are not in it.
// Read after the last app is closed; a line cut off by a killed app is skipped, but every launch
// must have left a log with events, so a missing or empty log fails instead of passing.
let netLogs = 0
const loopback = new Set(['127.0.0.1', 'localhost', '[::1]'])
// The hosts an event names: a url names a request; a host (a bare name or a scheme://name) a
// lookup or a connection; an address (ip:port or [ipv6]:port) a socket's remote end. A value
// that does not parse is returned as it is, so it fails the check instead of being skipped.
function netLogHosts(params) {
  const host = typeof params?.host === 'string' && (params.host.includes('://') ? params.host : `http://${params.host}`)
  const endpoints = [params?.address, params?.remote_address, ...(Array.isArray(params?.address_list) ? params.address_list : [])]
  const urls = [params?.url, host, ...endpoints.filter((e) => typeof e === 'string').map((e) => `http://${e}`)]
  return urls
    .filter((u) => typeof u === 'string')
    .map((u) => [u, URL.parse(u)])
    .filter(([, url]) => !url || /^(https?|wss?):$/.test(url.protocol))
    .map(([u, url]) => url?.hostname ?? u)
}
async function noOutboundRequests(app) {
  await closeApp(app, 'no outbound request: close the app')
  const outside = new Set()
  for (let launched = 0; launched < netLogs; launched++) {
    let events = 0
    for (const line of fs.readFileSync(path.join(work, `net-log-${launched}.json`), 'utf8').split('\n')) {
      let params
      try {
        params = JSON.parse(line.replace(/,$/, '')).params
      } catch {
        continue // the constants header, the list brackets or a cut-off line
      }
      events++
      for (const hostname of netLogHosts(params)) if (!loopback.has(hostname)) outside.add(hostname)
    }
    assert.ok(events > 0, `launch ${launched} wrote net-log events`)
  }
  assert.deepEqual([...outside], [], 'the app made a network request outside loopback on its own (REL1 requirement 8)')
}

async function launch() {
  const app = await _electron.launch({
    executablePath: require('electron'),
    args: [path.resolve(__dirname, '..'), '--no-sandbox', '--lang=en-US', `--user-data-dir=${path.join(work, 'user')}`, `--log-net-log=${path.join(work, `net-log-${netLogs++}.json`)}`],
    env,
  })
  liveApp = app
  const page = await app.firstWindow()
  // The renderer may load only its own bundle: record anything else.
  page.external = []
  page.on('request', (r) => { if (!/^(file|data|blob):/.test(r.url())) page.external.push(r.url()) })
  await page.setViewportSize({ width: 1440, height: 900 })
  // Under xvfb without a window manager nothing focuses the window, and key events
  // are dropped until it has focus: wait for the UI, focus the window, then wait for proof.
  await page.waitForSelector('.skip-link', { state: 'attached' })
  await bounded(`${lastStep}: launch, focus the window`, app.evaluate(({ BrowserWindow }) => {
    const win = BrowserWindow.getAllWindows()[0]
    win.show()
    win.focus()
    win.webContents.focus()
  }), mainEvaluateMs)
  await page.bringToFront()
  await page.waitForFunction(() => document.hasFocus(), null, { timeout: 15000 })
  return { app, page }
}
// The engine processes started by this app: tarmind descendants of the launched Electron process.
function sidecarPid(app) {
  const root = app.process().pid
  const run = require('node:child_process').execFileSync
  const table = win
    ? run('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', 'Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.ParentProcessId) $($_.Name)" }'], { encoding: 'utf8', ...syncBound })
    : run('ps', ['-e', '-o', 'pid=,ppid=,comm='], { encoding: 'utf8', ...syncBound })
  const rows = table.split(/\r?\n/).map((l) => l.trim().split(/\s+/)).filter((f) => /^\d+$/.test(f[0]))
  // macOS ps can report the full executable path, including spaces, in comm.
  const procs = new Map(rows.map(([pid, ppid, ...command]) => [Number(pid), { ppid: Number(ppid), name: path.basename(command.join(' ')) }]))
  const below = (pid) => {
    for (let p = procs.get(pid)?.ppid, hops = 0; p && hops < 64; p = procs.get(p)?.ppid, hops++) if (p === root) return true
    return false
  }
  const pids = [...procs].filter(([pid, p]) => /^tarmind(\.exe)?$/.test(p.name) && below(pid)).map(([pid]) => pid)
  assert.equal(pids.length, 1, `expected exactly one sidecar below the app, found ${JSON.stringify(pids)}`)
  return pids[0]
}
// Pointer drags start only once the element has stopped moving (fit-view and layout animate in a real window).
async function settledBox(page, selector) {
  const handle = await page.locator(selector).elementHandle()
  await page.waitForFunction(
    (el) => new Promise((resolve) => {
      const at = () => JSON.stringify(el.getBoundingClientRect())
      const before = at()
      requestAnimationFrame(() => requestAnimationFrame(() => resolve(at() === before)))
    }),
    handle,
  )
  return handle.boundingBox()
}
const shot = async (page, name) => shots && (fs.mkdirSync(shots, { recursive: true }), page.screenshot({ path: path.join(shots, name + '.png') }))
// F2.5g: node status is read from the run inspector's timeline ("What happened").
const status = (page, id) => page.locator(`[data-testid="ri-step-${id}"]`).getAttribute('data-status')
const waitStatus = (page, id, want) =>
  page.waitForFunction(([i, w]) => document.querySelector(`[data-testid="ri-step-${i}"]`)?.getAttribute('data-status') === w, [id, want], { timeout: 15000 })
const runStatus = (page) => page.getAttribute('[data-testid="run-status"]', 'data-run-status')
const waitRunStatus = (page, want, timeout = 15000) =>
  page.waitForFunction((w) => document.querySelector('[data-testid="run-status"]')?.getAttribute('data-run-status') === w, want, { timeout })
// Save and run shows the permissions of the saved file (F3.9c); the run starts from that panel. Waits for the panel of this file.
const startFromPanel = async (page, file) => {
  await page.waitForFunction((name) => document.querySelector('#run-panel-title')?.textContent === `Run ${name}`, path.basename(file), { timeout: 15000 })
  await page.waitForSelector('[data-testid="run-panel"] [data-testid="permissions-summary"]', { timeout: 15000 })
  await page.click('[data-testid="run-panel-start"]')
}
const openStep = (page, id) => page.click(`[data-testid="ri-step-${id}"] > button`)
const openAttempt = (page, id, n) => page.click(`[data-testid="ri-step-${id}"] [data-testid="ri-attempt-${n}"]`)

// The native dialog is replaced in the main process, from this test process only: a renderer cannot reach it.
const stubOpenDialog = (app, file) => bounded(`${lastStep}: open dialog stub`, app.evaluate(({ dialog }, f) => { dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [f] }) }, file), mainEvaluateMs)

async function startDemo(app, page) {
  await stubOpenDialog(app, graph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  // F2.5e: the preflight headline is always shown; choosing the graph checks it.
  await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run', null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await page.waitForSelector('[data-testid="ri-timeline"]')
}

// The fake Claude Code CLI of the cancel step: the probe answers of cmd/tarmind's fakeClaudeHelp,
// then a TERM-ignoring tree whose grandchild publishes its PID atomically.
const fakeClaudeHelp = '--print --output-format --verbose --input-format --json-schema --no-session-persistence --permission-mode --permission-prompts --tools --strict-mcp-config --disable-slash-commands --bare --setting-sources'
const stubbornClaude = (pidFile) => `#!/bin/sh
case "$*" in
 *--version*) echo '2.1.332 (Claude Code)'; exit;;
 *--help*) echo '${fakeClaudeHelp}'; exit;;
esac
trap '' TERM
/bin/sh -c 'trap "" TERM; echo $$ >"$1.tmp" && /bin/mv "$1.tmp" "$1"; while :; do /bin/sleep 1; done' grandchild ${q(pidFile)} &
wait
`
// Alive only when kill(pid, 0) succeeds and ps shows a state other than zombie: an orphan the
// container's init has not reaped yet is dead (internal/testenv ProcessAlive, #274).
const alive = (pid) => {
  try {
    process.kill(pid, 0)
  } catch (err) {
    if (err.code !== 'EPERM') return false
  }
  const ps = require('node:child_process').spawnSync('ps', ['-o', 'stat=', '-p', String(pid)], { encoding: 'utf8', ...syncBound })
  const state = ps.stdout.trim()
  return state !== '' && !state.startsWith('Z')
}
async function until(what, check, timeout = 20000) {
  for (const end = Date.now() + timeout; Date.now() < end; await new Promise((r) => setTimeout(r, 100))) if (check()) return
  throw new Error(`timed out waiting for ${what}`)
}

// Configure the fake CLI in Settings, register a repository, start an Agent graph through the
// New run summary, then Stop run… in the run inspector (F2.14 requirement 14, ADR-0079).
async function cancelAgentRun(app, page, graphDir) {
  stepReached('agent cancel')
  const run = require('node:child_process').execFileSync
  const repo = fs.realpathSync(fs.mkdtempSync(path.join(work, 'repo-')))
  run('git', ['init', '-q'], { cwd: repo })
  run('git', ['-c', 'user.name=e2e', '-c', 'user.email=e2e@example.invalid', 'commit', '--allow-empty', '-qm', 'base'], { cwd: repo })
  const pidFile = path.join(work, 'agent-grandchild.pid')
  const fake = path.join(work, 'claude')
  fs.writeFileSync(fake, stubbornClaude(pidFile), { mode: 0o700 })
  await stubOpenDialog(app, fake)
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-agents"]')
  await page.click('[data-testid="agent-choose-claude"]')
  await page.waitForSelector('[data-testid="agents-restart-applied"]', { timeout: 20000 })
  await page.waitForSelector('[data-testid="agent-claude"][data-status="available"]', { timeout: 20000 })
  await stubOpenDialog(app, repo)
  await page.click('[data-testid="settings-nav-repositories"]')
  await page.click('[data-testid="repositories-add"]')
  await page.waitForSelector('[data-testid="repository-status"][data-status="ready"]', { timeout: 20000 })
  const agentGraph = path.join(graphDir, 'agent-cancel.yaml')
  fs.writeFileSync(agentGraph, `schema_version: 0\nid: agent-cancel\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: claude\n      workspace: ${q(repo)}\n      task: wait until cancelled\n    outputs:\n      summary: {type: string}\nedges: []\noutputs:\n  summary: {from: work.outputs.summary}\n`)
  await stubOpenDialog(app, agentGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  // Ready with warnings: the shared-workspace and Codex notes do not block an Agent graph.
  await page.waitForFunction(() => /^Ready/.test(document.querySelector('[data-testid="preflight-status"]')?.textContent ?? ''), null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await page.waitForSelector('[data-testid="summary-start"]:not([disabled])', { timeout: 20000 })
  await page.click('[data-testid="summary-start"]')
  await page.waitForSelector('[data-testid="ri-timeline"]', { timeout: 20000 })
  await waitStatus(page, 'work', 'running')
  await until('the agent grandchild', () => fs.existsSync(pidFile))
  const grandchild = Number(fs.readFileSync(pidFile, 'utf8').trim())
  assert.equal(alive(grandchild), true)
  // Stop run… asks first; the request is pending until the engine's events end the run.
  await page.click('[data-testid="run-stop"]')
  await page.click('[data-testid="run-stop-confirm"]')
  await page.waitForSelector('[data-testid="run-cancel"][data-state="pending"]')
  assert.equal(await runStatus(page), 'running', 'a 202 is a request, not a cancelled run')
  await shot(page, '6b-cancel-pending')
  await waitRunStatus(page, 'cancelled', 30000)
  assert.equal(await page.textContent('[data-testid="ri-why-code"]'), 'user_cancel')
  assert.equal(await status(page, 'work'), 'cancelled')
  assert.equal(await page.locator('[data-testid="run-cancel"]').count(), 0)
  assert.equal(alive(grandchild), false, 'the TERM-ignoring grandchild survived the cancel')
  await shot(page, '6c-cancelled')
  // The stored log: one cancel_requested{run, user_cancel, api}, before process_terminated and the run's end.
  const runId = (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.find((r) => r.graph_id === 'agent-cancel').run_id
  const stored = fs.readFileSync(path.join(env.TARMIND_STORE_DIR, runId, 'events.jsonl'), 'utf8').trim().split('\n').map((l) => JSON.parse(l))
  const cancels = stored.filter((e) => e.type === 'cancel_requested')
  assert.deepEqual(cancels.map((e) => e.payload), [{ scope: 'run', reason: 'user_cancel', source: 'api' }])
  const at = (type) => stored.findIndex((e) => e.type === type)
  assert.ok(at('cancel_requested') < at('process_terminated') && at('process_terminated') < at('run_finished'))
  assert.deepEqual([stored[at('run_finished')].payload.status, stored[at('run_finished')].payload.reason], ['cancelled', 'user_cancel'])
  // A repeat is a 409 with the recorded outcome; a body never leaves main.
  const again = await page.evaluate((id) => window.tarmind.request('POST', `/runs/${id}/cancel`), runId)
  assert.deepEqual([again.status, again.body.error.code, again.body.run.status, again.body.run.reason], [409, 'run_finished', 'cancelled', 'user_cancel'])
  const withBody = await page.evaluate((id) => window.tarmind.request('POST', `/runs/${id}/cancel`, {}), runId)
  assert.deepEqual([withBody.status, withBody.body.error.message], [400, 'body not allowed'])
}

// F2.14 (#370): a cooperative fake Claude Code CLI from Settings to a restart. It answers the probes
// like fakeClaudeHelp, then prints the stream-json records of cmd/tarmind's claudeFixture and
// edits actual.txt, so the node succeeds. It holds the result until the test releases it, so its
// progress can be seen while it runs. No provider, no network.
async function agentRunToSuccess(app, page, graphDir) {
  stepReached('agent run')
  const run = require('node:child_process').execFileSync
  const repo = fs.realpathSync(fs.mkdtempSync(path.join(work, 'repo-')))
  run('git', ['init', '-q'], { cwd: repo })
  run('git', ['-c', 'user.name=e2e', '-c', 'user.email=e2e@example.invalid', 'commit', '--allow-empty', '-qm', 'base'], { cwd: repo })
  const release = path.join(work, 'agent-release')
  const seenKey = path.join(work, 'agent-seen-key')
  const pids = path.join(work, 'agent-pids')
  const fake = path.join(work, 'claude-e2e')
  fs.writeFileSync(fake, `#!/bin/sh
case "$*" in
 *--version*) echo '2.1.400 (Claude Code)'; exit;;
 *--help*) echo '${fakeClaudeHelp}'; exit;;
esac
cat >/dev/null
printf '%s %s' "$PPID" "$$" >${q(pids)}
printf '%s' "$ANTHROPIC_API_KEY" >${q(seenKey)}.tmp && /bin/mv ${q(seenKey)}.tmp ${q(seenKey)}
printf '%s\\n' '{"type":"system","subtype":"init"}'
while [ ! -e ${q(release)} ]; do /bin/sleep 0.1; done
printf edited >actual.txt
printf '%s\\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"done","artifacts":[]}}'
`, { mode: 0o700 })
  const agentsFile = path.join(work, 'user', 'agents.json')
  const savedClaude = () => JSON.parse(fs.readFileSync(agentsFile, 'utf8')).adapters.claude
  const claudeRow = '[data-testid="agent-claude"]'
  const rowFollows = (file, status) =>
    page.waitForFunction(([f, s]) => document.querySelector('[data-testid="agent-file-claude"]')?.textContent === f && document.querySelector('[data-testid="agent-claude"]')?.getAttribute('data-status') === s, [file, status], { timeout: 20000 })
  // roadmap: F2.14-AC4
  // The marker is only in the app's environment, under a catalogue name of the configured adapter:
  // main keeps it, passes it as --redact-env, and the graph's Agent node names it in environment_refs.
  const marker = `ap-e2e-marker-${process.pid}-${Date.now()}`
  const priorKey = env.ANTHROPIC_API_KEY
  env.ANTHROPIC_API_KEY = marker
  await closeApp(app, 'agent run: restart with the redaction marker')
  ;({ app, page } = await launch())
  await page.waitForSelector('[data-testid="inbox"]')
  const read = []
  const request = async (method, route) => {
    const answer = await page.evaluate(([m, r]) => window.tarmind.request(m, r), [method, route])
    read.push(JSON.stringify(answer))
    return answer
  }
  const dom = []
  const keepDom = async () => dom.push(await page.content(), await page.evaluate(() => document.body.innerText))

  // roadmap: F2.14-AC1
  // Change, clear and choose again: the row follows each change after its sidecar restart, and
  // agents.json holds the chosen absolute path. The dialog is main's; no path crosses the bridge.
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-agents"]')
  await rowFollows('claude', 'available')
  assert.deepEqual(await page.$$eval('[data-testid="agent-env-claude"] li', (ls) => ls.map((l) => [l.textContent.includes('ANTHROPIC_API_KEY'), l.dataset.set])).then((ls) => ls.filter(([named]) => named)), [[true, 'true']])
  await keepDom()
  await stubOpenDialog(app, fake)
  await page.click('[data-testid="agent-choose-claude"]')
  await page.waitForSelector('[data-testid="agents-restart-applied"]', { timeout: 20000 })
  await rowFollows('claude-e2e', 'available')
  await page.waitForFunction(() => /2\.1\.400/.test(document.querySelector('[data-testid="agent-claude"] .st-agent-head')?.textContent ?? ''), null, { timeout: 20000 })
  assert.deepEqual(savedClaude(), { path: fake })
  await page.click('[data-testid="agent-clear-claude"]')
  await page.waitForSelector('[data-testid="agents-restart-applied"]', { timeout: 20000 })
  await page.waitForSelector(`${claudeRow}[data-status="not_configured"]`, { timeout: 20000 })
  assert.equal(await page.locator('[data-testid="agent-clear-claude"]').count(), 0)
  assert.equal(JSON.parse(fs.readFileSync(agentsFile, 'utf8')).adapters.claude, undefined)
  await page.click('[data-testid="agent-choose-claude"]')
  await page.waitForSelector('[data-testid="agents-restart-applied"]', { timeout: 20000 })
  await rowFollows('claude-e2e', 'available')
  assert.deepEqual(savedClaude(), { path: fake })
  await keepDom()

  // roadmap: F2.14-AC8
  // Register a repository, start through the New run summary and Start, watch the node's progress.
  await stubOpenDialog(app, repo)
  await page.click('[data-testid="settings-nav-repositories"]')
  await page.click('[data-testid="repositories-add"]')
  await page.waitForFunction((base) => [...document.querySelectorAll('[data-testid^="repository-"]')].some((r) => r.textContent.includes(base) && r.querySelector('[data-testid="repository-status"][data-status="ready"]')), path.basename(repo), { timeout: 20000 })
  const agentGraph = path.join(graphDir, 'agent-run.yaml')
  fs.writeFileSync(agentGraph, `schema_version: 0\nid: agent-e2e-run\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: claude\n      workspace: ${q(repo)}\n      task: edit actual.txt\n      environment_refs: [ANTHROPIC_API_KEY]\n    outputs:\n      summary: {type: string, required: true}\n  probe:\n    type: shell\n    config:\n      command: /bin/sh\n      args: ["-c", "printf '%s' \\"\${ANTHROPIC_API_KEY:-absent}\\""]\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs:\n  summary: {from: work.outputs.summary}\n`)
  await stubOpenDialog(app, agentGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForFunction(() => /^Ready/.test(document.querySelector('[data-testid="preflight-status"]')?.textContent ?? ''), null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await page.waitForSelector('[data-testid="summary-start"]:not([disabled])', { timeout: 20000 })
  await keepDom()
  await page.click('[data-testid="summary-start"]')
  await page.waitForSelector('[data-testid="ri-timeline"]', { timeout: 20000 })
  await waitStatus(page, 'work', 'running')
  await openStep(page, 'work')
  await page.click('[data-testid="tab-activity"]')
  await page.waitForFunction(() => [...document.querySelectorAll('[data-testid="activity-item"][data-kind="status"]')].some((i) => i.textContent.includes('session_started')), null, { timeout: 20000 })
  assert.equal(await status(page, 'work'), 'running', 'progress is seen while the agent runs')
  await keepDom()
  await shot(page, '6d-agent-progress')
  // roadmap: F2.14-AC4
  // The key reached the Agent node's process, and the Shell node that does not name it never saw it.
  await until('the agent process', () => fs.existsSync(seenKey))
  assert.equal(fs.readFileSync(seenKey, 'utf8'), marker, 'the Agent node received the key it names')
  fs.writeFileSync(release, '')
  await waitRunStatus(page, 'succeeded', 30000)
  const runId = (await request('GET', '/runs')).body.runs.filter((r) => r.graph_id === 'agent-e2e-run').map((r) => r.run_id)
  assert.equal(runId.length, 1)
  const stored = () => fs.readFileSync(path.join(env.TARMIND_STORE_DIR, runId[0], 'events.jsonl'), 'utf8').trim().split('\n').map((l) => JSON.parse(l))
  const evidence = stored().filter((e) => e.type === 'node_evidence').map((e) => e.payload)
  assert.equal(evidence.length, 1)
  assert.deepEqual([evidence[0].adapter_id, evidence[0].adapter_version, evidence[0].changed_files.map((f) => f.path)], ['claude', '2.1.400', ['actual.txt']])
  await openStep(page, 'probe')
  await page.click('[data-testid="tab-log"]')
  assert.equal(await page.textContent('[data-testid="node-log"]'), 'absent', 'a Shell node that does not name the key has none')
  // roadmap: F2.14-AC8, F2.14-AC6
  // The evidence in the inspector, recorded as the view to compare after the app restart.
  const recordingFile = path.join(work, 'user', 'recording.json')
  const recording = fs.existsSync(recordingFile) && JSON.parse(fs.readFileSync(recordingFile, 'utf8')).enabled
  const shown = async () => {
    await page.click('[data-testid="nav-runs"]')
    const row = page.locator('[data-testid="run-row"]', { has: page.locator('[data-testid="run-open"]', { hasText: /^agent-e2e-run$/ }) })
    await row.waitFor({ timeout: 15000 })
    const listed = await row.textContent()
    await row.locator('[data-testid="run-open"]').click()
    await waitRunStatus(page, 'succeeded')
    await page.click('[data-testid="ri-overview"]')
    await page.waitForSelector('[data-testid="event-log"]')
    const trace = [await page.textContent('[data-testid="event-count"]'), await page.textContent('[data-testid="event-log"]')]
    // roadmap: F3.10a-AC3 (no adapter reports usage yet: the run figures are unknown and the step has no Usage section)
    assert.match(await page.textContent('[data-testid="run-summary"]'), /Input tokens\s*unknown[\s\S]*Output tokens\s*unknown/)
    await openStep(page, 'work')
    await page.waitForSelector('[data-testid="ri-values"], [data-testid="ri-values-none"]', { timeout: 15000 })
    assert.equal(await page.locator('[data-testid="ri-usage"]').count(), 0)
    const summary = await page.textContent('[data-testid="node-panel"]')
    await page.click('[data-testid="tab-activity"]')
    const activity = await page.textContent('[data-testid="activity"]')
    await page.click('[data-testid="tab-facts"]')
    const facts = [await page.textContent('[data-testid="fact-adapter"]'), await page.$$eval('[data-testid="observed-file"]', (fs) => fs.map((f) => f.textContent))]
    await keepDom()
    return { listed, trace, summary, activity, facts }
  }
  const before = await shown()
  assert.match(before.listed, /Succeeded/)
  assert.match(before.trace[1], /node_evidence/)
  assert.ok(before.summary.includes('actual.txt'), 'the changed file is in the node summary')
  if (recording) assert.ok(before.summary.includes('done'), "the Agent's recorded output is shown")
  assert.match(before.activity, /session_started/)
  assert.deepEqual(before.facts, ['claude 2.1.400', ['actual.txt']])
  await request('GET', `/runs/${runId[0]}`)
  await request('GET', '/approvals')
  await request('GET', '/capabilities')
  await shot(page, '6e-agent-evidence')

  // roadmap: F2.14-AC4
  // The marker is in no stored file, no API answer read through the bridge, no file main wrote
  // (agents.json among them) and no text of the renderer. Electron main never forwards the
  // sidecar's stdout or stderr, so those are covered by the Go tests, not here.
  const filesUnder = (dir) => fs.readdirSync(dir, { withFileTypes: true }).flatMap((d) => (d.isDirectory() ? filesUnder(path.join(dir, d.name)) : d.isFile() ? [path.join(dir, d.name)] : []))
  const mainFiles = fs.readdirSync(path.join(work, 'user'), { withFileTypes: true }).filter((d) => d.isFile()).map((d) => path.join(work, 'user', d.name))
  assert.ok(mainFiles.includes(agentsFile))
  const scan = () => {
    for (const file of [...filesUnder(env.TARMIND_STORE_DIR), ...mainFiles]) assert.equal(fs.readFileSync(file).includes(marker), false, `the marker leaked into ${file}`)
    read.forEach((body, i) => assert.equal(body.includes(marker), false, `the marker leaked into API answer ${i}`))
    dom.forEach((text, i) => assert.equal(text.includes(marker), false, `the marker leaked into the renderer (${i})`))
  }
  scan()

  // roadmap: F2.14-AC1, F2.14-AC6
  // An app restart (no run is active, the same environment): the Agents row shows its Detect status read again from
  // GET /capabilities, and the run reads from the store exactly as it was shown before.
  await closeApp(app, 'agent run: restart, Detect read again')
  ;({ app, page } = await launch())
  await page.waitForSelector('[data-testid="inbox"]')
  const report = (await request('GET', '/capabilities')).body
  assert.deepEqual(report.tools.filter((t) => t.id === 'claude').map((t) => [t.status, t.version]), [['available', '2.1.400']], "GET /capabilities reports the fake's own Detect")
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-agents"]')
  await rowFollows('claude-e2e', 'available')
  await page.waitForFunction(() => /2\.1\.400/.test(document.querySelector('[data-testid="agent-claude"] .st-agent-head')?.textContent ?? ''), null, { timeout: 20000 })
  await keepDom()
  assert.deepEqual(await shown(), before, 'the run reads the same after the app restart')
  scan()
  // roadmap: F2.14-AC6
  // Owner decision 2026-12-21 (N2 = A): an app quit while an Agent run is active ends it either
  // cancelled with reason interrupt (serve finished within main's bound) or with no run_finished,
  // which reads interrupted. After the restart the store and the inspector show one of the two.
  fs.rmSync(release)
  fs.rmSync(seenKey)
  await stubOpenDialog(app, agentGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForFunction(() => /^Ready/.test(document.querySelector('[data-testid="preflight-status"]')?.textContent ?? ''), null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await page.waitForSelector('[data-testid="summary-start"]:not([disabled])', { timeout: 20000 })
  await page.click('[data-testid="summary-start"]')
  await page.waitForSelector('[data-testid="ri-timeline"]', { timeout: 20000 })
  await waitStatus(page, 'work', 'running')
  await until('the second agent process', () => fs.existsSync(seenKey))
  const quitRun = (await request('GET', '/runs')).body.runs.filter((r) => r.graph_id === 'agent-e2e-run' && r.run_id !== runId[0]).map((r) => r.run_id)
  assert.equal(quitRun.length, 1)
  // The fake's parent is the sidecar: wait until the quit app's engine is gone, so the store is
  // final before it is read, then release a fake that outlived it and wait until that is gone too.
  const [engine, agent] = fs.readFileSync(pids, 'utf8').split(' ').map(Number)
  assert.equal(engine, sidecarPid(app), "the fake's parent is the app's sidecar")
  if (priorKey === undefined) delete env.ANTHROPIC_API_KEY
  else env.ANTHROPIC_API_KEY = priorKey
  await closeApp(app, 'agent run: quit while the agent runs')
  await until('the engine of the quit app to exit', () => !alive(engine))
  fs.writeFileSync(release, '')
  await until('the agent of the quit run to exit', () => !alive(agent))
  ;({ app, page } = await launch())
  await page.waitForSelector('[data-testid="inbox"]')
  const quitEvents = fs.readFileSync(path.join(env.TARMIND_STORE_DIR, quitRun[0], 'events.jsonl'), 'utf8').trim().split('\n').map((l) => JSON.parse(l))
  const quitEnd = quitEvents.filter((e) => e.type === 'run_finished').map((e) => [e.payload.status, e.payload.reason])
  assert.ok(quitEnd.length === 0 || (quitEnd.length === 1 && quitEnd[0][0] === 'cancelled' && quitEnd[0][1] === 'interrupt'), `the quit run ended ${JSON.stringify(quitEnd)}`)
  const quitStatus = quitEnd.length === 0 ? 'interrupted' : 'cancelled'
  assert.equal((await request('GET', '/runs')).body.runs.find((r) => r.run_id === quitRun[0]).status, quitStatus)
  await page.click('[data-testid="nav-runs"]')
  await page.locator('[data-testid="run-row"]', { hasText: quitRun[0].slice(0, 8) }).locator('[data-testid="run-open"]').click()
  await waitRunStatus(page, quitStatus)
  if (quitStatus === 'cancelled') assert.equal(await page.textContent('[data-testid="ri-why-code"]'), 'interrupt')
  await keepDom()
  scan()
  // Restore the cancel step's program for the steps after this one.
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-agents"]')
  await stubOpenDialog(app, path.join(work, 'claude'))
  await page.click('[data-testid="agent-choose-claude"]')
  await page.waitForSelector('[data-testid="agents-restart-applied"]', { timeout: 20000 })
  await rowFollows('claude', 'available')
  return { app, page }
}

// F2.1 requirement 18: unsaved edits survive close, quit and reload. main's native
// question is stubbed: it answers `leaveAnswer` and records what it asked.
const CANCEL = 0
const DISCARD = 1
const SAVE = 2
// A busy page with no debugger attached (e2e/busy-page.cjs): Chromium gives up on
// its `beforeunload` after about half a second, which Playwright's debugger hides.
function busyPage(file, original) {
  const out = path.join(work, 'busy-page.json')
  const run = (leave, answer, busyMs, extra) => {
    stepReached(`unsaved on leave: busy page ${busyMs} ms, ${leave}, answer ${answer}`)
    fs.writeFileSync(file, extra?.graph ?? original)
    fs.rmSync(out, { force: true })
    const args = ['-r', path.join(__dirname, 'busy-page.cjs'), path.resolve(__dirname, '..'), '--no-sandbox', '--lang=en-US', `--user-data-dir=${path.join(work, 'user')}`]
    const app = require('node:child_process').spawnSync(require('electron'), args, { env: { ...env, AP_SCENARIO: q({ file, out, leave, answer, busyMs, ...extra }) }, encoding: 'utf8', ...syncBound })
    const cause = app.error ? app.error.message : app.signal ? `killed by ${app.signal}` : app.status ? `exit code ${app.status}` : ''
    assert.ok(fs.existsSync(out), `${lastStep}: the app wrote no result (${cause || 'exit code 0'}): ${(app.stderr || '').slice(-2000)}`)
    const result = JSON.parse(fs.readFileSync(out, 'utf8'))
    assert.equal(result.error, undefined, lastStep)
    assert.equal(cause, '', `${lastStep}: ${(app.stderr || '').slice(-2000)}`)
    assert.equal(result.asked.length, 1, `${lastStep}: ${q(result)}`)
    return { ...result, file: fs.readFileSync(file, 'utf8') }
  }
  for (const [leave, busyMs] of [['close', 700], ['quit', 2000], ['reload', 700], ['reload', 2000]]) {
    const r = run(leave, CANCEL, busyMs)
    assert.ok(r.text.includes('# typed') && !r.pageReplaced, `${lastStep}: Cancel kept the text: ${q(r)}`)
    // A close or quit is asked about at once, not after the page is free again.
    if (leave !== 'reload') assert.ok(r.asked[0].afterMs < 500, `${lastStep}: asked after ${r.asked[0].afterMs} ms`)
  }
  for (const leave of ['close', 'reload']) {
    const r = run(leave, SAVE, 700)
    assert.ok(r.file.includes('# typed'), `${lastStep}: the edit is in the file`)
    assert.equal(leave === 'close' ? r.exited : r.pageReplaced, true, lastStep)
  }
  // One key press in a large clean graph, then a close while the page is still
  // rendering it: the first moment an edit is unsaved (no busy loop here).
  const nodes = Array.from({ length: 600 }, (_, i) => `  n${i}:\n    type: shell\n    config:\n      command: /usr/bin/true\n`).join('')
  const large = `schema_version: 0\nid: large\ninputs: {}\nnodes:\n${nodes}edges: []\noutputs: {}\n`
  for (const delay of [{ afterReportMs: 1 }, { afterReportMs: 20 }, { afterKeyMs: 130 }]) {
    const r = run('close', CANCEL, 0, { ...delay, graph: large })
    assert.ok(!r.exited && r.text.length > 0, `${lastStep}, ${q(delay)}: the app closed without the edit's question`)
  }
  const discarded = run('reload', DISCARD, 2000)
  assert.equal(discarded.pageReplaced, true)
  assert.equal(discarded.file, original)
}

async function unsavedOnLeave(app, page, graphDir) {
  stepReached('unsaved on leave')
  const file = path.join(graphDir, 'unsaved.yaml')
  const original = 'schema_version: 0\nid: unsaved\ninputs: {}\nnodes:\n  build:\n    type: shell\n    config:\n      command: /usr/bin/true\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n'
  fs.writeFileSync(file, original)
  const mod = process.platform === 'darwin' ? 'Meta' : 'Control'
  const stubQuestion = () => inMain(app, 'leave question stub', ({ dialog }) => {
    globalThis.asked = []
    globalThis.leaveAnswer = 0
    dialog.showMessageBox = async (win, options) => {
      globalThis.asked.push(options.message)
      globalThis.askedOnScreen = win.isVisible() && !win.isMinimized()
      return { response: globalThis.leaveAnswer }
    }
  })
  const answerWith = (answer) => inMain(app, 'leave answer', (_e, a) => { globalThis.leaveAnswer = a }, answer)
  const asked = () => inMain(app, 'questions asked', () => globalThis.asked)
  const questions = async (count) => {
    for (const end = Date.now() + 10000; (await asked()).length < count; await new Promise((r) => setTimeout(r, 50))) {
      assert.ok(Date.now() < end, `${lastStep}: no question number ${count}`)
    }
    // A question too many would be on its way: give it the time one takes.
    await new Promise((r) => setTimeout(r, 300))
    assert.equal((await asked()).length, count, `${lastStep}: asked ${JSON.stringify(await asked())}`)
  }
  // Leaving is started from a timer, so the evaluate answers before the app is gone.
  // 'menu' is View > Reload of Electron's default menu (Ctrl/Cmd+R).
  const leave = (how) => inMain(app, `ask to ${how}`, ({ app: electron, BrowserWindow, Menu }, h) => {
    const [win] = BrowserWindow.getAllWindows()
    const reloadItem = () => Menu.getApplicationMenu().items.flatMap((i) => i.submenu?.items ?? []).find((i) => i.role === 'reload')
    const act = { close: () => win.close(), quit: () => electron.quit(), reload: () => win.webContents.reload(), menu: () => reloadItem().click(undefined, win, win.webContents) }
    setTimeout(act[h], 0)
  }, how)
  const openFile = async () => {
    await stubOpenDialog(app, file)
    await page.click('[data-testid="nav-editor"]')
    await page.click('[data-testid="editor-open"]')
    await page.click('[data-testid="view-split"]')
    await page.waitForSelector('[data-testid="yaml-content"]')
  }
  const typeMarker = async (text) => {
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+End`)
    await page.keyboard.type(text)
    await page.waitForFunction(() => /Unsaved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
  }
  const onScreen = () => page.locator('[data-testid="yaml-content"]').textContent()
  const relaunch = async () => {
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
    await stubQuestion()
  }
  // Runs `action` and waits for the app and its engine to be gone.
  const exits = async (what, action) => {
    stepReached(`unsaved on leave: ${what}`)
    const engine = sidecarPid(app)
    const gone = app.waitForEvent('close', { timeout: 15000 })
    gone.catch(() => {}) // if the action throws, its error is the one to report
    await action()
    await gone
    await until(`${what}: the engine to exit`, () => !alive(engine))
  }
  const stays = async (how, count) => {
    stepReached(`unsaved on leave: ${how}, Cancel`)
    const engine = sidecarPid(app)
    const before = await onScreen()
    await page.evaluate(() => (window.__samePage = true))
    await leave(how)
    await questions(count)
    assert.equal(await onScreen(), before, 'Cancel keeps the text')
    assert.equal(await page.evaluate(() => window.__samePage), true, 'Cancel keeps the page')
    assert.equal((await page.evaluate(() => window.tarmind.request('GET', '/runs'))).status, 200, 'Cancel keeps the engine answering')
    assert.equal(sidecarPid(app), engine)
    assert.equal(fs.readFileSync(file, 'utf8'), original)
  }

  await closeApp(app, 'unsaved on leave: restart')
  await relaunch()
  await openFile()
  await typeMarker('# typed\n')
  await stays('close', 1)
  // A hidden window is brought back before the question is attached to it.
  assert.equal(await inMain(app, 'hide the window', ({ BrowserWindow }) => {
    const [w] = BrowserWindow.getAllWindows()
    w.hide()
    return w.isVisible()
  }), false)
  await stays('quit', 2)
  assert.equal(await inMain(app, 'window shown for the question', () => globalThis.askedOnScreen), true, 'the question is on a window the person can see')
  await stays('reload', 3)
  await stays('menu', 4)
  assert.deepEqual(await asked(), ['Save your changes before closing?', 'Save your changes before closing?', 'Save your changes before reloading?', 'Save your changes before reloading?'])
  if (!win) {
    stepReached('unsaved on leave: SIGTERM, Cancel')
    process.kill(app.process().pid, 'SIGTERM')
    await questions(5)
    assert.equal((await page.evaluate(() => window.tarmind.request('GET', '/runs'))).status, 200)
  }

  // Reload, Discard: a new page, the file untouched, nothing left to ask about.
  stepReached('unsaved on leave: reload, Discard')
  await answerWith(DISCARD)
  await leave('reload')
  await page.waitForFunction(() => !window.__samePage && !!document.querySelector('[data-testid="inbox"]'))
  assert.equal(fs.readFileSync(file, 'utf8'), original)

  // Reload, Save.
  stepReached('unsaved on leave: reload, Save')
  await openFile()
  await typeMarker('# kept over reload\n')
  await answerWith(SAVE)
  await page.evaluate(() => (window.__samePage = true))
  await leave('reload')
  await page.waitForFunction(() => !window.__samePage && !!document.querySelector('[data-testid="inbox"]'))
  const afterReload = original + '# kept over reload\n'
  assert.equal(fs.readFileSync(file, 'utf8'), afterReload)

  // Save refused because the file changed on disk: the app stays, on the editor, with the banner.
  stepReached('unsaved on leave: close, Save refused')
  await openFile()
  await typeMarker('# mine\n')
  await page.click('[data-testid="nav-inbox"]')
  fs.writeFileSync(file, afterReload + '# theirs\n')
  await answerWith(SAVE)
  await leave('close')
  await page.waitForSelector('[data-testid="conflict-banner"]')
  assert.match(await onScreen(), /# mine/)
  assert.equal(fs.readFileSync(file, 'utf8'), afterReload + '# theirs\n', 'a refused save overwrites nothing')

  await answerWith(DISCARD)
  await exits('close, Discard', () => leave('close'))
  assert.equal(fs.readFileSync(file, 'utf8'), afterReload + '# theirs\n')

  // A clean document: no question (the stub would answer Cancel and the app would stay).
  fs.writeFileSync(file, original)
  await relaunch()
  await openFile()
  await exits('clean, close', () => leave('close'))

  await relaunch()
  await openFile()
  await typeMarker('# saved on close\n')
  await answerWith(SAVE)
  await exits('close, Save', () => leave('close'))
  assert.equal(fs.readFileSync(file, 'utf8'), original + '# saved on close\n')

  // Text still in an inspector field: it is committed, then saved.
  fs.writeFileSync(file, original)
  await relaunch()
  await openFile()
  await page.click('[data-testid="find-step"]')
  await page.click('[data-testid="list-node-build"]')
  await page.focus('[data-testid="field-shell.config.command"] input')
  await page.keyboard.press(`${mod}+a`)
  await page.keyboard.type('/usr/bin/printf')
  await answerWith(SAVE)
  await exits('uncommitted field, quit, Save', () => leave('quit'))
  assert.match(fs.readFileSync(file, 'utf8'), /command: \/usr\/bin\/printf/)

  // Text in a field that only its own button submits, and a name the engine refuses.
  fs.writeFileSync(file, original)
  await relaunch()
  await openFile()
  await page.click('[data-testid="find-step"]')
  await page.click('[data-testid="list-node-build"]')
  await page.fill('[data-testid="add-port-inputs-name"]', 'half')
  await stays('close', 1)
  stepReached('unsaved on leave: close, Save with a port name not added')
  await answerWith(SAVE)
  await leave('close')
  await questions(2)
  assert.equal(await page.textContent('[data-testid="editor-error"] span'), 'The file could not be saved: something you typed is not in the graph yet. Finish or clear that field.')
  assert.equal(await page.inputValue('[data-testid="add-port-inputs-name"]'), 'half')
  assert.equal(fs.readFileSync(file, 'utf8'), original)
  await page.fill('[data-testid="add-port-inputs-name"]', '')

  stepReached('unsaved on leave: a blank step name')
  await page.fill('[data-testid="inspector-rename-input"]', ' ')
  await page.press('[data-testid="inspector-rename-input"]', 'Tab')
  await page.waitForFunction(() => document.querySelector('[data-testid="inspector-rename-input"]')?.value === 'build' && !document.querySelector('[data-unsaved]'))
  await answerWith(CANCEL)

  // An engine that does not answer the save: the person is told and can choose again.
  if (!win) {
    stepReached('unsaved on leave: close, Save with a stopped engine')
    await typeMarker('# not answered\n')
    const engine = sidecarPid(app)
    await answerWith(SAVE)
    process.kill(engine, 'SIGSTOP')
    try {
      await leave('close')
      await questions(3)
      await answerWith(CANCEL)
      await questions(4)
      assert.equal((await asked())[3], 'Your changes are not saved yet.')
    } finally {
      process.kill(engine, 'SIGCONT')
    }
    await until('the save to land', () => fs.readFileSync(file, 'utf8').includes('# not answered'))
  }

  // A renderer that crashed closes without a question; one that hangs cannot
  // stop the question, or a clean window from closing.
  fs.writeFileSync(file, original)
  await closeApp(app, 'unsaved on leave: restart before the crash')
  await relaunch()
  await openFile()
  await typeMarker('# lost with the renderer\n')
  await exits('crashed renderer, close', async () => {
    await inMain(app, 'crash the renderer', ({ BrowserWindow }) => new Promise((resolve) => {
      const [w] = BrowserWindow.getAllWindows()
      w.webContents.once('render-process-gone', () => resolve())
      w.webContents.forcefullyCrashRenderer()
    }))
    await leave('close')
  })

  const hang = async () => {
    await page.evaluate(() => void setTimeout(() => { for (;;); }, 0))
    await new Promise((r) => setTimeout(r, 300))
  }
  await relaunch()
  await openFile()
  await typeMarker('# discarded with the renderer\n')
  await answerWith(DISCARD)
  await exits('hung renderer, close, Discard', async () => {
    await hang()
    await leave('close')
  })
  assert.equal(fs.readFileSync(file, 'utf8'), original)

  await relaunch()
  await openFile()
  await exits('hung clean renderer, close', async () => {
    await hang()
    await leave('close')
  })

  busyPage(file, original)

  await relaunch()
  return { app, page }
}

// F2.5 requirement 11 (#506): the engine is killed, twice. The app says so, a click that needs the
// engine says why nothing happened, Restart engine brings it back without a reload, and an open
// graph with unsaved edits can still be saved, also after a restart from Settings (#505).
async function engineStops(app, page, graphDir) {
  stepReached('engine stops: a run is waiting')
  const mod = process.platform === 'darwin' ? 'Meta' : 'Control'
  const file = path.join(graphDir, 'engine-stops.yaml')
  const original = `schema_version: 0\nid: engine-stops\ninputs: {}\nnodes:\n  say:\n    type: shell\n    config: ${shellConfig}\nedges: []\noutputs: {}\n`
  fs.writeFileSync(file, original)
  const notice = () => page.waitForSelector('[data-testid="engine-notice"]', { timeout: 15000 })
  const gone = () => page.waitForSelector('[data-testid="engine-notice"]', { state: 'detached', timeout: 30000 })
  const kill = () => process.kill(sidecarPid(app), 'SIGKILL') // only the engine below this app
  await startDemo(app, page)
  await waitStatus(page, 'approve', 'waiting_human')
  kill()
  await notice()
  assert.match(await page.textContent('[data-testid="engine-notice"]'), /The engine stopped\./)
  await shot(page, '12-engine-stopped-run')

  stepReached('engine stops: restart from the keyboard, the open run settles by itself')
  await page.focus('[data-testid="engine-restart"]')
  await page.keyboard.press('Enter')
  await gone()
  await waitRunStatus(page, 'interrupted', 20000)
  assert.notEqual(await status(page, 'approve'), 'running')
  assert.equal((await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.some((r) => r.status === 'running'), false)
  sidecarPid(app) // exactly one engine

  stepReached('engine stops: Open graph says why, then works after Restart engine')
  await page.click('[data-testid="nav-editor"]')
  kill()
  await notice()
  await stubOpenDialog(app, file)
  await page.click('[data-testid="editor-open"]')
  await page.waitForSelector('[data-testid="editor-error"]')
  assert.match(await page.textContent('[data-testid="editor-error"]'), /could not be opened: the app could not reach its engine/)
  assert.equal(await page.isDisabled('[data-testid="editor-open"]'), false)
  await shot(page, '13-engine-stopped-open')
  // A reload keeps saying it: the state is main's, not the page's.
  await page.reload()
  await notice()
  // Every screen, those without the global bar too.
  for (const screen of ['nav-inbox', 'nav-new', 'nav-settings', 'nav-editor']) {
    await page.click(`[data-testid="${screen}"]`)
    assert.equal(await page.isVisible('[data-testid="engine-restart"]'), true, screen)
  }
  await page.dblclick('[data-testid="engine-restart"]')
  await gone()
  assert.equal(await page.textContent('[data-testid="engine-announce"]'), 'The engine is running again.')
  sidecarPid(app) // two clicks, one engine
  await stubOpenDialog(app, file)
  await page.click('[data-testid="editor-open"]')
  await page.waitForFunction(() => document.querySelector('[data-testid="editor-save-run"]')?.disabled === false, null, { timeout: 15000 })
  await page.click('[data-testid="editor-save-run"]')
  await startFromPanel(page, file)
  await waitRunStatus(page, 'succeeded', 20000)

  stepReached('engine stops: a second crash with unsaved edits')
  await page.click('[data-testid="nav-editor"]')
  await page.click('[data-testid="view-split"]')
  await page.click('[data-testid="yaml-content"]')
  await page.keyboard.press(`${mod}+End`)
  await page.keyboard.type('# typed before the crash\n')
  await page.waitForFunction(() => /Unsaved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
  kill()
  await notice()
  await page.click('[data-testid="yaml-content"]')
  await page.keyboard.press(`${mod}+s`)
  await page.waitForSelector('[data-testid="editor-error"]')
  assert.match(await page.textContent('[data-testid="editor-error"]'), /could not be saved: the app could not reach its engine/)
  assert.equal(fs.readFileSync(file, 'utf8'), original)
  await shot(page, '14-engine-stopped-unsaved')
  await page.click('[data-testid="engine-restart"]')
  await gone()
  assert.match(await page.textContent('[data-testid="yaml-content"]'), /# typed before the crash/)
  // The advice to restart is gone, and the graph is still connected to its file.
  await page.waitForSelector('[data-testid="editor-error"]', { state: 'detached' })
  assert.equal(await page.isVisible('[data-testid="graph-disconnected"]'), false)
  await page.click('[data-testid="yaml-content"]')
  await page.keyboard.press(`${mod}+s`)
  await until('the unsaved text in the file', () => fs.readFileSync(file, 'utf8') === original + '# typed before the crash\n')
  await shot(page, '15-engine-back-saved')

  stepReached('engine stops: text typed into a step field is saved after the restart')
  await page.click('[data-testid="node-say"]')
  const command = '[data-testid="field-shell.config.command"] input'
  await page.fill(command, '/typed/before/the/crash')
  kill()
  await notice()
  await page.click('[data-testid="engine-restart"]')
  await gone()
  // The field stays disabled until the check made after "running" is answered; a key pressed before goes nowhere.
  await page.waitForSelector(`${command}:not([disabled])`)
  assert.equal(await page.inputValue(command), '/typed/before/the/crash')
  await page.press(command, 'Tab')
  await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('/typed/before/the/crash'))
  await page.click('[data-testid="editor-save"]')
  await until('the field in the file', () => fs.readFileSync(file, 'utf8').includes('/typed/before/the/crash'))

  stepReached('a restart from Settings keeps the open graph savable')
  const saved = fs.readFileSync(file, 'utf8')
  await page.fill(command, '/edited/before/the/restart')
  await page.press(command, 'Tab')
  await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('/edited/before/the/restart'))
  const restartFromSettings = async (button, value) => {
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-execution"]')
    await page.click(`[data-testid="${button}"]:not([disabled])`)
    await page.waitForFunction((v) => document.querySelector('[data-testid="settings-concurrency-value"]')?.textContent === v && !!document.querySelector('[data-testid="concurrency-restarted"]') && document.querySelector('[data-testid="settings-concurrency-down"]') !== null, value, { timeout: 20000 })
    await gone()
    await page.click('[data-testid="nav-editor"]')
  }
  await restartFromSettings('settings-concurrency-down', '1')
  assert.equal(fs.readFileSync(file, 'utf8'), saved, 'nothing is written by the restart')
  assert.equal(await page.isVisible('[data-testid="graph-disconnected"]'), false)
  await page.click('[data-testid="node-say"]')
  await page.fill(command, '/edited/after/the/restart')
  await page.press(command, 'Tab')
  await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('/edited/after/the/restart'))
  await page.click('[data-testid="editor-save"]')
  await until('the edit in the file', () => fs.readFileSync(file, 'utf8') === saved.replace('/typed/before/the/crash', '/edited/after/the/restart'))
  if ((await page.evaluate(() => window.tarmind.executionSettings())).cores >= 2) await restartFromSettings('settings-concurrency-up', '2')

  stepReached('engine stops: a file that cannot be registered again is said to be cut off')
  kill()
  await notice()
  fs.unlinkSync(file)
  fs.mkdirSync(file)
  await page.click('[data-testid="engine-restart"]')
  await gone()
  await page.waitForSelector('[data-testid="graph-disconnected"]')
  assert.match(await page.textContent('[data-testid="graph-disconnected"]'), /no longer connected to its file/)
  await page.click('[data-testid="graph-menu"]')
  await page.click('[data-testid="editor-close"]')
  await page.click('[data-testid="nav-inbox"]')
}

// F2.14a (ADR-0080): with Claude Code configured and ANTHROPIC_API_KEY not in the app's environment,
// main asks the login shell ($SHELL, here a fake `zsh` that prints noise around the real /bin/sh) for
// it. Then a fake shell that never finishes: the name reads not set with the reason, and the shell's
// process group is gone. SHELL and the key are restored and the app restarted for later steps.
async function loginShellKeys(app, page) {
  stepReached('login shell keys')
  const priorShell = env.SHELL
  const priorKey = env.ANTHROPIC_API_KEY
  const marker = `ap-e2e-shell-marker-${process.pid}-${Date.now()}`
  const fakeShell = (dir, body) => {
    fs.mkdirSync(dir)
    fs.writeFileSync(path.join(dir, 'zsh'), `#!/bin/sh\n${body}\n`, { mode: 0o700 })
    return path.join(dir, 'zsh')
  }
  const keyRow = () => page.$$eval('[data-testid="agent-env-claude"] li', (ls) => ls.filter((l) => l.textContent.includes('ANTHROPIC_API_KEY')).map((l) => l.dataset.set))
  const openAgents = async () => {
    // A request waits for main's sidecar start, which follows the login shell read.
    await bounded(`${lastStep}: engine started`, page.evaluate(() => window.tarmind.request('GET', '/runs')), 30000)
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-agents"]')
    // The variable list sits under the closed "Advanced" section: present, not visible.
    await page.waitForSelector('[data-testid="agent-env-claude"]', { state: 'attached', timeout: 20000 })
  }
  delete env.ANTHROPIC_API_KEY
  env.SHELL = fakeShell(path.join(work, 'login-ok'), `echo "Last login: noise"\nexport ANTHROPIC_API_KEY='${marker}'\nshift 2\n/bin/sh "$@"\nstatus=$?\necho "noise after"\nexit $status`)
  await closeApp(app, 'login shell keys: restart with the key only in the login shell')
  ;({ app, page } = await launch())
  // roadmap: F2.14a-AC8
  await openAgents()
  assert.deepEqual(await keyRow(), ['true'], 'the key exported only in the login shell reads set')
  assert.equal(await page.locator('[data-testid="agent-env-reason-claude-ANTHROPIC_API_KEY"]').count(), 0)
  const sidecar = sidecarPid(app)
  const args = require('node:child_process').execFileSync('ps', ['-o', 'args=', '-p', String(sidecar)], { encoding: 'utf8', ...syncBound })
  assert.match(args, /--redact-env ANTHROPIC_API_KEY/, 'the shell-sourced key is redacted')
  assert.equal(args.includes(marker), false)
  const environ = `/proc/${sidecar}/environ`
  if (fs.existsSync(environ)) assert.ok(fs.readFileSync(environ, 'utf8').split('\0').includes(`ANTHROPIC_API_KEY=${marker}`), 'the sidecar received the shell value')
  const userFiles = fs.readdirSync(path.join(work, 'user'), { withFileTypes: true }).filter((d) => d.isFile()).map((d) => path.join(work, 'user', d.name))
  for (const file of userFiles) assert.equal(fs.readFileSync(file).includes(marker), false, `the shell value leaked into ${file}`)
  const views = [await page.content(), JSON.stringify(await page.evaluate(() => window.tarmind.agentSettings()))]
  views.forEach((text, i) => assert.equal(text.includes(marker), false, `the shell value reached the renderer (${i})`))
  await shot(page, '6f-login-shell-set')

  // roadmap: F2.14a-AC8
  const pidFile = path.join(work, 'login-hang.pid')
  env.SHELL = fakeShell(path.join(work, 'login-hang'), `echo $$ >${q(pidFile)}.tmp && /bin/mv ${q(pidFile)}.tmp ${q(pidFile)}\nexec /bin/sleep 60`)
  await closeApp(app, 'login shell keys: restart with a login shell that never finishes')
  ;({ app, page } = await launch())
  await openAgents()
  await page.waitForSelector('[data-testid="agent-env-reason-claude-ANTHROPIC_API_KEY"]', { state: 'attached', timeout: 20000 })
  assert.deepEqual(await keyRow(), ['false'])
  assert.match(await page.textContent('[data-testid="agent-env-reason-claude-ANTHROPIC_API_KEY"]'), /did not finish within 5 seconds/)
  await until('the hung login shell to be killed', () => fs.existsSync(pidFile) && !alive(Number(fs.readFileSync(pidFile, 'utf8').trim())))
  await shot(page, '6g-login-shell-timed-out')

  if (priorShell === undefined) delete env.SHELL
  else env.SHELL = priorShell
  if (priorKey !== undefined) env.ANTHROPIC_API_KEY = priorKey
  await closeApp(app, 'login shell keys: restart with the environment restored')
  ;({ app, page } = await launch())
  await page.waitForSelector('[data-testid="inbox"]')
  return { app, page }
}

// F3.5 T6 (ADR-0074): Settings -> Recording "Keep full Shell logs" applies at the next start. A small Shell
// graph keeps one stdout log per step; the run inspector's Log tab opens it as text, and again after an app
// restart; a deleted log file reads missing and a changed one damaged, with the rest of the run shown and no
// alert. The switch is turned off again and the app restarted, so later steps run without it.
async function keptShellLog(app, page, graphDir) {
  stepReached('kept Shell log')
  const recordingFile = path.join(work, 'user', 'recording.json')
  const shellLogsSaved = (want) => until(`shellLogs ${want} saved`, () => JSON.parse(fs.readFileSync(recordingFile, 'utf8')).shellLogs === want)
  const setShellLogs = async (want) => {
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-recording"]')
    await page.waitForSelector('[data-testid="shell-logs-record"]:not([disabled])')
    assert.equal(await page.isChecked('[data-testid="shell-logs-record"]'), !want)
    await page.focus('[data-testid="shell-logs-record"]')
    await page.keyboard.press('Space')
    await shellLogsSaved(want)
    await closeApp(app, 'kept Shell log: restart after the setting')
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
  }
  await setShellLogs(true)
  // No listed --redact-env name is unset, so this session's serve keeps the logs (criterion 15).
  assert.deepEqual(JSON.parse(fs.readFileSync(recordingFile, 'utf8')).redactEnv, [])
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-recording"]')
  await page.waitForSelector('[data-testid="shell-logs-record"]:checked')
  assert.equal(await page.isVisible('[data-testid="settings-shell-logs"] .st-warn'), true, 'what is stored unredacted is visible next to the switch')
  assert.equal(await page.locator('[data-testid="settings-shell-logs-state"]').count(), 0, 'an active switch has no "not active" line')
  const printNode = (id, text) => `  ${id}:\n    type: shell\n    config: {command: /usr/bin/printf, args: [${q(text + '\\n')}]}\n`
  const logGraph = path.join(graphDir, 'kept-shell-log.yaml')
  fs.writeFileSync(logGraph, `schema_version: 0\nid: kept-shell-log\ninputs: {}\nnodes:\n${printNode('first', 'first kept line')}${printNode('second', 'second kept line')}edges: []\noutputs: {}\n`)
  await stubOpenDialog(app, logGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run', null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await waitRunStatus(page, 'succeeded', 20000)
  await exportFromInspector(app, page, 'kept-shell-log')
  const openRun = async () => {
    await page.click('[data-testid="nav-runs"]')
    await page.locator('[data-testid="run-open"]', { hasText: 'kept-shell-log' }).click()
    await waitRunStatus(page, 'succeeded')
  }
  const openLog = async (step) => {
    await openStep(page, step)
    await page.click('[data-testid="tab-log"]')
    await page.waitForSelector('[data-testid="full-log-state"]', { timeout: 15000 })
    return page.getAttribute('[data-testid="full-log-state"]', 'data-state')
  }
  const readLog = async (step) => {
    assert.equal(await openLog(step), 'available')
    await page.click('[data-testid="full-log-open"]')
    await page.waitForSelector('[data-testid="full-log-text"], [data-testid="full-log-read-notice"]', { timeout: 15000 })
  }
  const logText = () => page.textContent('[data-testid="full-log-text"]')
  await readLog('first')
  assert.equal(await logText(), 'first kept line\n')
  // roadmap: F3.5-AC1
  // The same log opens as text after an app restart, from the run store through a new engine.
  await closeApp(app, 'kept Shell log: restart, log from the store')
  ;({ app, page } = await launch())
  await page.waitForSelector('[data-testid="inbox"]')
  await openRun()
  await readLog('first')
  assert.equal(await logText(), 'first kept line\n', 'the log read after a restart equals the log read live')
  await shot(page, '6d-full-log-after-restart')
  // roadmap: F3.5-AC2
  // Delete the first step's log file and change one byte of the second's (same size, so it lists as
  // stored and is refused as damaged when read).
  const runId = (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.find((r) => r.graph_id === 'kept-shell-log').run_id
  const listed = (await page.evaluate((id) => window.tarmind.request('GET', `/runs/${id}`), runId)).body.artifacts
  const fileOf = (step) => {
    const found = listed.filter((a) => a.node_id === step)
    assert.equal(found.length, 1, `one stored log for ${step}`)
    return path.join(env.TARMIND_STORE_DIR, runId, 'artifacts', found[0].sha256)
  }
  fs.rmSync(fileOf('first'))
  const changed = fs.readFileSync(fileOf('second'))
  changed[0] ^= 0x20
  fs.writeFileSync(fileOf('second'), changed)
  await openRun()
  assert.equal(await openLog('first'), 'missing')
  assert.equal(await page.locator('[data-testid="full-log-open"]').count(), 0, 'a missing log offers no read')
  assert.equal(await status(page, 'first'), 'succeeded')
  assert.equal(await status(page, 'second'), 'succeeded')
  assert.equal(await page.locator('[role="alert"]:visible').count(), 0, 'a missing log raises no error')
  await shot(page, '6e-full-log-missing')
  await readLog('second')
  assert.equal(await page.getAttribute('[data-testid="full-log-read-notice"]', 'data-state'), 'corrupt')
  assert.equal(await page.locator('[data-testid="full-log-text"]').count(), 0, 'no byte of a damaged log is shown')
  assert.equal(await page.locator('[role="alert"]:visible').count(), 0, 'a damaged log raises no error')
  assert.equal(await runStatus(page), 'succeeded')
  await setShellLogs(false)
  return { app, page }
}

// roadmap: F3.3a-AC10
// F3.3a: "Make runs resumable" is switched on, the engine is killed while the second step runs, the
// engine is restarted and the run is resumed: the finished step does not run again. The second step
// waits for a release file (bounded to 60 s), so its process outlives the killed engine until the test
// lets it go. Screenshots of the button and the dialog are taken on the way.
// Not on Windows, where there is no resume. Returns the new app.
async function resumeInterrupted(app, page, graphDir) {
  stepReached('resume: switch on Make runs resumable')
  const recordingFile = path.join(work, 'user', 'recording.json')
  const setResumable = async (want) => {
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-recording"]')
    await page.waitForSelector('[data-testid="resumable-record"]:not([disabled])')
    assert.equal(await page.isChecked('[data-testid="resumable-record"]'), !want)
    await page.focus('[data-testid="resumable-record"]')
    await page.keyboard.press('Space')
    await until(`resumable ${want} saved`, () => JSON.parse(fs.readFileSync(recordingFile, 'utf8')).resumable === want)
    if (want) {
      await page.locator('[data-testid="settings-resumable"]').scrollIntoViewIfNeeded()
      await shot(page, '15-resume-setting')
    }
    await closeApp(app, 'resume: restart after the setting')
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
  }
  await setResumable(true)

  const file = (name) => path.join(work, `resume-${name}`)
  const lines = (name) => (fs.existsSync(file(name)) ? fs.readFileSync(file(name), 'utf8').split('\n').filter(Boolean).length : 0)
  const sh = (script) => `{command: /bin/sh, args: ["-c", ${q(script)}]`
  const wait = `echo $$ > ${q(file('pid'))}; echo ran >> ${q(file('second'))}; i=0; while [ ! -f ${q(file('release'))} ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i+1)); done`
  const graph = path.join(graphDir, 'resume-e2e.yaml')
  fs.writeFileSync(graph, `schema_version: 0\nid: resume-e2e\ninputs: {}\nnodes:\n  first:\n    type: shell\n    config: ${sh(`echo ran >> ${q(file('first'))}; printf kept`)}}\n    outputs: {stdout: {type: string, required: true}}\n  second:\n    type: shell\n    inputs: {in: {type: string, required: true}}\n    config: ${sh(wait)}, input_env: {in: IN}}\nedges:\n  - {from: first.outputs.stdout, to: second.inputs.in}\noutputs: {}\n`)

  stepReached('resume: the engine dies while the second step runs')
  await stubOpenDialog(app, graph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run', null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await until('the second step to start', () => lines('second') === 1)
  const runsOf = async () => (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.filter((r) => r.graph_id === 'resume-e2e')
  const runId = (await runsOf())[0].run_id
  // The step writes its file before the engine has recorded its process; killed in between, the engine
  // leaves no PID and the resume is not refused for a live process.
  const pid = Number(fs.readFileSync(file('pid'), 'utf8').trim())
  const record = path.join(env.TARMIND_STORE_DIR, runId, 'processes.jsonl')
  const recorded = () => fs.readFileSync(record, 'utf8').split('\n').slice(0, -1).map((l) => JSON.parse(l))
  await until('the process of the second step to be recorded', () => fs.existsSync(record) && recorded().some((l) => l.type === 'started' && l.pid === pid))
  process.kill(sidecarPid(app), 'SIGKILL') // only the engine below this app
  // The engine is opened again from the app: the step's process still holds handles of this app, so
  // closing the app now would wait for that process.
  await page.waitForSelector('[data-testid="engine-notice"]', { timeout: 15000 })
  await page.click('[data-testid="engine-restart"]')
  await page.waitForSelector('[data-testid="engine-notice"]', { state: 'detached', timeout: 30000 })
  await page.click('[data-testid="nav-inbox"]')

  stepReached('resume: refused while the step of the dead engine still runs')
  await page.locator('[data-testid="inbox-item"]', { hasText: 'resume-e2e' }).click()
  const button = '[data-testid="run-resume-button"]'
  await page.waitForSelector(button)
  await shot(page, '16-resume-button')
  await page.click(button)
  await page.waitForSelector('[data-testid="run-resume-problem"][data-code="E_RESUME_ORPHAN_ALIVE"]')
  await shot(page, '17-resume-refused')
  fs.writeFileSync(file('release'), '')
  await until('the step of the dead engine to end', () => !alive(pid))

  stepReached('resume: the unknown step is run again only after the person says so')
  await page.click('[data-testid="inbox-open-run"]')
  await waitRunStatus(page, 'interrupted')
  await page.click(button)
  await page.waitForSelector('[data-testid="resume-confirm"]')
  assert.deepEqual(await page.locator('[data-testid="resume-confirm-nodes"] li').allTextContents(), ['second'])
  // The screenshot shows the dialog once its entry animation is over.
  await page.evaluate(() => Promise.all(document.querySelector('[data-testid="resume-confirm"]').getAnimations({ subtree: true }).map((a) => a.finished)))
  await shot(page, '18-resume-confirm')
  await page.keyboard.press('Enter') // the focus starts on Cancel
  await page.waitForSelector('[data-testid="resume-confirm"]', { state: 'detached' })
  const focused = () => page.evaluate(() => document.activeElement?.getAttribute('data-testid'))
  assert.equal(await focused(), 'run-resume-button', 'the keyboard is back on Resume')
  assert.equal((await runsOf())[0].status, 'interrupted')
  assert.equal(lines('second'), 1, 'Cancel runs nothing')
  await page.click(button)
  await page.dblclick('[data-testid="resume-confirm-yes"]')
  await page.waitForSelector('[data-testid="run-resume-accepted"]')
  assert.equal(await focused(), 'run-resume-accepted', 'the keyboard is on what the answer says')
  await waitRunStatus(page, 'succeeded', 20000)
  const after = await runsOf()
  assert.deepEqual(after.map((r) => [r.run_id, r.status, r.resume_count]), [[runId, 'succeeded', 1]], 'the same run, resumed once')
  assert.equal(lines('first'), 1, 'the finished step did not run again')
  assert.equal(lines('second'), 2)
  await shot(page, '19-resume-finished')
  await setResumable(false)
  return { app, page }
}

// roadmap: F3.7c-AC3 F3.7c-AC4
// Export from the run inspector with the save dialog stubbed: the file holds the bytes of
// `runs export`, a cancelled dialog writes nothing and the run store is refused.
async function exportFromInspector(app, page, graphId) {
  const { body } = await page.evaluate(() => window.tarmind.request('GET', '/runs'))
  const runId = body.runs.find((r) => r.graph_id === graphId).run_id
  const dir = path.join(work, 'exports')
  fs.mkdirSync(dir, { recursive: true })
  const answer = (result) =>
    inMain(app, 'export dialog stub', ({ dialog }, r) => {
      globalThis.exportDefaults = []
      dialog.showSaveDialog = async (...args) => {
        globalThis.exportDefaults.push(args.at(-1).defaultPath)
        return r
      }
    }, result)
  const exportAs = async (format) => {
    await page.click('[data-testid="run-export"]')
    await page.click(`[data-testid="run-export-${format}"]`)
  }
  for (const format of ['json', 'csv']) {
    const file = path.join(dir, `saved.${format}`)
    await answer({ canceled: false, filePath: file })
    await exportAs(format)
    await page.waitForSelector('[data-testid="run-export-done"]')
    const cli = require('node:child_process').execFileSync(env.TARMIND_BIN, ['runs', 'export', runId, '--format', format, '--store-dir', env.TARMIND_STORE_DIR], { timeout: 60000 })
    assert.deepEqual(fs.readFileSync(file), cli, `${format}: the saved file is what runs export writes`)
    if (!win) assert.equal(fs.statSync(file).mode & 0o777, 0o600)
    assert.deepEqual(await inMain(app, 'export default name', () => globalThis.exportDefaults), [`run-${runId}.${format}`])
  }
  await answer({ canceled: true, filePath: '' })
  await exportAs('json')
  await page.waitForSelector('[data-testid="run-export"]:not([aria-disabled])')
  assert.equal(await page.locator('[data-testid="run-export-done"], [data-testid="run-export-problem"]').count(), 0, 'cancel is not an error')
  await answer({ canceled: false, filePath: path.join(env.TARMIND_STORE_DIR, runId, 'export.json') })
  await exportAs('json')
  await page.waitForSelector('[data-testid="run-export-problem"][data-code="inside_store"]')
  assert.equal(fs.existsSync(path.join(env.TARMIND_STORE_DIR, runId, 'export.json')), false)
  await shot(page, '20-run-export')
}

// F2.13 slice D: the repository list end to end, with its own repositories (ADR-0063). One path holds
// a marker that must never reach the run store, the capability report or "Copy diagnostics".
// Relaunches the app twice and returns the new one; every entry it adds is removed again.
// Not run on Windows: F2.13 and the Agent path are Linux/macOS only (spec non-goals, F3.4a).
async function repositoryList(app, page, graphDir) {
  stepReached('repository list')
  const run = require('node:child_process').execFileSync
  const marker = 'ap-f213-marker'
  const base = fs.realpathSync(work)
  const gitRepo = (dir) => {
    fs.mkdirSync(dir, { recursive: true })
    run('git', ['init', '-q'], { cwd: dir })
    run('git', ['-c', 'user.name=e2e', '-c', 'user.email=e2e@example.invalid', 'commit', '--allow-empty', '-qm', 'base'], { cwd: dir })
    return fs.realpathSync(dir)
  }
  const marked = gitRepo(path.join(base, marker, 'marked'))
  const doomed = gitRepo(path.join(base, 'f213-doomed'))
  const unlisted = gitRepo(path.join(base, 'f213-unlisted'))
  const link = path.join(base, 'f213-marked-link')
  fs.symlinkSync(marked, link)
  const stored = path.join(work, 'user', 'repositories.json')
  const storedIds = () => JSON.parse(fs.readFileSync(stored, 'utf8')).items.map((i) => i.id)
  const list = async () => (await page.evaluate(() => window.tarmind.repositories())).items
  const before = await list() // entries of other steps stay as they are
  const ours = async () => (await list()).filter((e) => !before.some((b) => b.id === e.id))
  const rows = '[data-testid="settings-repositories"] .st-row[data-testid^="repository-"]'
  const rowIds = () => page.$$eval(rows, (els) => els.map((e) => e.getAttribute('data-testid').replace('repository-', '')))
  const openRepositories = async () => {
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-repositories"]')
    await page.waitForSelector('[data-testid="repositories-check"]:not([aria-disabled])')
  }
  const graphMenu = async (id) => {
    if (!(await page.isVisible(`[data-testid="${id}"]`))) await page.click('[data-testid="graph-menu"]')
    await page.click(`[data-testid="${id}"]`)
  }
  const pressOn = async (testId) => {
    await page.focus(`[data-testid="${testId}"]`)
    await page.keyboard.press('Enter')
  }
  // Main registers every stored entry again at each sidecar start; until it answers an entry is unknown.
  const registered = async () => {
    for (let i = 0; i < 400; i++, await page.waitForTimeout(50)) {
      const items = await list()
      if (items.every((e) => e.status !== 'unknown')) return items
    }
    throw new Error('the repository list stayed unknown after the sidecar started')
  }
  // A relaunch drops the page whose requests the final check reads, so check this one first.
  const relaunch = async () => {
    assert.deepEqual(page.external, [], 'no request may leave the app')
    await closeApp(app, 'repository list: relaunch')
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
    return registered()
  }

  // roadmap: F2.13-AC1
  // A cancelled dialog adds nothing; the chosen root is one ready entry labelled with its folder name.
  await inMain(app, 'cancelled open dialog stub', ({ dialog }) => { dialog.showOpenDialog = async () => ({ canceled: true, filePaths: [] }) })
  assert.deepEqual(await page.evaluate(() => window.tarmind.addRepository()), { ok: false, reason: 'cancelled' })
  assert.deepEqual(await list(), before, 'a cancelled dialog changes nothing')
  await openRepositories()
  await stubOpenDialog(app, marked)
  await page.click('[data-testid="repositories-add"]')
  await page.waitForFunction(([sel, n]) => document.querySelectorAll(sel).length === n, [rows, before.length + 1])
  const [entry] = await ours()
  assert.deepEqual(entry, { id: entry.id, label: 'marked', status: 'ready', path: marked }, 'the renderer gets id, label, status and the canonical root as text')
  assert.equal(await page.textContent(`[data-testid="repository-${entry.id}"] b`), 'marked')
  assert.equal(await page.getAttribute(`[data-testid="repository-${entry.id}"] [data-testid="repository-status"]`, 'data-status'), 'ready')

  // roadmap: F2.13-AC8
  // The same root again, and once through a symlink, is the existing entry: still one.
  for (const folder of [marked, link]) {
    await stubOpenDialog(app, folder)
    assert.deepEqual(await page.evaluate(() => window.tarmind.addRepository()), { ok: true, entry }, folder)
  }
  assert.deepEqual(await ours(), [entry])
  assert.equal(storedIds().filter((id) => id === entry.id).length, 1)
  await stubOpenDialog(app, doomed)
  await page.click('[data-testid="repositories-add"]')
  await page.waitForFunction(([sel, n]) => document.querySelectorAll(sel).length === n, [rows, before.length + 2])
  const doomedEntry = (await ours()).find((e) => e.path === doomed)
  assert.equal(doomedEntry?.status, 'ready')

  // roadmap: F2.13-AC6 (e2e note)
  // agent-scoped-approval created with the repository chosen: the workspace is filled without a keystroke. This engine
  // has no agent connected, so the agent stays to be chosen and its diagnostic stays (F2.12 requirement 12).
  const filled = path.join(graphDir, 'repo-filled')
  await inMain(app, 'save dialog stub', ({ dialog }, f) => { dialog.showSaveDialog = async () => ({ canceled: false, filePath: f }) }, filled)
  await page.click('[data-testid="nav-editor"]')
  await page.click('[data-testid="start-show-all"]')
  await page.click('[data-testid="start-agent-scoped-approval"]')
  await page.selectOption('[data-testid="template-repository-select"]', entry.id)
  await page.click('[data-testid="setup-create"]')
  await page.waitForFunction((p) => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes(p), marked)
  await page.waitForFunction(() => /adapter/.test(document.querySelector('[data-testid="issue"][data-code="E_NODE_CONFIG_INVALID"]')?.textContent ?? ''), null, { timeout: 15000 })
  assert.equal(await page.locator('[data-testid="issue"][data-code="E_NODE_CONFIG_INVALID"]').count(), 1)
  await page.click('[data-testid="editor-save"]')
  await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
  const template = fs.readFileSync(path.join(root, '.agents', 'templates', 'agent-scoped-approval.yaml'), 'utf8').replace(/^id: agent-scoped-approval$/m, 'id: repo-filled').split('\n')
  const filledBytes = fs.readFileSync(`${filled}.yaml`)
  const changed = filledBytes.toString('utf8').split('\n').map((l, i) => [l, template[i]]).filter(([l, t]) => l !== t)
  assert.equal(changed.length, 1, 'only the workspace line differs from the template')
  assert.ok(changed[0][0].includes(marked) && changed[0][0].includes('# FILL:') && /workspace: ""/.test(changed[0][1]), changed[0][0])
  const cli = require('node:child_process').spawnSync(engine, ['graph', 'validate', `${filled}.yaml`, '--json'], { encoding: 'utf8', timeout: 60000 })
  assert.deepEqual(JSON.parse(cli.stdout).diagnostics.filter((d) => d.code === 'E_NODE_CONFIG_INVALID').map((d) => d.message), ['config.adapter must be a nonempty string'], cli.stdout)
  await graphMenu('editor-close')

  // roadmap: F2.13-AC3
  // A relaunch with the same user-data directory lists the same ids and labels in the same order.
  const listed = (await list()).map(({ id, label }) => ({ id, label }))
  assert.deepEqual(JSON.parse(fs.readFileSync(stored, 'utf8')).version, 1)
  assert.equal(fs.statSync(stored).mode & 0o777, 0o600)
  const afterRestart = await relaunch()
  assert.deepEqual(afterRestart.map(({ id, label }) => ({ id, label })), listed)
  assert.deepEqual((await ours()).map((e) => e.status), ['ready', 'ready'], 'the new sidecar holds both again')
  await openRepositories()
  assert.deepEqual(await rowIds(), listed.map((e) => e.id))

  // roadmap: F2.13-AC5
  // A deleted folder is missing after Check again, stays listed and is not offered as a workspace.
  // (not_accessible needs chmod 000, which root reads anyway: covered by vitest and Go, not here.)
  fs.rmSync(doomed, { recursive: true, force: true })
  await page.click('[data-testid="repositories-check"]')
  await page.waitForSelector(`[data-testid="repository-${doomedEntry.id}"] [data-testid="repository-status"][data-status="missing"]`)
  assert.deepEqual((await ours()).map((e) => [e.id, e.status]), [[entry.id, 'ready'], [doomedEntry.id, 'missing']])
  assert.ok(storedIds().includes(doomedEntry.id), 'a missing entry keeps its place in the file')
  const offered = async (sel) => {
    const options = await page.$$eval(`${sel} option`, (os) => os.map((o) => ({ value: o.value, disabled: o.disabled })))
    assert.deepEqual(options.find((o) => o.value === doomed), { value: doomed, disabled: true }, `${sel}: a missing entry is not offered`)
    assert.deepEqual(options.find((o) => o.value === marked), { value: marked, disabled: false }, sel)
  }
  await stubOpenDialog(app, `${filled}.yaml`)
  await page.click('[data-testid="nav-editor"]')
  await graphMenu('editor-open')
  await page.waitForSelector('[data-testid="node-implement"]')
  await pressOn('find-step')
  await pressOn('list-node-implement')
  await page.waitForSelector('[data-testid="workspace-picker-select"]')
  await offered('[data-testid="workspace-picker-select"]')
  assert.match(await page.textContent('[data-testid="workspace-picker-from"]'), /marked/)
  await graphMenu('editor-close')
  const offerGraph = path.join(graphDir, 'repo-offer.yaml')
  fs.writeFileSync(offerGraph, `schema_version: 0\nid: repo-offer\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: claude\n      workspace: ${q(unlisted)}\n      task: never started\n    outputs:\n      summary: {type: string}\nedges: []\noutputs:\n  summary: {from: work.outputs.summary}\n`)
  await stubOpenDialog(app, offerGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForSelector('[data-testid="repo-pick-work"]', { timeout: 15000 })
  await offered('[data-testid="repo-pick-work"]')

  // roadmap: F2.13-AC10
  // With the marked root registered, a run, the stored files, the capability report and both
  // "Copy diagnostics" texts hold no part of its path.
  const privacyGraph = path.join(graphDir, 'repo-privacy.yaml')
  fs.writeFileSync(privacyGraph, `schema_version: 0\nid: repo-privacy\ninputs: {}\nnodes:\n  say:\n    type: shell\n    config: {command: /usr/bin/printf, args: ["private\\n"]}\nedges: []\noutputs: {}\n`)
  await stubOpenDialog(app, privacyGraph)
  await page.click('[data-testid="nav-new"]')
  await page.click('[data-testid="choose"]')
  await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run', null, { timeout: 15000 })
  await page.click('[data-testid="run"]')
  await waitRunStatus(page, 'succeeded', 20000)
  const files = fs.readdirSync(env.TARMIND_STORE_DIR, { recursive: true }).map((f) => path.join(env.TARMIND_STORE_DIR, f)).filter((f) => fs.statSync(f).isFile())
  assert.ok(files.some((f) => f.endsWith('events.jsonl')))
  for (const f of files) assert.equal(fs.readFileSync(f, 'utf8').includes(marker), false, `${f} names the marked repository`)
  const caps = await page.evaluate(() => window.tarmind.request('GET', '/capabilities'))
  assert.equal(caps.status, 200)
  assert.equal(JSON.stringify(caps.body).includes(marker), false, 'the capability report names the marked repository')
  const copied = async (button, result) => {
    await page.click(button)
    await page.waitForFunction((sel) => /copied/i.test(document.querySelector(sel)?.textContent ?? ''), result)
    const text = await clipboardText(app, `repository list: copied diagnostics (${button})`)
    assert.ok(text.length > 0 && !text.includes(marker) && !text.includes(base), text)
  }
  await page.click('[data-testid="nav-settings"]')
  await page.click('[data-testid="settings-nav-about"]')
  await page.waitForFunction(() => /\d/.test(document.querySelector('[data-testid="about-engine"]')?.textContent ?? ''))
  await copied('[data-testid="settings-about"] [data-testid="about-copy"]', '[data-testid="about-copy-result"]')
  await page.click('[data-testid="profile"]')
  await page.click('[data-testid="profile-about"]')
  await page.waitForSelector('[data-testid="about-dialog"] [data-testid="about-copy"]:not([disabled])')
  await copied('[data-testid="about-dialog"] [data-testid="about-copy"]', '[data-testid="about-copy-status"]')
  await page.keyboard.press('Escape')
  await page.waitForSelector('[data-testid="about-dialog"]', { state: 'detached' })

  // roadmap: F2.13-AC4
  // Remove: gone from the screen and the file, a second remove is not_found, a graph naming the
  // root is byte-identical, and a relaunch does not bring it back. The missing entry goes too.
  await openRepositories()
  for (const gone of [entry, doomedEntry]) {
    await page.click(`[data-testid="repository-${gone.id}"] [data-testid="repository-remove"]`)
    await page.waitForSelector(`[data-testid="repository-${gone.id}"]`, { state: 'detached' })
    assert.deepEqual(await page.evaluate((id) => window.tarmind.removeRepository(id), gone.id), { ok: false, reason: 'not_found' })
    assert.equal(storedIds().includes(gone.id), false)
  }
  assert.ok(fs.readFileSync(`${filled}.yaml`).equals(filledBytes), 'Remove does not change a graph file naming the root')
  assert.deepEqual((await relaunch()).map((e) => e.id), before.map((e) => e.id))
  assert.deepEqual(await ours(), [])
  return { app, page }
}

// The command lines of the engines serving this run store, whichever process started them.
function engines(storeDir) {
  const run = require('node:child_process').execFileSync
  const table = win
    ? run('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', 'Get-CimInstance Win32_Process | ForEach-Object { $_.CommandLine }'], { encoding: 'utf8', ...syncBound })
    : run('ps', ['-e', '-ww', '-o', 'args='], { encoding: 'utf8', ...syncBound })
  // The space keeps a directory from matching one that only starts with its name.
  return table.split(/\r?\n/).filter((line) => `${line} `.includes(`serve --store-dir ${storeDir} `))
}

// roadmap: F2.5 requirement 10
// One app per user-data directory (#507). A second start on the same one exits with code 0, runs no
// engine, leaves the settings files alone and brings the first window back; a start on another
// directory runs beside it.
async function secondStart(previous) {
  await closeApp(previous, 'second start: relaunch with a working engine')
  const { app, page } = await launch()
  stepReached('second start: same user-data directory')
  const userData = path.join(work, 'user')
  await bounded(`${lastStep}: engine started`, page.evaluate(() => window.tarmind.request('GET', '/runs')), 30000)
  await until('one engine for the first app', () => engines(env.TARMIND_STORE_DIR).length === 1)
  const settings = () => fs.readdirSync(userData).filter((f) => f.endsWith('.json')).sort().map((f) => {
    const file = path.join(userData, f)
    return [f, fs.statSync(file).mtimeMs, fs.readFileSync(file, 'utf8')]
  })
  const before = settings()
  assert.ok(before.length > 0, 'the earlier steps left settings files')
  // Hidden too: xvfb has no window manager, so minimize() alone does nothing there.
  await inMain(app, 'minimise and hide the window', ({ BrowserWindow }) => {
    const w = BrowserWindow.getAllWindows()[0]
    w.minimize()
    w.hide()
  })
  assert.equal(await inMain(app, 'window is hidden', ({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].isVisible()), false)
  // Any engine the second start runs, even `adapters --json`, is written down (POSIX).
  const calls = path.join(work, 'second-engine-calls')
  const tripwire = path.join(work, 'tripwire')
  if (!win) fs.writeFileSync(tripwire, `#!/bin/sh\necho "$@" >>${q(calls)}\nexec ${q(engine)} "$@"\n`, { mode: 0o700 })
  const second = require('node:child_process').spawn(require('electron'), [path.resolve(__dirname, '..'), '--no-sandbox', '--lang=en-US', `--user-data-dir=${userData}`], { env: win ? env : { ...env, TARMIND_BIN: tripwire }, stdio: 'ignore' })
  const exited = new Promise((resolve) => second.once('exit', (code, signal) => resolve({ code, signal })))
  try {
    assert.deepEqual(await bounded('second start: the second app to exit', exited, 20000), { code: 0, signal: null })
  } catch (err) {
    if (second.exitCode === null) killTree({ process: () => second })
    throw err
  }
  await bounded(`${lastStep}: the first window comes back`, app.evaluate(({ BrowserWindow }) => new Promise((resolve) => {
    const w = BrowserWindow.getAllWindows()[0]
    const check = () => (w.isVisible() && !w.isMinimized() && w.isFocused() ? resolve() : setTimeout(check, 50))
    check()
  })), mainEvaluateMs)
  assert.equal(await inMain(app, 'count windows', ({ BrowserWindow }) => BrowserWindow.getAllWindows().length), 1)
  assert.equal(engines(env.TARMIND_STORE_DIR).length, 1, 'still exactly one tarmind serve')
  assert.equal(fs.existsSync(calls), false, 'the second start ran no engine')
  assert.deepEqual(settings(), before, 'the second start wrote no settings file')

  stepReached('second start: another user-data directory')
  const otherStore = path.join(work, 'runs-other')
  const other = await _electron.launch({
    executablePath: require('electron'),
    args: [path.resolve(__dirname, '..'), '--no-sandbox', '--lang=en-US', `--user-data-dir=${path.join(work, 'user-other')}`, `--log-net-log=${path.join(work, `net-log-${netLogs++}.json`)}`],
    env: { ...env, TARMIND_STORE_DIR: otherStore },
  })
  liveApp = other
  try {
    const otherPage = await other.firstWindow()
    await bounded(`${lastStep}: engine started`, otherPage.evaluate(() => window.tarmind.request('GET', '/runs')), 30000)
    assert.equal(engines(otherStore).length, 1)
    assert.equal(engines(env.TARMIND_STORE_DIR).length, 1)
    assert.notEqual(sidecarPid(other), sidecarPid(app))
  } finally {
    await closeApp(other, 'second start: close the other app')
    liveApp = app
  }
  assert.deepEqual(page.external, [], 'no request may leave the app')
  return { app, page }
}

;(async () => {
  let { app, page } = await launch()
  try {
    // The renderer has no direct access to the sidecar, filesystem or process.
    const leaked = await page.evaluate(() => ({ require: typeof require, process: typeof process, token: JSON.stringify(window.tarmind).includes('token') }))
    assert.deepEqual(leaked, { require: 'undefined', process: 'undefined', token: false })

    // F2.11: a first launch opens setup over the whole window; Next leads to the agents, keyboard only.
    stepReached('F2.11 setup')
    await page.waitForSelector('[data-testid="welcome"]')
    assert.equal(await page.evaluate(() => document.activeElement?.tagName), 'H1')
    assert.equal(await page.isVisible('[data-testid="setup-step-welcome"]'), true)
    assert.equal(await page.$$eval('nav.side, .global-bar', (els) => els.length), 0, 'setup has no sidebar and no global bar')
    await page.focus('[data-testid="setup-next"]')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="setup-agent-list"], [data-testid="setup-no-agents"]')
    assert.equal(await page.evaluate(() => document.activeElement?.dataset.testid), 'setup-heading', 'a new step moves focus to its heading')
    // The engine's report is under the closed technical details, with the sidecar's version.
    const engineVersion = require('node:child_process').execFileSync(env.TARMIND_BIN, ['version'], { encoding: 'utf8', ...syncBound }).split('\n')[0].trim()
    assert.ok(engineVersion, 'the first line of tarmind version is the bare version')
    const technical = await page.textContent('[data-testid="setup-technical-text"]')
    assert.ok(technical.includes(engineVersion), 'technical details show the sidecar version')
    // The desktop engine is started without adapter binaries, so no agent row says it is connected.
    assert.equal(await page.$$eval('[data-testid^="setup-agent-"][data-state="connected"]', (els) => els.length), 0)
    assert.match(await page.textContent('[data-testid="cap-announce"]'), /^Checked at /)
    await shot(page, '0-welcome')
    // The last step offers only what can run here, the suggested graph first; Skip is always in the header.
    await page.click('[data-testid="setup-progress-graph"]')
    assert.deepEqual(
      await page.$$eval('[data-testid^="setup-tpl-"]', (els) => els.map((e) => e.getAttribute('data-testid').replace('setup-tpl-', ''))),
      ['parallel-shell', 'human-approval', 'blank'],
    )
    assert.equal(await page.isChecked('[data-testid="setup-template-parallel-shell"]'), true)
    await page.focus('[data-testid="welcome-skip"]')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="inbox"]')
    assert.equal(await page.evaluate(() => localStorage.getItem('tarmind.welcome.v1')), 'done')
    // roadmap: F2.5b-AC5
    // F2.5b: with nothing queued, the Inbox offers Open graph; it lands on New run with the file chosen.
    stepReached('F2.5b empty Inbox')
    await page.waitForSelector('[data-testid="inbox-empty"]')
    await stubOpenDialog(app, graph)
    await page.click('[data-testid="quick-open"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run')
    assert.equal(await page.textContent('[data-testid="graph-label"]'), path.basename(graph), 'Open graph on the Inbox lands on New run with the file chosen')

    // E1.3: graph files reach the renderer only as grants; the route allowlist is exact.
    const refused = await page.evaluate(async (never) => ({
      grants: await window.tarmind.request('POST', '/graphs/grants', { path: never, mode: 'create' }),
      revoke: await window.tarmind.request('DELETE', '/graphs/grants/abc'),
      wrongMethod: await window.tarmind.request('PUT', '/runs', {}),
      climb: await window.tarmind.request('GET', '/runs/%2e%2e'),
    }), path.join(os.tmpdir(), 'never.yaml'))
    for (const [name, r] of Object.entries(refused)) {
      assert.equal(r.status, 400, `${name} must be refused by the main process`)
      assert.equal(r.body.error.message, 'path not allowed', name)
    }
    const graphDir = path.join(work, 'graphs')
    fs.mkdirSync(graphDir, { recursive: true })
    const original = fs.readFileSync(graph, 'utf8')
    const editable = path.join(graphDir, 'demo.yaml')
    fs.writeFileSync(editable, original)
    const stubOpen = (p) => stubOpenDialog(app, p)
    const stubSave = (p) => inMain(app, 'save dialog stub', ({ dialog }, file) => { dialog.showSaveDialog = async () => ({ canceled: false, filePath: file }) }, p)
    await stubOpen(editable)
    const opened = await page.evaluate(() => window.tarmind.openGraph())
    assert.equal(opened.ok, true)
    assert.equal(opened.label, 'demo.yaml')
    assert.equal(JSON.stringify(opened).includes(work), false, 'the renderer must not be told the path')
    const doc = await page.evaluate((grant) => window.tarmind.request('POST', '/graphs/open', { grant }), opened.grant)
    assert.equal(doc.status, 200)
    assert.equal(doc.body.text, original)
    const ops = [{ op: 'set_layout', nodes: { fast: { x: 120, y: 80 } } }, { op: 'set_name', name: 'Edited in the app' }]
    const edited = await page.evaluate(([grant, hash, o]) => window.tarmind.request('POST', '/graphs/edit', { grant, base_hash: hash, ops_version: 1, ops: o }), [opened.grant, doc.body.hash, ops])
    assert.equal(edited.status, 200)
    assert.equal(fs.readFileSync(editable, 'utf8'), original, 'edit must not write the file')
    const saved = await page.evaluate(([grant, hash, text]) => window.tarmind.request('PUT', '/graphs/save', { grant, base_hash: hash, text }), [opened.grant, doc.body.hash, edited.body.text])
    assert.equal(saved.status, 200)
    const onDisk = fs.readFileSync(editable, 'utf8')
    assert.equal(onDisk, edited.body.text)
    assert.ok(onDisk.startsWith('# Phase 2 vertical slice demo'), 'the header comment survives a save from the app')
    assert.ok(onDisk.includes('fast: {x: 120, y: 80}') && onDisk.includes('name: Edited in the app'))
    const reopened = await page.evaluate((grant) => window.tarmind.request('POST', '/graphs/open', { grant }), opened.grant)
    assert.equal(reopened.body.version, doc.body.version, 'layout and name never change the semantic version')
    assert.equal(await page.evaluate((grant) => window.tarmind.closeGraph(grant), opened.grant), true)
    const closed = await page.evaluate((grant) => window.tarmind.request('POST', '/graphs/open', { grant }), opened.grant)
    assert.equal(closed.status, 404)

    // A new graph: create-only, then it joins the recent list once it exists.
    const fresh = path.join(graphDir, 'fresh')
    await stubSave(fresh)
    const made = await page.evaluate(() => window.tarmind.newGraph())
    assert.equal(made.ok, true)
    assert.equal(made.label, 'fresh.yaml')
    assert.equal(made.exists, false)
    const text = 'schema_version: 0\nid: fresh\ninputs: {}\nnodes: {}\nedges: []\noutputs: {}\n'
    const created = await page.evaluate(([grant, t]) => window.tarmind.request('PUT', '/graphs/save', { grant, base_hash: null, text: t }), [made.grant, text])
    assert.equal(created.status, 200)
    assert.equal(fs.readFileSync(path.join(graphDir, 'fresh.yaml'), 'utf8'), text)
    assert.equal(await page.evaluate((grant) => window.tarmind.touchRecent(grant), made.grant), true)
    assert.equal(await page.evaluate(() => window.tarmind.touchRecent('forged')), false)
    const again = await page.evaluate(() => window.tarmind.newGraph())
    assert.equal(again.ok, false)
    assert.equal(again.code, 'exists')
    const recent = await page.evaluate(() => window.tarmind.recentGraphs())
    // demo-vertical.yaml was opened first, from the empty Inbox's Open graph.
    assert.deepEqual(recent.map((r) => r.label), ['fresh.yaml', 'demo.yaml', 'demo-vertical.yaml'])
    assert.equal(JSON.stringify(recent).includes(work), false)
    const viaRecent = await page.evaluate((id) => window.tarmind.openRecentGraph(id), recent[0].id)
    assert.equal(viaRecent.ok, true)
    assert.equal(viaRecent.label, 'fresh.yaml')

    // E2.1: the YAML editor. Open through the real dialog path, type, save with the keyboard.
    stepReached('E2.1 YAML editor')
    const mod = process.platform === 'darwin' ? 'Meta' : 'Control'
    // roadmap: F2.1b-AC6
    // Graph editor v2 (F2.1b): while a graph is open, Open, New and Close live in the graph menu on the file name.
    const inGraphMenu = async (id, how = 'click') => {
      // A menu that is closing stays visible until its exit animation ends, so its items say nothing; the button does.
      const button = page.locator('[data-testid="graph-menu"]')
      if ((await button.isVisible()) && (await button.getAttribute('aria-expanded')) !== 'true') await button.click()
      if (how === 'key') {
        await page.focus(`[data-testid="${id}"]`)
        await page.keyboard.press('Enter')
      } else await page.click(`[data-testid="${id}"]`)
    }
    // The problems list is a drawer above the status bar; once opened it stays open.
    const showProblems = async () => {
      if ((await page.getAttribute('[data-testid="problems-toggle"]', 'aria-expanded')) !== 'true') await page.click('[data-testid="problems-toggle"]')
    }
    const typeInEditor = async (t) => {
      await page.click('[data-testid="yaml-content"]')
      await page.keyboard.press(`${mod}+End`)
      await page.keyboard.type(t)
    }
    const doc2 = path.join(graphDir, 'edit-me.yaml')
    fs.writeFileSync(doc2, original)
    await stubOpen(doc2)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open')
    // The editor opens in the Visual view; Split shows the YAML too, and the choice is remembered.
    await page.click('[data-testid="view-split"]')
    await page.waitForSelector('[data-testid="yaml-content"]')
    // Long lines scroll sideways under the line numbers, so those need the editor's own solid background.
    const backgroundOf = (selector) => page.locator(selector).first().evaluate((el) => getComputedStyle(el).backgroundColor)
    const editorBackground = await backgroundOf('.cm-editor')
    assert.match(editorBackground, /^rgb\(/, 'the YAML editor has a solid background')
    assert.equal(await backgroundOf('.cm-gutters'), editorBackground, 'the line numbers cover text scrolled under them')
    await showProblems()
    assert.match(await page.textContent('[data-testid="doc-state"]'), /^Saved/i)
    await typeInEditor('\n# added in the editor\n')
    assert.match(await page.textContent('[data-testid="doc-state"]'), /Unsaved/i)
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    assert.equal(fs.readFileSync(doc2, 'utf8'), original + '\n# added in the editor\n', 'Ctrl+S writes exactly the typed text')
    await page.click('[data-testid="editor-undo"]')
    assert.match(await page.textContent('[data-testid="doc-state"]'), /Unsaved/i)
    // Broken YAML is reported, not saved over silently.
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+End`)
    await page.keyboard.type('\nid: [\n')
    await page.waitForSelector('[data-testid="issue"][data-code="YAML"]')
    // The file changes on disk while there are unsaved edits: conflict, nothing is overwritten.
    fs.writeFileSync(doc2, original + '# elsewhere\n')
    await page.click('[data-testid="editor-save"]')
    await page.waitForSelector('[data-testid="conflict-banner"]')
    assert.equal(fs.readFileSync(doc2, 'utf8'), original + '# elsewhere\n')
    await page.click('[data-testid="reload"]')
    await page.waitForFunction(() => !document.querySelector('[data-testid="conflict-banner"]'))
    assert.match(await page.textContent('[data-testid="doc-state"]'), /^Saved/i)
    // roadmap: F2.5j-AC3
    await page.waitForFunction(() => {
      const header = document.querySelector('.er-bar')
      const frame = document.querySelector('.app > .col')
      return header && frame && header.getBoundingClientRect().top === frame.getBoundingClientRect().top + frame.clientTop
    })
    // Leaving with unsaved edits asks first.
    await typeInEditor('# draft\n')
    await inGraphMenu('editor-close')
    await page.waitForSelector('[data-testid="leave-prompt"]')
    await page.click('[data-testid="leave-cancel"]')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="leave-discard"]')
    await page.waitForSelector('[data-testid="editor-empty"]')
    assert.equal(fs.readFileSync(doc2, 'utf8'), original + '# elsewhere\n', 'discard leaves the file alone')
    // A new graph is create-only and starts from a valid skeleton.
    await stubSave(path.join(graphDir, 'brand-new'))
    await page.click('[data-testid="start-blank"]')
    await page.waitForSelector('[data-testid="yaml-content"]')
    assert.equal(fs.existsSync(path.join(graphDir, 'brand-new.yaml')), false, 'nothing is written before the first save')
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    assert.match(fs.readFileSync(path.join(graphDir, 'brand-new.yaml'), 'utf8'), /schema_version: 0/)
    await shot(page, '8-editor')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')

    // E2.2: the canvas. Layout is not semantics; every action works from the keyboard.
    const key = async (testId, k = 'Enter') => {
      await page.focus(`[data-testid="${testId}"]`)
      await page.keyboard.press(k)
    }
    const canvasGraph = path.join(graphDir, 'canvas.yaml')
    fs.writeFileSync(canvasGraph, original)
    await stubOpen(canvasGraph)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="node-fast"]')
    // Every edge of the demo is drawn (React Flow draws none when it loses handle measurements).
    await page.waitForFunction(() => document.querySelectorAll('.react-flow__edge').length === 3)
    const versionBefore = await page.textContent('text=/Version [0-9a-f]{8}/')
    const box = await settledBox(page, '[data-testid="node-fast"]')
    await page.mouse.move(box.x + box.width / 2, box.y + 10)
    await page.mouse.down()
    await page.mouse.move(box.x + box.width / 2 + 70, box.y + 50, { steps: 8 })
    await page.mouse.up()
    await page.waitForFunction(() => /Unsaved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    const moved = fs.readFileSync(canvasGraph, 'utf8')
    const added = moved.split('\n').filter((l) => !original.split('\n').includes(l))
    assert.ok(added.length > 0 && added.every((l) => /metadata:|layout:|nodes:|fast: \{x: -?\d+, y: -?\d+\}/.test(l)), `a move may only add layout lines, got ${JSON.stringify(added)}`)
    assert.ok(moved.startsWith('# Phase 2 vertical slice demo'), 'comments survive a move')
    assert.equal(await page.textContent('text=/Version [0-9a-f]{8}/'), versionBefore, 'moving a node never changes the semantic version')
    await page.waitForFunction(() => document.querySelectorAll('.react-flow__edge').length === 3)
    // Broken YAML keeps the last good canvas, read-only, and fixing it brings the canvas back.
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+End`)
    await page.keyboard.type('\nbroken: [\n')
    await page.waitForSelector('[data-testid="canvas-readonly"]')
    assert.equal(await page.locator('[data-testid="add-step"]').isDisabled(), true)
    assert.equal(await page.isVisible('[data-testid="node-fast"]'), true, 'the last good graph stays on screen')
    await page.click('[data-testid="editor-undo"]')
    await page.waitForFunction(() => !document.querySelector('[data-testid="canvas-readonly"]'))
    await inGraphMenu('editor-close')
    // A file with anchors opens with a read-only canvas and an editable YAML view.
    const anchored = path.join(graphDir, 'anchors.yaml')
    fs.copyFileSync(path.join(__dirname, '..', '..', 'internal', 'adapter', 'yamlgraph', 'edit', 'testdata', 'hostile.yaml'), anchored)
    await stubOpen(anchored)
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="canvas-readonly"]')
    assert.equal(await page.locator('[data-testid="add-step"]').isDisabled(), true)
    assert.equal(await page.isVisible('[data-testid="yaml-content"]'), true)
    await inGraphMenu('editor-close')
    // Keyboard only: connect two nodes through the engine-checked list, add a node, rename it, save.
    const keyed = path.join(graphDir, 'keyboard.yaml')
    fs.writeFileSync(keyed, 'schema_version: 0\nid: keyboard\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: "true"}\n    outputs:\n      stdout: {type: string}\n  b:\n    type: shell\n    config: {command: "true"}\n    inputs:\n      text: {type: string}\nedges: []\noutputs: {}\n')
    await stubOpen(keyed)
    await inGraphMenu('editor-open', 'key')
    await page.waitForSelector('[data-testid="node-a"]')
    await key('find-step')
    // Find moves the view for 300 ms. A menu opened before that starts stays open and ends beside its button.
    await page.waitForSelector('[data-testid="list-node-a"]')
    const viewport = () => page.evaluate(() => document.querySelector('.react-flow__viewport').style.transform)
    const viewSettled = async () => {
      let last = ''
      for (let now = await viewport(); now !== last; now = await viewport()) {
        last = now
        await page.waitForTimeout(150)
      }
    }
    await viewSettled() // opening the file fits the view, which would end Find's move
    const beforeMove = await page.evaluate(() => {
      const before = document.querySelector('.react-flow__viewport').style.transform
      document.querySelector('[data-testid="list-node-a"]').click()
      document.querySelector('[data-testid="step-menu-a"]').click()
      return before
    })
    await page.waitForFunction((was) => document.querySelector('.react-flow__viewport').style.transform !== was, beforeMove)
    await viewSettled()
    const besideButton = () => page.evaluate(() => {
      const button = document.querySelector('[data-testid="step-menu-a"]').getBoundingClientRect()
      const menu = document.querySelector('[data-testid="step-menu"]')
      return menu !== null && Math.abs(parseFloat(menu.style.left) - button.left) < 2
    })
    assert.equal(await besideButton(), true, 'the step menu is open beside its button after the view moved')
    await key('op-connect')
    await key('connect-out-stdout')
    await page.waitForSelector('[data-testid="connect-to-b.inputs.text"]:not([disabled])')
    await key('connect-to-b.inputs.text')
    await page.waitForFunction(() => document.querySelectorAll('.react-flow__edge').length === 1)
    await key('add-step')
    await key('add-shell')
    await page.waitForSelector('[data-testid="node-shell_1"]')
    await key('step-menu-shell_1')
    await key('op-rename')
    await page.fill('[data-testid="rename-input"]', 'extra')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="node-extra"]')
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    const keyedText = fs.readFileSync(keyed, 'utf8')
    assert.ok(keyedText.includes('from: a.outputs.stdout') && keyedText.includes('to: b.inputs.text'), keyedText)
    assert.ok(/^ {2}extra:/m.test(keyedText) && !keyedText.includes('shell_1'), 'the renamed node is in the file under its new id')
    // Deleting a connected node asks first and says what goes with it; undo restores the exact text.
    await key('find-step')
    await key('list-node-b')
    await key('step-menu-b')
    await key('op-delete')
    await page.waitForSelector('[data-testid="delete-confirm"]')
    assert.match(await page.textContent('[data-testid="delete-confirm"]'), /1 connection/)
    await key('delete-apply')
    await page.waitForFunction(() => !document.querySelector('[data-testid="node-b"]'))
    await page.click('[data-testid="editor-undo"]')
    await page.waitForSelector('[data-testid="node-b"]')
    await shot(page, '9-canvas')
    assert.match(await page.textContent('[data-testid="doc-state"]'), /^Saved/i, 'undo after a delete restores the saved text exactly')
    await inGraphMenu('editor-close')
    // Pointer: dragging from an output handle to a compatible input handle connects them.
    const dragged = path.join(graphDir, 'drag.yaml')
    fs.copyFileSync(keyed, dragged)
    fs.writeFileSync(dragged, fs.readFileSync(keyed, 'utf8').replace(/edges:[\s\S]*?outputs: \{\}/, 'edges: []\noutputs: {}'))
    await stubOpen(dragged)
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="node-a"]')
    const from = await settledBox(page, '[data-testid="handle-a.outputs.stdout"]')
    const to = await settledBox(page, '[data-testid="handle-b.inputs.text"]')
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2)
    await page.mouse.down()
    await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 12 })
    await page.mouse.up()
    await page.waitForFunction(() => document.querySelectorAll('.react-flow__edge').length === 1)
    assert.ok((await page.locator('[data-testid="yaml-content"]').textContent()).includes('a.outputs.stdout'), 'the YAML shows the new edge')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="leave-discard"]')
    await page.click('[data-testid="nav-inbox"]')

    // F2.3 E5a.2: the Bindings panel. Add, replace and remove with the keyboard only; a refused target shows the engine's reason.
    stepReached('F2.3 E5a.2 Bindings panel')
    const bound = path.join(graphDir, 'bindings.yaml')
    fs.writeFileSync(bound, 'schema_version: 0\nid: bindings\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: "true"}\n    outputs:\n      stdout: {type: string}\n  c:\n    type: shell\n    config: {command: "true"}\n    outputs:\n      stdout: {type: string}\n  b:\n    type: shell\n    config: {command: "true"}\n    inputs:\n      text: {type: string}\n      count: {type: number}\nedges: []\noutputs: {}\n')
    await stubOpen(bound)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open', 'key')
    await page.waitForSelector('[data-testid="bindings-empty"]')
    const rowCount = () => page.locator('[data-testid="binding-row"]').count()
    await key('add-binding-open')
    await page.waitForFunction(() => document.activeElement?.getAttribute('data-testid') === 'binding-source')
    await page.selectOption('[data-testid="binding-source"]', 'a.outputs.stdout')
    await page.waitForSelector('[data-testid="connect-option-b.inputs.text"]:not([aria-disabled])')
    // roadmap: F2.3-AC2
    // A refused target stays in the list with the engine's own reason, and Enter on it sends nothing.
    const reason = await page.locator('[data-testid="target-option"][data-ref="b.inputs.count"] [data-testid="target-reason"]').textContent()
    assert.match(reason, /string.*number/, 'the refusal is the engine message')
    assert.equal(await page.getAttribute('[data-testid="connect-option-b.inputs.count"]', 'aria-disabled'), 'true')
    await key('connect-option-b.inputs.count')
    assert.equal(await rowCount(), 0, 'a refused target is never sent')
    await key('connect-option-b.inputs.text')
    await page.waitForSelector('[data-testid="binding-row"][data-from="a.outputs.stdout"][data-to="b.inputs.text"]')
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'binding-select', 'focus lands on the new row')
    assert.ok((await page.locator('[data-testid="yaml-content"]').textContent()).includes('a.outputs.stdout'), 'the YAML shows the new edge')
    // Escape cancels the form.
    await key('add-binding-open')
    await page.keyboard.press('Escape')
    await page.waitForFunction(() => !document.querySelector('[data-testid="add-binding"]'))
    // Replace the provider in one undoable step: the old edge goes, the new one comes.
    await key('add-binding-open')
    await page.selectOption('[data-testid="binding-source"]', 'c.outputs.stdout')
    await page.waitForSelector('[data-testid="replace-b.inputs.text"]')
    await key('replace-b.inputs.text')
    await page.waitForSelector('[data-testid="replace-apply"]')
    assert.match(await page.textContent('[data-testid="replace-confirm"]'), /removes a\.outputs\.stdout → b\.inputs\.text and adds c\.outputs\.stdout → b\.inputs\.text/)
    await key('replace-apply')
    await page.waitForSelector('[data-testid="binding-row"][data-from="c.outputs.stdout"][data-to="b.inputs.text"]')
    assert.equal(await rowCount(), 1, 'the old provider is gone')
    await page.click('[data-testid="editor-undo"]')
    await page.waitForSelector('[data-testid="binding-row"][data-from="a.outputs.stdout"]')
    assert.equal(await rowCount(), 1, 'one undo restores the old provider')
    // Selecting a row selects the edge on the canvas, and the reverse.
    await page.waitForFunction(() => document.querySelectorAll('.react-flow__edge').length === 1)
    await page.click('[data-testid="binding-select"]')
    await page.waitForSelector('.react-flow__edge.ed-edge-sel')
    // F2.3 E5b.2: a selected binding opens the edge inspector. This graph never ran, and this session does not record values.
    stepReached('F2.3 E5b.2 edge inspector, never run')
    await page.waitForSelector('[data-testid="edge-value-state"][data-state="no_run"]')
    assert.equal(await page.textContent('[data-testid="edge-source"]'), 'a.outputs.stdout')
    assert.equal(await page.textContent('[data-testid="edge-target"]'), 'b.inputs.text')
    assert.match(await page.textContent('[data-testid="edge-recording-hint"]'), /does not record run values/)
    assert.match(await page.textContent('[data-testid="edge-label"]'), /string/, 'a selected edge is labelled with its type')
    // An empty corner of the canvas: the centre may hold a step card.
    await page.click('.react-flow__pane', { position: { x: 12, y: 12 } })
    await page.waitForFunction(() => !document.querySelector('.react-flow__edge.ed-edge-sel'))
    assert.equal(await page.getAttribute('[data-testid="binding-select"]', 'aria-pressed'), 'false')
    await page.locator('.react-flow__edge').first().dispatchEvent('click')
    await page.waitForFunction(() => document.querySelector('[data-testid="binding-select"]')?.getAttribute('aria-pressed') === 'true')
    // Remove from the keyboard: focus moves to the panel heading when no row is left.
    await key('remove-binding')
    await page.waitForSelector('[data-testid="bindings-empty"]')
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'bindings-heading')
    await inGraphMenu('editor-close') // the edit was undone by the removal: nothing unsaved
    await page.click('[data-testid="nav-inbox"]')

    // F2.3 E5a.3: hints. An unused output binds to a compatible unbound required input in two actions.
    stepReached('F2.3 E5a.3 hints')
    const hinted = path.join(graphDir, 'hints.yaml')
    const hintText = (extra) => 'schema_version: 0\nid: hints\ninputs: {}\nnodes:\n' + extra + '  b:\n    type: shell\n    config: {command: "true"}\n    inputs:\n      text: {type: string, required: true}\nedges: []\noutputs: {}\n'
    const hintProducer = '  a:\n    type: shell\n    config: {command: "true"}\n    outputs:\n      stdout: {type: string}\n'
    fs.writeFileSync(hinted, hintText(hintProducer))
    await stubOpen(hinted)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open', 'key')
    await page.waitForSelector('[data-testid="hint"][data-kind="unused-output"][data-ref="a.outputs.stdout"]')
    await page.click('[data-testid="hint"][data-ref="a.outputs.stdout"] [data-testid="hint-options"]')
    await page.click('[data-testid="hint-option-b.inputs.text"]')
    await page.waitForFunction(() => !document.querySelector('[data-testid="hint"]'))
    await page.waitForSelector('[data-testid="binding-row"][data-from="a.outputs.stdout"][data-to="b.inputs.text"]')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="leave-discard"]')
    // Adding a required graph input from an unbound-input hint: one click, one batch, the warning goes.
    fs.writeFileSync(hinted, hintText(''))
    await stubOpen(hinted)
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="hint"][data-kind="unbound-input"]')
    await page.click('[data-testid="hint-add-input"]')
    await page.waitForFunction(() => !document.querySelector('[data-testid="hint"]'))
    await page.waitForSelector('[data-testid="graph-input"][data-name="text"]')
    const withInput = await page.locator('[data-testid="yaml-content"]').textContent()
    assert.ok(/inputs:\s*\n?\s*text:.*required: true/s.test(withInput) || withInput.includes('text: {type: string, required: true}'), 'the YAML shows the new input')
    assert.ok(withInput.includes('inputs.text') && withInput.includes('b.inputs.text'), 'the YAML shows the binding')
    // The graph inputs card edits and removes it; removal previews the binding that goes.
    await page.click('[data-testid="remove-graph-input-text"]')
    await page.waitForSelector('[data-testid="graph-input-preview"]')
    assert.match(await page.textContent('[data-testid="graph-input-preview"]'), /inputs\.text → b\.inputs\.text/)
    await page.click('[data-testid="graph-input-preview-apply"]')
    await page.waitForSelector('[data-testid="graph-inputs-empty"]')
    await page.waitForSelector('[data-testid="hint"][data-kind="unbound-input"]')
    await page.click('[data-testid="editor-undo"]')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="leave-discard"]')
    await page.click('[data-testid="nav-inbox"]')

    // E2.3: window focus finds outside changes; Save and run runs the SAVED file.
    const focusIt = () => page.evaluate(() => window.dispatchEvent(new Event('focus')))
    const watched = path.join(graphDir, 'watched.yaml')
    fs.writeFileSync(watched, original)
    await stubOpen(watched)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="node-fast"]')
    // A clean draft follows the file silently.
    fs.writeFileSync(watched, original + '# changed outside\n')
    await focusIt()
    await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('changed outside'))
    assert.equal(await page.isVisible('[data-testid="conflict-banner"]'), false)
    // A dirty draft is told, never overwritten; Keep mine saves over the newer file.
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+End`)
    await page.keyboard.type('# mine\n')
    fs.writeFileSync(watched, original + '# changed again\n')
    await focusIt()
    await page.waitForSelector('[data-testid="conflict-banner"]')
    assert.equal(fs.readFileSync(watched, 'utf8'), original + '# changed again\n')
    // Save and run is refused by the same conflict and starts nothing.
    const runsBefore = (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.length
    await page.click('[data-testid="editor-save-run"]')
    await page.waitForSelector('[data-testid="conflict-banner"]')
    assert.equal(await page.isVisible('[data-testid="run-panel"]'), false, 'a refused save shows no run panel')
    assert.equal((await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.length, runsBefore, 'a refused save starts no run')
    await page.click('[data-testid="keep-mine"]')
    await page.waitForFunction(() => !document.querySelector('[data-testid="conflict-banner"]'))
    assert.ok(fs.readFileSync(watched, 'utf8').endsWith('# mine\n'))
    await inGraphMenu('editor-close')

    // Round trip: a graph made in the editor is saved, run from the app, and the CLI accepts the same file.
    const made2 = path.join(graphDir, 'roundtrip')
    await stubSave(made2)
    await page.click('[data-testid="start-blank"]')
    await page.waitForSelector('[data-testid="yaml-content"]')
    await page.click('[data-testid="empty-add-shell"]') // a blank graph offers its first step on the canvas
    await page.waitForSelector('[data-testid="node-shell_1"]')
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), true, 'a starter shell has an empty command, so the engine blocks the run')
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+a`)
    // insertText keeps the text exactly; typing Enter in CodeMirror would auto-indent.
    await page.evaluate((t) => document.execCommand('insertText', false, t), 'schema_version: 0\nid: roundtrip\ninputs: {}\nnodes:\n  say:\n    type: shell\n    config: ' + shellConfig + '\nedges: []\noutputs: {}\n')
    await page.waitForFunction(() => !document.querySelector('[data-testid="run-blocked"]'))
    await page.click('[data-testid="editor-save-run"]')
    await startFromPanel(page, `${made2}.yaml`)
    await page.waitForSelector('[data-testid="run-status"]')
    await waitRunStatus(page, 'succeeded', 20000)
    // A synchronous call blocks the event loop, so no Playwright timeout can fire while it runs:
    // bound it, so an engine call that never returns fails with its command instead of hanging the demo.
    const exec = (file, args, options = {}) => require('node:child_process').execFileSync(file, args, { timeout: 60000, killSignal: 'SIGKILL', ...options })
    const bin = engine
    exec(bin, ['graph', 'validate', path.join(graphDir, 'roundtrip.yaml')])
    exec(bin, ['run', path.join(graphDir, 'roundtrip.yaml'), '--store-dir', path.join(work, 'cli-runs')])
    // roadmap: F2.5j-AC2
    await page.click('[data-testid="run-return"]')
    await page.waitForSelector('[data-testid="node-say"]')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')

    // ADR-0048: the last setup step creates the picked template directly. ADR-0087: setup has no entry
    // in the app, so it is opened again by forgetting that it was finished.
    await page.evaluate(() => localStorage.removeItem('tarmind.welcome.v1'))
    await page.reload()
    await page.click('[data-testid="setup-progress-graph"]')
    await page.click('[data-testid="setup-template-human-approval"]')
    // A cancelled save dialog leaves the person on setup, not on an empty editor.
    await inMain(app, 'cancelled save dialog stub', ({ dialog }) => {
      globalThis.cancelledSaves = 0
      dialog.showSaveDialog = async () => {
        globalThis.cancelledSaves++
        return { canceled: true, filePath: '' }
      }
    })
    await page.click('[data-testid="welcome-template"]')
    for (let i = 0; i < 200 && (await inMain(app, 'cancelled saves count', () => globalThis.cancelledSaves)) === 0; i++) await page.waitForTimeout(25) // the dialog was asked for
    assert.equal(await inMain(app, 'cancelled saves count', () => globalThis.cancelledSaves), 1)
    assert.equal(await page.isVisible('[data-testid="setup-step-graph"]'), true, 'cancel stays on setup')
    // A chosen file opens the editor; nothing is written before the first save, and the save is the template with only its id line changed.
    await stubSave(path.join(graphDir, 'from-setup'))
    await page.click('[data-testid="welcome-template"]')
    await page.waitForSelector('[data-testid="doc-state"]')
    assert.equal(await page.isVisible('[data-testid="welcome"]'), false, 'creating leaves setup for the editor')
    assert.equal(fs.existsSync(path.join(graphDir, 'from-setup.yaml')), false, 'nothing is written before the first save')
    await page.click('[data-testid="editor-save"]')
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    const picked = fs.readFileSync(path.join(__dirname, '..', '..', '.agents', 'templates', 'human-approval.yaml'), 'utf8')
    assert.equal(fs.readFileSync(path.join(graphDir, 'from-setup.yaml'), 'utf8'), picked.replace(/^id: human-approval$/m, 'id: from-setup'))
    await inGraphMenu('editor-close')
    await page.waitForSelector('[data-testid="editor-empty"]')
    await page.click('[data-testid="nav-inbox"]')

    // F2.12: New graph offers templates.
    stepReached('F2.12 templates')
    const readTemplate = (id) => fs.readFileSync(path.join(__dirname, '..', '..', '.agents', 'templates', `${id}.yaml`), 'utf8')
    const activeTestId = () => page.evaluate(() => document.activeElement?.getAttribute('data-testid'))
    await page.click('[data-testid="nav-editor"]')
    // roadmap: F2.12-AC7
    // The start screen: six templates and a blank graph; an agent graph asks for its choices first and Escape creates nothing.
    const startCards = () => page.$$eval('.ges-card', (els) => els.map((e) => e.getAttribute('data-testid').replace('start-', '')))
    await page.waitForSelector('[data-testid="start-blank"]')
    assert.deepEqual(await startCards(), ['fix-issue', 'two-reviews', 'write-tests', 'update-docs', 'code-review', 'human-approval', 'blank'])
    // The notice waits for the engine's report; the screen does not.
    const startNotice = '[data-testid="start-fix-issue"]'
    await page
      .waitForFunction((sel) => /This graph needs an AI agent\./.test(document.querySelector(sel)?.textContent ?? ''), startNotice, { timeout: 15000 })
      .catch(() => undefined)
    assert.match(await page.textContent(startNotice), /This graph needs an AI agent\./)
    await page.focus('[data-testid="start-two-reviews"]')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="template-setup"]')
    for (let i = 0; i < 6; i++) {
      await page.keyboard.press('Tab')
      assert.equal(await page.evaluate(() => !!document.activeElement?.closest('[data-testid="template-setup"]')), true, 'focus is trapped in the dialog')
    }
    await page.keyboard.press('Escape')
    await page.waitForFunction(() => !document.querySelector('[data-testid="template-setup"]'))
    assert.equal(await page.isVisible('[data-testid="editor-empty"]'), true, 'cancel creates nothing')
    assert.equal(await activeTestId(), 'start-two-reviews', 'Escape returns focus to the card')

    // roadmap: F2.1-AC1
    // Keyboard only: show all templates, Enter on one, save, Save and run. The saved file is the template with only the id line changed.
    await stubSave(path.join(graphDir, 'from-template'))
    await page.focus('[data-testid="start-show-all"]')
    await page.keyboard.press('Enter')
    assert.equal((await startCards()).length, 15)
    await page.focus('[data-testid="start-parallel-shell"]')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="yaml-content"]')
    assert.equal(fs.existsSync(path.join(graphDir, 'from-template.yaml')), false, 'nothing is written before the first save')
    await page.waitForFunction(() => !document.querySelector('[data-testid="run-blocked"]'))
    await page.focus('[data-testid="editor-save-run"]')
    await page.keyboard.press('Enter')
    // The panel takes the focus on its heading; the start button is the last stop before it wraps.
    await page.waitForSelector('[data-testid="run-panel"] [data-testid="permissions-summary"]', { timeout: 15000 })
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'run-panel-title')
    for (let i = 0; i < 8 && (await activeTestId()) !== 'run-panel-start'; i++) await page.keyboard.press('Tab')
    assert.equal(await activeTestId(), 'run-panel-start', 'the start button is reached by keyboard')
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="run-status"]')
    await waitRunStatus(page, 'succeeded', 20000)
    assert.equal(fs.readFileSync(path.join(graphDir, 'from-template.yaml'), 'utf8'), readTemplate('parallel-shell').replace(/^id: parallel-shell$/m, 'id: from-template'))
    exec(bin, ['graph', 'validate', path.join(graphDir, 'from-template.yaml')])
    // The desktop does not show output values; the same saved file run through the CLI yields the template's result.
    const cliRun = JSON.parse(exec(bin, ['run', path.join(graphDir, 'from-template.yaml'), '--store-dir', path.join(work, 'cli-runs'), '--json'], { encoding: 'utf8' }))
    assert.equal(cliRun.outputs[0].value, 'left branch done + right branch done\n')
    await page.click('[data-testid="nav-editor"]')

    // The picker opens from the graph menu while a graph is open.
    await inGraphMenu('editor-new')
    await page.waitForSelector('[data-testid="template-picker"]')
    assert.equal(await activeTestId(), 'template-blank', 'initial focus is the first entry')
    assert.deepEqual(
      await page.$$eval('[data-testid^="picker-entry-"]', (els) => els.map((e) => e.getAttribute('data-testid').replace('picker-entry-', ''))),
      ['blank', 'parallel-shell', 'shell-check-loop', 'human-approval', 'modify-test-approve', 'agent-scoped-approval', 'fix-issue', 'code-review', 'dependency-update', 'repo-audit', 'write-tests', 'update-docs', 'two-reviews', 'parallel-windows', 'human-approval-windows'],
    )
    // With no agent connected the agent entry says so; the report is the engine's, so this is Linux only. The picker
    // never waits for GET /capabilities (it says nothing until the answer), so the step does.
    const agentNotice = '[data-testid="picker-entry-agent-scoped-approval"]'
    await page
      .waitForFunction((sel) => /This graph needs an AI agent\./.test(document.querySelector(sel)?.textContent ?? ''), agentNotice, { timeout: 15000 })
      .catch(() => undefined)
    assert.match(await page.textContent(agentNotice), /This graph needs an AI agent\./)
    // The graphs of other systems are folded at the end of the list.
    assert.equal(await page.isVisible('[data-testid="template-parallel-windows"]'), false)
    assert.equal(await page.getAttribute('[data-testid="picker-other"]', 'open'), null)
    // Tab stays inside the dialog; Escape closes it and creates nothing.
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press('Tab')
      assert.equal(await page.evaluate(() => !!document.activeElement?.closest('[data-testid="template-picker"]')), true, 'focus is trapped in the dialog')
    }
    await page.keyboard.press('Escape')
    await page.waitForFunction(() => !document.querySelector('[data-testid="template-picker"]'))
    assert.equal(await page.isVisible('[data-testid="editor-empty"]'), false, 'cancel keeps the open graph')
    await inGraphMenu('editor-close')
    await page.waitForSelector('[data-testid="editor-empty"]')

    // With no agent chosen the agent template has one blocking issue on "implement", and Run stays disabled with the reason.
    await stubSave(path.join(graphDir, 'agent-draft'))
    await page.click('[data-testid="start-show-all"]')
    await page.click('[data-testid="start-agent-scoped-approval"]')
    await page.click('[data-testid="setup-create"]')
    await page.waitForSelector('[data-testid="issue"]')
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="issue"][data-severity="error"]').length === 1)
    assert.equal(await page.locator('[data-testid="issue"]').count(), 1)
    assert.equal(await page.getAttribute('[data-testid="issue"]', 'data-code'), 'E_NODE_CONFIG_INVALID')
    assert.match(await page.textContent('[data-testid="issue"]'), /implement/)
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), true)
    assert.match(await page.textContent('[data-testid="run-blocked"]'), /1 error blocks run/)
    assert.match(await page.getAttribute('[data-testid="run-blocked-focus"]', 'title'), /Cannot run: 1 error\./)
    assert.equal(await page.locator('[data-testid="canvas-readonly"]').count(), 0, 'a template opens with an editable canvas')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="leave-discard"]')
    await page.click('[data-testid="nav-inbox"]')

    // F2.4: the Issues panel. Config errors show before any run; issues take you to their element and line.
    stepReached('F2.4 Issues panel')
    const activeId = () => page.evaluate(() => document.activeElement?.getAttribute('data-testid'))
    const mixedText = 'schema_version: 0\nid: mixed\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: ""}\n    outputs:\n      out: {type: string}\n      spare: {type: string}\n  b:\n    type: shell\n    config: {command: /usr/bin/true}\n    inputs:\n      n: {type: number, required: true}\n      free: {type: string, required: true}\nedges:\n  - {from: a.outputs.out, to: b.inputs.n}\noutputs: {}\n'
    const issuesFile = path.join(graphDir, 'issues.yaml')
    fs.writeFileSync(issuesFile, mixedText)
    await stubOpen(issuesFile)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="issue"]')
    // roadmap: F2.4-AC1
    // Same diagnostics as the CLI, and the config error is there before any run.
    const cliOut = JSON.parse(require('node:child_process').spawnSync(engine, ['graph', 'validate', issuesFile, '--json'], { encoding: 'utf8', ...syncBound }).stdout)
    const panelCodes = await page.$$eval('[data-testid="issue"]', (els) => els.map((e) => e.getAttribute('data-code')).sort())
    assert.deepEqual(panelCodes, cliOut.diagnostics.map((d) => d.code).sort(), 'the panel shows exactly the CLI diagnostics')
    assert.ok(panelCodes.includes('E_NODE_CONFIG_INVALID'))
    // Errors first.
    const severities = await page.$$eval('[data-testid="issue"]', (els) => els.map((e) => e.getAttribute('data-severity')))
    assert.deepEqual(severities, [...severities].sort((x, y) => (x === 'error' ? 0 : 1) - (y === 'error' ? 0 : 1)))
    // Run is blocked by errors, names the count, and its action focuses the first error.
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), true)
    assert.match(await page.textContent('[data-testid="run-blocked"]'), /4 errors/)
    await page.click('[data-testid="run-blocked-focus"]')
    await page.waitForFunction(() => document.activeElement?.getAttribute('data-testid') === 'selected-heading')
    // roadmap: F2.4-AC2
    // Filter, badges and focus on an edge issue, with the YAML scrolled to its line.
    await page.click('[data-testid="issues-filter-warning"]')
    assert.equal(await page.locator('[data-testid="issue"][data-severity="error"]').count(), 0)
    await page.click('[data-testid="issues-filter-all"]')
    assert.ok((await page.$('[data-testid="node-a"] .v2-bdg.e')) !== null, 'a node with an error carries a glyph and a count, not only colour')
    await page.click('[data-testid="issue"][data-code="E_BINDING_TYPE_MISMATCH"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="selected-heading"]')?.textContent?.includes('a.outputs.out'))
    assert.match(await page.textContent('.cm-activeLine'), /from: a\.outputs\.out/)
    await page.click('[data-testid="issue"][data-code="E_NODE_CONFIG_INVALID"]')
    await page.waitForFunction(() => document.querySelector('.cm-activeLine')?.textContent?.includes('config:'))
    // Typing broken YAML shows one blocking issue with its line, quickly, and fixing it clears it.
    await page.click('[data-testid="yaml-content"]')
    await page.keyboard.press(`${mod}+End`)
    await page.keyboard.type('x: [')
    // Measured inside the page, from the last keystroke to the issue being in the DOM (Playwright's own polling is not part of the product).
    // A page evaluate has no timeout of its own, and this one waits for the issue to appear.
    const parseMs = await bounded(`${lastStep}: parse error shown`, page.evaluate(
      () =>
        new Promise((resolve) => {
          const t0 = performance.now()
          const done = () => document.querySelector('[data-testid="issue"][data-code="YAML"]') && (obs.disconnect(), resolve(performance.now() - t0))
          const obs = new MutationObserver(done)
          obs.observe(document.body, { childList: true, subtree: true })
          document.execCommand('insertText', false, '\n')
        }),
    ), mainEvaluateMs)
    assert.ok(parseMs < 500, `the parse error must show within 500 ms of the last keystroke, took ${parseMs} ms`)
    assert.equal(await page.locator('[data-testid="issue"]').count(), 1, 'a text that does not parse has one issue')
    assert.match(await page.textContent('[data-testid="issue"]'), /line \d+/)
    await page.click('[data-testid="editor-undo"]')
    await page.waitForFunction(() => document.querySelectorAll('[data-testid="issue"][data-code="YAML"]').length === 0)
    await inGraphMenu('editor-close')
    // Graph-level issue focuses the graph header.
    const badId = path.join(graphDir, 'badid.yaml')
    fs.writeFileSync(badId, 'schema_version: 0\nid: Bad_ID\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: /usr/bin/true}\nedges: []\noutputs: {}\n')
    await stubOpen(badId)
    await inGraphMenu('editor-open')
    await page.click('[data-testid="issue"][data-code="E_GRAPH_ID_INVALID"]')
    await page.waitForFunction(() => document.activeElement?.getAttribute('data-testid') === 'graph-heading')
    await inGraphMenu('editor-close')
    // Warnings never block a run.
    const warnOnly = path.join(graphDir, 'warn.yaml')
    fs.writeFileSync(warnOnly, 'schema_version: 0\nid: warn\ninputs: {}\nnodes:\n  a:\n    type: shell\n    config: {command: /usr/bin/true}\n    outputs:\n      o: {type: string}\nedges: []\noutputs: {}\n')
    await stubOpen(warnOnly)
    await inGraphMenu('editor-open')
    await page.waitForSelector('[data-testid="issue"][data-severity="warning"]')
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), false)
    await inGraphMenu('editor-close')
    // Keyboard only: filter, move through the issues, focus one, and land on its inspector heading.
    await stubOpen(issuesFile)
    await inGraphMenu('editor-open', 'key')
    await page.waitForSelector('[data-testid="issue"]')
    await key('issues-filter-error')
    assert.equal(await page.locator('[data-testid="issue"][data-severity="warning"]').count(), 0)
    await page.focus('[data-testid="issue"]')
    await page.keyboard.press('Tab')
    assert.equal(await activeId(), 'issue')
    await page.keyboard.press('Enter')
    await page.waitForFunction(() => ['selected-heading', 'graph-heading'].includes(document.activeElement?.getAttribute('data-testid') || ''))
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')

    // roadmap: F3.9-AC2
    // F3.9c: a graph with a policy shows the engine's permissions in the inspector and before a run.
    stepReached('F3.9c requested permissions')
    const guarded = path.join(graphDir, 'permissions.yaml')
    fs.writeFileSync(guarded, 'schema_version: 0\nid: guarded\ninputs: {}\npolicy:\n  mode: enforce\nnodes:\n  build:\n    type: shell\n    config:\n      command: /usr/bin/true\n      policy: {network: "off", paths: {write: ["notes.txt"]}}\nedges: []\noutputs: {}\n')
    await stubOpen(guarded)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open', 'key')
    await page.waitForSelector('[data-testid="node-build"]')
    await key('find-step')
    await key('list-node-build')
    await page.waitForSelector('[data-testid="section-permissions"] [data-testid="permission-network"]')
    assert.match(await page.textContent('[data-testid="permission-network"]'), /Off.*From: this step.*On this computer:/)
    await shot(page, '10-permissions-section')
    await page.click('[data-testid="nav-new"]')
    await page.click('[data-testid="choose"]')
    // No machine can hold a write limit to one file, so enforce mode predicts a refusal; Run stays enabled.
    await page.waitForSelector('[data-testid="permission-blockers"]', { timeout: 15000 })
    assert.match(await page.textContent('[data-testid="permission-blockers"]'), /permission paths_write cannot be enforced on this machine/)
    assert.match(await page.textContent('[data-testid="preflight-status"]'), /would refuse this run/)
    assert.equal(await page.isDisabled('[data-testid="run"]'), false)
    await shot(page, '11-permissions-panel')
    // roadmap: F3.9c-AC3
    // The editor shows the same panel after Save and run (#561). Nothing starts from it but its own button.
    stepReached('F3.9c permissions before Save and run')
    const runCount = async () => (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.length
    const countBefore = await runCount()
    await page.click('[data-testid="nav-editor"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('id: guarded'))
    await page.waitForFunction(() => document.querySelector('[data-testid="editor-save-run"]')?.disabled === false)
    await page.focus('[data-testid="editor-save-run"]')
    await page.keyboard.press(`${mod}+Enter`)
    await page.waitForSelector('[data-testid="run-panel"] [data-testid="permission-blockers"]', { timeout: 15000 })
    assert.equal(await page.textContent('#run-panel-title'), 'Run permissions.yaml')
    assert.match(await page.textContent('[data-testid="run-panel-status"]'), /would refuse this run/)
    await shot(page, '16-save-and-run-permissions')
    await page.keyboard.press('Escape')
    await page.waitForSelector('[data-testid="run-panel"]', { state: 'detached' })
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'editor-save-run', 'Escape gives the focus back')
    assert.equal(await runCount(), countBefore, 'closing the panel starts nothing')
    // The prediction informs: the button still asks the engine, which refuses with its reason.
    await page.keyboard.press('Enter')
    await page.waitForSelector('[data-testid="run-panel"] [data-testid="permission-blockers"]', { timeout: 15000 })
    await page.click('[data-testid="run-panel-start"]')
    await page.waitForSelector('[data-testid="editor-error"]')
    assert.match(await page.textContent('[data-testid="editor-error"]'), /The run could not be started/)
    assert.equal(await page.isVisible('[data-testid="run-panel"]'), false)
    assert.equal(await runCount(), countBefore, 'a refused start leaves no run')
    // A file changed outside is not started as the one shown; Retry reads it, and that version runs once on a double click.
    await page.click('[data-testid="editor-save-run"]')
    await page.waitForSelector('[data-testid="run-panel"] [data-testid="permission-blockers"]', { timeout: 15000 })
    fs.writeFileSync(guarded, fs.readFileSync(guarded, 'utf8').replace('mode: enforce', 'mode: audit'))
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    await page.waitForSelector('[data-testid="run-panel-status"][data-state="changed"]')
    await page.click('[data-testid="permissions-retry"]')
    await page.waitForSelector('[data-testid="run-panel-status"][data-state="ready"]', { timeout: 15000 })
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'run-panel-title', 'Retry keeps the focus in the panel')
    assert.match(await page.textContent('[data-testid="permissions-summary"]'), /Audit mode: the step permissions block nothing/)
    await page.dblclick('[data-testid="run-panel-start"]')
    await waitRunStatus(page, 'succeeded', 20000)
    assert.equal(await runCount(), countBefore + 1, 'a double click starts one run')
    // F2.2: the node inspector, keyboard only. Every change is an operation on the file.
    stepReached('F2.2 node inspector')
    const inspected = path.join(graphDir, 'inspect.yaml')
    fs.writeFileSync(inspected, 'schema_version: 0\nid: inspect\ninputs: {}\nnodes:\n  # the producer\n  build:\n    type: shell\n    config:\n      command: /usr/bin/true\n      retries: {max: 2, on: [timeout]}\n    outputs:\n      stdout: {type: string}\nedges: []\noutputs: {}\n')
    await stubOpen(inspected)
    await page.click('[data-testid="nav-editor"]')
    await inGraphMenu('editor-open', 'key')
    // The graph left open before also has a step "build": wait for this one, or the step list opens in the old one.
    await page.waitForFunction(() => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes('id: inspect'))
    await page.waitForSelector('[data-testid="node-build"]')
    await key('find-step')
    await key('list-node-build')
    await page.waitForSelector('[data-testid="inspector-node"]')
    const yamlText = () => page.locator('[data-testid="yaml-content"]').textContent()
    const waitYaml = (s) => page.waitForFunction((x) => document.querySelector('[data-testid="yaml-content"]')?.textContent?.includes(x), s)
    const commandInput = '[data-testid="field-shell.config.command"] input'
    // roadmap: F2.2-AC2
    // Change the command: typing alone sends nothing, Enter commits one operation.
    await page.focus(commandInput)
    await page.keyboard.press(`${mod}+a`)
    await page.keyboard.type('/usr/bin/printf')
    assert.ok(!(await yamlText()).includes('/usr/bin/printf'), 'typing alone does not edit the file')
    await page.keyboard.press('Enter')
    await waitYaml('command: /usr/bin/printf')
    // Add an argument through the list editor.
    await page.focus('[data-testid="list-args-add"]')
    await page.keyboard.type('{"ok":true}')
    await page.keyboard.press('Enter')
    await waitYaml('args:')
    // Toggle stdout_json with Space, then declare the outputs it allows.
    await page.focus('[data-testid="field-shell.config.stdout_json"] input[type="checkbox"]')
    await page.keyboard.press('Space')
    await waitYaml('stdout_json: true')
    await page.focus('[data-testid="add-port-outputs"]')
    await page.selectOption('[data-testid="add-port-outputs"]', 'json')
    await page.waitForSelector('[data-testid="port-outputs-json"]')
    await page.selectOption('[data-testid="add-port-outputs"]', 'stderr')
    await page.waitForSelector('[data-testid="port-outputs-stderr"]')
    // Enable a loop: the starter binds the json output to a json_predicate Gate.
    await key('loop-enable')
    await page.waitForSelector('[data-testid="loop-on"]')
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    const inspectedText = fs.readFileSync(inspected, 'utf8')
    for (const want of ['command: /usr/bin/printf', 'stdout_json: true', 'stderr:', 'json:', 'kind: json_predicate', 'candidate.outputs.json', 'retries: {max: 2, on: [timeout]}', '# the producer']) {
      assert.ok(inspectedText.includes(want), `${want} in\n${inspectedText}`)
    }
    // The saved file is accepted by the CLI, apart from the Advanced key the Shell executor rejects.
    const validated = JSON.parse(require('node:child_process').spawnSync(engine, ['graph', 'validate', inspected, '--json'], { encoding: 'utf8', ...syncBound }).stdout)
    assert.deepEqual(validated.diagnostics.filter((d) => d.severity === 'error').map((d) => d.message.includes('retries')), [true], JSON.stringify(validated.diagnostics))
    // The Advanced section shows the unknown key as it is in the file; removing it makes the graph valid.
    assert.match(await page.textContent('[data-testid="advanced-entry-retries"]'), /\{max: 2, on: \[timeout\]\}/)
    await key('advanced-remove-retries')
    await page.waitForFunction(() => !document.querySelector('[data-testid="advanced-entry-retries"]'))
    await page.waitForFunction(() => !document.querySelector('[data-testid="run-blocked"]'))
    // roadmap: F2.2-AC1
    // An invalid value is saved as typed, its diagnostic is shown in the inspector, and Run is disabled.
    await page.focus(commandInput)
    await page.keyboard.press(`${mod}+a`)
    await page.keyboard.press('Backspace')
    await page.keyboard.press('Enter')
    await waitYaml('command: ""')
    await page.waitForSelector('[data-testid="section-execution"] [data-testid="inspector-diagnostics"]')
    assert.match(await page.textContent('[data-testid="inspector-status"]'), /1 error/)
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), true)
    await page.keyboard.press(`${mod}+s`)
    await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
    assert.ok(fs.readFileSync(inspected, 'utf8').includes('command: ""'), 'the invalid value is in the file, not dropped')
    assert.equal(await page.locator('[data-testid="editor-save-run"]').isDisabled(), true)
    await shot(page, '10-inspector')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')

    // F2.2: every gate kind the inspector offers is configured through the inspector, on a loop and on a standalone Gate,
    // and the saved file is accepted by `graph validate`. The kinds are read from the kind selector, not listed here.
    stepReached('F2.2 gate kinds')
    const cli = path.join(__dirname, '..', '..', 'bin', 'tarmind')
    const validateErrors = (file) => JSON.parse(require('node:child_process').spawnSync(cli, ['graph', 'validate', file, '--json'], { encoding: 'utf8', ...syncBound }).stdout).diagnostics.filter((d) => d.severity === 'error')
    const producer = 'schema_version: 0\nid: kinds\ninputs: {}\nnodes:\n  build:\n    type: shell\n    config: {command: /usr/bin/true, stdout_json: true}\n    outputs:\n      stdout: {type: string}\n      stderr: {type: string}\n      json: {type: json}\n'
    const standalone = `${producer}  chk:\n    type: gate\n    inputs:\n      s1: {type: string, required: true}\n      s2: {type: string, required: true}\n      j: {type: json, required: true}\nedges:\n  - {from: build.outputs.stdout, to: chk.inputs.s1}\n  - {from: build.outputs.stderr, to: chk.inputs.s2}\n  - {from: build.outputs.json, to: chk.inputs.j}\noutputs: {}\n`
    const invalid = () => page.evaluate(() => /error/i.test(document.querySelector('[data-testid="inspector-status"]')?.textContent || ''))
    // Fills required fields that are still empty, in order, with the control the inspector rendered for each, until the node shows no error.
    const fillMissing = async (scope) => {
      // A locked value (the command Gate's /usr/bin/diff) is set with the button the inspector offers for it.
      for (const use = page.locator(`${scope} [data-field-key]:has(input[readonly]) button`); await use.count(); ) {
        await use.first().click()
        await page.waitForFunction((x) => !document.querySelector(x), `${scope} [data-field-key]:has(input[readonly]) button`)
      }
      for (const done = new Set(); await invalid(); ) {
        const k = await page.evaluate(([sc, skip]) => [...document.querySelectorAll(`${sc} [data-field-key]`)].find((f) => {
          const key = f.getAttribute('data-field-key')
          const control = f.querySelector('select, input:not([readonly])')
          const empty = f.querySelector('.ins-list') ? !!f.querySelector('.ins-list > p.mu') : control?.value === ''
          return f.querySelector('.ins-req') && empty && !skip.includes(key)
        })?.getAttribute('data-field-key'), [scope, [...done]])
        if (!k) return
        done.add(k)
        const before = await yamlText()
        const field = `${scope} [data-field-key="${k}"]`
        const adder = page.locator(`${field} [data-testid="list-${k}-add"]`)
        if (await adder.count()) {
          if ((await adder.evaluate((e) => e.tagName)) === 'SELECT') await adder.selectOption({ index: 1 })
          else (await adder.focus(), await page.keyboard.type(/path/.test(k) ? 'src' : 'ok'), await page.keyboard.press('Enter'))
        } else if (await page.locator(`${field} select`).count()) {
          const taken = await page.evaluate((sc) => [...document.querySelectorAll(`${sc} select`)].map((x) => x.value), scope)
          const option = await page.locator(`${field} select option`).evaluateAll((os, t) => os.map((o) => o.value).find((v) => v && !t.includes(v)), taken)
          await page.selectOption(`${field} select`, option)
        } else {
          await page.focus(`${field} input`)
          await page.keyboard.type(/cwd/.test(k) ? '/tmp' : 'x')
          await page.keyboard.press('Enter')
        }
        // The next change is built on the file this one wrote, so wait for it to land.
        await page.waitForFunction((t) => document.querySelector('[data-testid="yaml-content"]')?.textContent !== t, before)
      }
    }
    // The selector shows the file's value, so it reads the chosen kind only once the engine has analysed the change.
    const chooseKind = async (scope, kind) => {
      await page.selectOption(`${scope} [data-field-key="kind"] select`, kind)
      await page.waitForFunction(([sc, k]) => document.querySelector(`${sc} [data-field-key="kind"] select`)?.value === k, [scope, kind])
      // The engine drops the old kind's keys with the kind change: nothing is left under Advanced.
      assert.equal(await page.locator('[data-testid^="advanced-entry-"]').count(), 0, `${kind}: keys of the previous kind were left behind`)
    }
    const saveAndValidate = async (file, what) => {
      await page.keyboard.press(`${mod}+s`)
      await page.waitForFunction(() => /^Saved/i.test(document.querySelector('[data-testid="doc-state"]')?.textContent || ''))
      assert.deepEqual(validateErrors(file), [], `${what} must validate:\n${fs.readFileSync(file, 'utf8')}`)
    }
    const openKinds = async (file, text, node) => {
      fs.writeFileSync(file, text)
      await stubOpen(file)
      await inGraphMenu('editor-open', 'key')
      await page.waitForSelector(`[data-testid="node-${node}"]`)
      await key('find-step')
      await key(`list-node-${node}`)
      await page.waitForSelector('[data-testid="inspector-node"]')
    }
    await page.click('[data-testid="nav-editor"]')
    let loopKinds = []
    for (let i = 0; i === 0 || i < loopKinds.length; i++) {
      const file = path.join(graphDir, `kinds-loop-${i}.yaml`)
      await openKinds(file, `${producer}edges: []\noutputs: {}\n`, 'build')
      await key('loop-enable')
      await page.waitForSelector('[data-testid="loop-on"]')
      const scope = '[data-testid="section-loop"]'
      loopKinds = await page.locator(`${scope} [data-field-key="kind"] option`).evaluateAll((os) => os.map((o) => o.value).filter(Boolean))
      assert.ok(loopKinds.length >= 3, `the loop offers every kind: ${loopKinds}`)
      // Two string Gate inputs fed by the producer, beside the starter's json input, so any kind can find the inputs it takes.
      for (const [name, from] of [['s1', 'stdout'], ['s2', 'stderr']]) {
        await page.focus('[data-testid="loop-on"] form input')
        await page.keyboard.type(name)
        await page.selectOption('[data-testid="loop-on"] form select', 'string')
        await page.keyboard.press('Enter')
        await page.waitForSelector(`[data-testid="loop-on"] li:has-text("${name}")`)
        await page.selectOption('[data-testid="binding-from"]', `candidate.outputs.${from}`)
        await page.selectOption('[data-testid="binding-to"]', `gate.inputs.${name}`)
        // In the list, not in the choices above it: those name the input before it is bound.
        if (name === 's1') await page.waitForSelector('[data-testid="loop-bindings"] li:has-text("gate.inputs.s1")')
      }
      // Chosen while the last binding may still be unanswered: both must reach the file (#535).
      await chooseKind(scope, loopKinds[i])
      await page.waitForSelector('[data-testid="loop-bindings"] li:has-text("gate.inputs.s2")')
      await fillMissing(scope)
      await saveAndValidate(file, `a loop with a ${loopKinds[i]} Gate`)
      assert.ok(fs.readFileSync(file, 'utf8').includes(`kind: ${loopKinds[i]}`))
      await inGraphMenu('editor-close')
    }
    let gateKinds = []
    for (let i = 0; i === 0 || i < gateKinds.length; i++) {
      const file = path.join(graphDir, `kinds-gate-${i}.yaml`)
      await openKinds(file, standalone, 'chk')
      const scope = '[data-testid="section-execution"]'
      gateKinds = await page.locator(`${scope} [data-field-key="kind"] option`).evaluateAll((os) => os.map((o) => o.value).filter(Boolean))
      assert.ok(gateKinds.length >= 3, `the standalone Gate offers every kind: ${gateKinds}`)
      await chooseKind(scope, gateKinds[i])
      await fillMissing(scope)
      await saveAndValidate(file, `a standalone ${gateKinds[i]} Gate`)
      assert.ok(fs.readFileSync(file, 'utf8').includes(`kind: ${gateKinds[i]}`))
      await inGraphMenu('editor-close')
    }
    await page.click('[data-testid="nav-inbox"]')

    // R0 shell: deferred surfaces are inert.
    // roadmap: F2.5j-AC1
    assert.equal(await page.isVisible('[data-testid="nav-projects"]'), false)
    await page.click('[data-testid="side-later-toggle"]')
    assert.equal(await page.getAttribute('[data-testid="nav-projects"]', 'aria-disabled'), 'true')
    for (const id of ['projects', 'runners', 'docs']) await page.click(`[data-testid="nav-${id}"]`, { force: true })
    assert.equal(await page.isVisible('[data-testid="inbox"]'), true, 'a disabled entry must not navigate')
    assert.match(await page.textContent('[data-testid="nav-runs"]'), /Runs/)
    assert.match(await page.textContent('[data-testid="profile"]'), /^Local user\s*Local$/)
    assert.equal(await page.isVisible('[data-testid="nav-approvals"]'), true)

    // roadmap: F2.5j-AC4
    await page.click('[data-testid="side-toggle"]')
    await page.waitForSelector('.side-panel', { state: 'hidden' }) // after the slide
    assert.equal(await page.isVisible('[data-testid="nav-inbox"]'), true, 'the icon rail stays')
    await page.reload()
    await page.waitForSelector('[data-testid="nav-inbox"]')
    assert.equal(await page.isVisible('.side-panel'), false, 'the collapsed menu survives a reload')
    await page.click('[data-testid="side-toggle"]')
    assert.equal(await page.isVisible('.side-panel'), true, 'the side menu is open again')

    // roadmap: F2.5c-AC4
    // F2.5c profile menu in the real app: Appearance paints the theme at once and keeps it after a reload.
    stepReached('F2.5c profile menu')
    await page.click('[data-testid="profile"]')
    await page.waitForSelector('[data-testid="profile-menu"]')
    await page.click('[data-testid="profile-appearance"]')
    await page.click('[data-testid="profile-theme-light"]')
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), 'light')
    await page.keyboard.press('Escape')
    await page.waitForSelector('[data-testid="profile-menu"]', { state: 'detached' })
    await page.reload()
    await page.waitForSelector('[data-testid="profile"]')
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), 'light', 'the theme choice survives a reload')
    await page.click('[data-testid="profile"]')
    await page.click('[data-testid="profile-appearance"]')
    await page.click('[data-testid="profile-theme-dark"]')
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), 'dark')
    // roadmap: F2.5c-AC8
    await page.click('[data-testid="profile-about"]')
    await page.waitForSelector('[data-testid="about-dialog"]')
    await page.waitForFunction(() => /\d/.test(document.querySelector('[data-testid="about-engine"]')?.textContent ?? ''))
    await page.keyboard.press('Escape')
    await page.waitForSelector('[data-testid="about-dialog"]', { state: 'detached' })
    // roadmap: F2.5c-AC9
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+/' : 'Control+/')
    await page.waitForSelector('[data-testid="shortcuts-dialog"]')
    await page.click('[data-testid="shortcuts-dialog-close"]')
    await page.waitForSelector('[data-testid="shortcuts-dialog"]', { state: 'detached' })
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+,' : 'Control+,')
    await page.waitForSelector('[data-testid="settings-theme-dark"][aria-pressed="true"]')
    await page.click('[data-testid="settings-theme-system"]')
    await page.click('[data-testid="nav-inbox"]')
    await page.click('[data-testid="nav-runs"]')

    // 1. Run: two branches in parallel, one red -> retry, then a human gate.
    stepReached('1. run')
    await startDemo(app, page)
    await waitStatus(page, 'approve', 'waiting_human')
    assert.equal(await status(page, 'fast'), 'succeeded')
    assert.equal(await status(page, 'flaky'), 'succeeded')
    assert.equal(await status(page, 'apply'), 'pending')
    assert.equal(await runStatus(page), 'running')
    assert.equal(await page.textContent('[data-testid="approvals-badge"]'), '1')
    await shot(page, '1-waiting-for-human')

    // roadmap: F2.5g-AC4
    // F2.5g: the verdict names the waiting step; Stop is offered on a running run (ADR-0079).
    assert.match(await page.textContent('[data-testid="run-status"]'), /Waiting for you: approve/)
    assert.equal(await page.getAttribute('[data-testid="run-stop"]', 'aria-disabled'), null)

    // 2. Only the failing node was retried; its red check has reason + evidence.
    // roadmap: F2.5g-AC2
    stepReached('2. retry evidence')
    await openAttempt(page, 'flaky', 2)
    const attempt = page.locator('[data-testid="attempt"]')
    assert.equal(await attempt.count(), 1)
    assert.match(await page.textContent('[data-testid="ri-told"]'), /Accepted/)
    await openAttempt(page, 'flaky', 1)
    // roadmap: F2.7-AC1
    assert.match(await page.textContent('[data-testid="ri-check-reason"]'), /predicate mismatch/)
    assert.match(await page.textContent('[data-testid="ri-told"]'), /So attempt 2 was told/)
    await openAttempt(page, 'flaky', 2)
    // roadmap: F2.7 (node detail facts and changed files)
    // Facts and changed files render for a finished node; a Shell producer is "not observed", never "0 files".
    await page.click('[data-testid="tab-facts"]')
    const flakyFacts = await page.textContent('[data-testid="node-facts"]')
    assert.match(flakyFacts, /Node run/)
    assert.doesNotMatch(await page.textContent('[data-testid="fact-duration"]'), /running|unknown/)
    assert.match(await page.textContent('[data-testid="files-not-observed"]'), /Shell/)
    await page.click('[data-testid="tab-activity"]')
    assert.match(await page.textContent('[data-testid="activity-none"]'), /not recorded/)
    // roadmap: F2.7 (Data tab, recording off): every value reads "not recorded" with one link to Settings.
    await page.click('[data-testid="tab-data"]')
    await page.waitForSelector('[data-testid="data-output"] [data-testid="data-state"][data-state="not_recorded"]')
    assert.match(await page.textContent('[data-testid="data-output"]'), /json/)
    assert.equal(await page.locator('[data-testid="data-open-settings"]').count(), 1)
    await page.click('[data-testid="tab-summary"]')
    // roadmap: F2.5g-AC5
    // "Graph, timeline and events": the live graph with its view switch, the F2.6 overview and the event log.
    await page.click('[data-testid="ri-overview"]')
    await page.waitForSelector('[data-testid="graph-map"]')
    // R3 motion: the flowing edge stops under reduced motion (the run still waits for a person).
    assert.equal(await page.locator('.react-flow__edge').count(), 3)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    assert.equal(await page.evaluate(() => [...document.querySelectorAll('.react-flow__edge.animated path')].every((p) => getComputedStyle(p).animationName === 'none')), true)
    await page.emulateMedia({ reducedMotion: 'no-preference' })
    await page.click('[data-testid="view-yaml"]')
    assert.match(await page.textContent('[data-testid="graph-yaml"]'), /demo-vertical/)
    assert.equal(await page.locator('[data-testid="graph-map"]').count(), 0)
    await page.click('[data-testid="view-split"]')
    await page.waitForSelector('[data-testid="graph-map"]')
    assert.equal(await page.locator('[data-testid="graph-yaml"]').count(), 1)
    await page.click('[data-testid="view-map"]')
    // A map node opens that step in the inspector.
    await page.click('[data-testid="node-fast"]')
    assert.match(await page.textContent('[data-testid="node-panel"]'), /Ran and succeeded/)
    await page.click('[data-testid="ri-overview"]')
    // F2.6: a running run without a failure has no outcome card; a timeline row opens its step; the Retried filter leaves flaky.
    stepReached('F2.6 run inspector')
    assert.equal(await page.locator('[data-testid="run-outcome"]').count(), 0)
    assert.match(await page.textContent('[data-testid="critical-path-nodes"]'), /approve/)
    await page.click('[data-testid="timeline-row-fast"]')
    assert.equal(await page.getAttribute('[data-testid="ri-step-fast"] > button', 'aria-current'), 'step')
    await page.click('[data-testid="ri-overview"]')
    await page.click('[data-testid="nodes-retried"]')
    assert.equal(await page.locator('[data-testid="node-apply"][data-dimmed="true"]').count(), 1)
    assert.equal(await page.locator('[data-testid="timeline-row-flaky"]').count(), 1)
    assert.equal(await page.locator('[data-testid="timeline-row-fast"]').count(), 0)
    await page.click('[data-testid="nodes-all"]')
    await shot(page, '2-attempts-reason-evidence')

    // R2: run summary, timeline and event log come from the event stream.
    assert.match(await page.textContent('[data-testid="run-summary"]'), /Wall clock/)
    // roadmap: F3.10a-AC3 (both token figures; this graph has no Agent step)
    assert.match(await page.textContent('[data-testid="run-summary"]'), /Input tokens\s*not applicable[\s\S]*Output tokens\s*not applicable/)
    assert.match(await page.textContent('[data-testid="run-summary"]'), /Retries\s*1/)
    assert.equal(await page.locator('[data-testid="run-timeline"] .tl-row').count(), 3)
    assert.match(await page.textContent('[data-testid="event-log"]'), /approval_requested/)
    await page.click('[data-testid="events-human"]')
    assert.doesNotMatch(await page.textContent('[data-testid="event-log"]'), /node_started/)
    await page.click('[data-testid="events-all"]')

    // roadmap: F2.5b-AC5
    // The Approvals screen lists the pending gate too; the decision is taken in the Inbox.
    await page.click('[data-testid="nav-approvals"]')
    await page.waitForSelector('[data-testid="approval-card"]')
    await shot(page, '3-approvals-inbox')
    // The Inbox queues the pending approval and offers the decision in place.
    await page.click('[data-testid="nav-inbox"]')
    await page.waitForSelector('[data-testid="inbox-item"][data-kind="approval"]')
    assert.equal(await page.locator('[data-testid="inbox-item"][data-kind="approval"]').count(), 1)
    // The run is running, but it waits for that approval, so it is queued once: as the approval.
    assert.equal(await page.locator('[data-testid="inbox-item"][data-kind="running"]').count(), 0)
    assert.equal(await page.locator('[data-testid="inbox-recent"] .s-b').count() >= 1, true)
    assert.equal(await page.isVisible('[data-testid="inbox-detail"][data-kind="approval"] >> [data-testid="inbox-approve"]'), true)

    // 3. The graph stops at the human gate until Approve is clicked (here, in the Inbox).
    stepReached('3. human gate')
    await page.fill('[data-testid="inbox-decide"] input', 'ship it')
    await page.click('[data-testid="inbox-approve"]')
    // The decision shows once approval_decided arrives; the item stays open and queued, dimmed.
    await page.waitForSelector('[data-testid="inbox-decided"]')
    assert.match(await page.textContent('[data-testid="inbox-decided"]'), /Approved/)
    await page.waitForSelector('[data-testid="inbox-item"].done')
    // The row survives the poll that drops the approval from GET /approvals (the badge goes with it).
    await page.waitForFunction(async () => (await window.tarmind.request('GET', '/approvals')).body.approvals.length === 0)
    // Held: the Inbox's own list no longer has it, the row stays because its decision was taken and recorded here.
    await page.waitForSelector('[data-testid="inbox-item"].done[data-held="true"]', { timeout: 10000 })
    assert.equal(await page.locator('[data-testid="inbox-item"][data-kind="approval"]').count(), 1)
    assert.match(await page.textContent('[data-testid="inbox-item"][data-held="true"]'), /Approved/)
    await shot(page, '3b-inbox-decided')
    await page.click('[data-testid="nav-approvals"]')
    await page.waitForSelector('[data-testid="no-approvals"]')
    await page.click('[data-testid="nav-runs"]')
    await page.click('[data-testid="run-row"]')
    await waitStatus(page, 'apply', 'succeeded')
    await waitRunStatus(page, 'succeeded')
    assert.match(await page.textContent('[data-testid="run-status"]'), /Finished: all 4 steps succeeded/)
    await openStep(page, 'approve')
    assert.match(await page.textContent('[data-testid="decision"]'), /approved.*ship it/i)
    await shot(page, '4-succeeded')
    await page.click('[data-testid="ri-overview"]')
    const finishedEvents = await page.textContent('[data-testid="event-count"]')

    // roadmap: F2.5f-AC3
    // F2.3 E6 through the Settings switch: it saves at once to the main-process file
    // read at start, keeps an unsaved names draft as typed, and keeps keyboard focus.
    // The runs above were not recorded; the ones after the restart below are.
    stepReached('F2.3 E6 Record run values')
    const recordingFile = path.join(work, 'user', 'recording.json')
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-recording"]')
    await page.waitForSelector('[data-testid="values-record"]:not([disabled])')
    await page.fill('[data-testid="values-redact-env"]', 'NOT_SAVED_YET')
    assert.equal(await page.isVisible('[data-testid="values-unsaved"]'), true)
    await page.focus('[data-testid="values-record"]')
    await page.keyboard.press('Space')
    await page.waitForSelector('[data-testid="values-saved"]')
    assert.equal(await page.isChecked('[data-testid="values-record"]'), true)
    assert.deepEqual(JSON.parse(fs.readFileSync(recordingFile, 'utf8')), { version: 1, enabled: true, redactEnv: [], diffs: false, shellLogs: false, resumable: false })
    assert.equal(await page.inputValue('[data-testid="values-redact-env"]'), 'NOT_SAVED_YET', 'a toggle must not discard a typed draft')
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'values-record', 'focus stays on the switch')
    await page.fill('[data-testid="values-redact-env"]', 'not a name!')
    await page.click('[data-testid="values-save"]')
    await page.waitForSelector('[data-testid="values-invalid"]')
    assert.deepEqual(JSON.parse(fs.readFileSync(recordingFile, 'utf8')).redactEnv, [], 'an invalid name is not saved')
    // Panes keep the recording draft; the breadcrumb names the pane; choosing
    // Settings in the sidebar opens the main pane again without losing the draft.
    await page.fill('[data-testid="values-redact-env"]', 'KEPT_DRAFT')
    await page.click('[data-testid="connection-indicator"]')
    await page.waitForSelector('#agent-popover [data-testid="agent-choose-codex"]')
    await page.keyboard.press('Escape')
    await page.waitForSelector('#agent-popover', { state: 'hidden' })
    assert.equal(await page.inputValue('[data-testid="values-redact-env"]'), 'KEPT_DRAFT')
    await page.click('[data-testid="settings-nav-agents"]')
    await page.waitForSelector('[data-testid="settings-agents"]')
    assert.match(await page.textContent('.topbar'), /Settings\s*\/?\s*Agents/)
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-recording"]')
    await page.waitForSelector('[data-testid="values-redact-env"]')
    assert.match(await page.textContent('.topbar'), /Recording/)
    assert.equal(await page.inputValue('[data-testid="values-redact-env"]'), 'KEPT_DRAFT')
    // Choosing a group in the section list moves focus to its heading.
    await page.click('[data-testid="settings-nav-engine"]')
    await page.waitForFunction(() => document.activeElement?.id === 'st-engine-h')
    assert.equal(await page.getAttribute('[data-testid="settings-nav-engine"]', 'aria-current'), 'true')
    // Scroll cannot switch settings pages.
    await page.click('[data-testid="settings-nav-general"]')
    await page.waitForSelector('#st-general')
    assert.equal(await page.locator('#st-engine, #st-recording').count(), 0)
    await closeApp(app, 'settings: restart after Record run values')

    // roadmap: F2.9-AC1, F2.5-AC2
    // 4. History survives an application restart and the map is rebuilt from events.
    stepReached('4. history after restart')
    ;({ app, page } = await launch())
    // After Skip, a relaunch opens the Inbox, not the welcome screen.
    await page.waitForSelector('[data-testid="inbox"]')
    assert.equal(await page.isVisible('[data-testid="welcome"]'), false)
    // R3 keyboard: the first Tab stop is the skip link; Enter moves focus into the content.
    await page.keyboard.press('Tab')
    assert.equal(await page.evaluate(() => document.activeElement?.className), 'skip-link')
    await page.keyboard.press('Enter')
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'content')
    // Disabled entries are not tab stops; enabled navigation entries are real buttons.
    assert.equal(await page.evaluate(() => [...document.querySelectorAll('.nav.disabled')].every((n) => n.tabIndex < 0 && n.tagName === 'DIV')), true)
    await page.click('[data-testid="nav-runs"]')
    await page.waitForSelector('[data-testid="run-row"]')
    assert.equal(await page.locator('[data-testid="run-row"]').count(), 4, "the demo run and the three runs started from the editor")
    // roadmap: F2.9-AC2
    assert.match(await page.textContent('[data-testid="run-row"]'), /Succeeded/)
    await page.click('[data-testid="run-row"]')
    await waitStatus(page, 'apply', 'succeeded')
    await waitRunStatus(page, 'succeeded')
    await page.click('[data-testid="ri-overview"]')
    assert.equal(await page.textContent('[data-testid="event-count"]'), finishedEvents)
    // Summary, timeline and event log are rebuilt from the stored events too.
    assert.match(await page.textContent('[data-testid="run-summary"]'), /Wall clock/)
    assert.match(await page.textContent('[data-testid="event-log"]'), /run_finished/)
    // Both attempts are rebuilt from the stored events (one row each).
    assert.equal(await page.locator('[data-testid="ri-step-flaky"] [data-testid^="ri-attempt-"]').count(), 2)
    // roadmap: F2.7 (the same node detail after a restart, from stored events)
    await openAttempt(page, 'flaky', 2)
    await page.click('[data-testid="tab-facts"]')
    assert.equal(await page.textContent('[data-testid="node-facts"]'), flakyFacts)
    assert.match(await page.textContent('[data-testid="files-not-observed"]'), /Shell/)
    await shot(page, '5-after-restart')

    // roadmap: F2.10-AC2
    // 5. Reject: the run fails, the dependent node is skipped.
    stepReached('5. reject')
    await startDemo(app, page)
    await waitStatus(page, 'approve', 'waiting_human')
    await openStep(page, 'approve')
    await page.click('[data-testid="approval-box"] button.danger')
    await waitRunStatus(page, 'failed')
    assert.equal(await status(page, 'approve'), 'failed')
    assert.equal(await status(page, 'apply'), 'skipped')
    await shot(page, '6-rejected')
    await shot(page, '6-rejected')

    // roadmap: F2.3-AC1
    // F2.3 E5b.2: the edge inspector shows what the engine recorded on an edge, from the store, in the editor.
    stepReached('F2.3 E5b.2 edge values')
    const valuesGraph = path.join(graphDir, 'values.yaml')
    fs.writeFileSync(valuesGraph, original)
    const stateOf = (s) => page.waitForSelector(`[data-testid="edge-value-state"][data-state="${s}"]`)
    const textNow = () => page.textContent('[data-testid="edge-value-text"]')
    const edgeKey = async (from) => {
      await page.focus(`[data-testid="binding-select"][data-from="${from}"]`)
      await page.keyboard.press('Enter')
    }
    const openForValues = async (file) => {
      await stubOpenDialog(app, file)
      await page.click('[data-testid="nav-editor"]')
      await inGraphMenu('editor-open')
      await page.waitForSelector('[data-testid="binding-row"]')
    }
    await openForValues(valuesGraph)
    await edgeKey('fast.outputs.stdout')
    await stateOf('value')
    assert.equal(await textNow(), 'fast branch done')
    assert.match(await page.textContent('[data-testid="edge-recording-hint"]'), /This session records run values/)
    await edgeKey('flaky.outputs.json')
    await page.waitForFunction(() => /"ready": true/.test(document.querySelector('[data-testid="edge-value-text"]')?.textContent ?? ''))
    assert.equal(await page.getAttribute('[data-testid="edge-value-formatted"]', 'aria-pressed'), 'true', 'JSON opens formatted')
    const formatted = await textNow()
    await page.click('[data-testid="edge-value-raw"]')
    assert.equal(await textNow(), '{"ready":true}\n', 'the raw view is the recorded text')
    // Copy is an explicit click, writes exactly the displayed text and is announced.
    await page.click('[data-testid="edge-value-copy"]')
    await page.waitForFunction(() => /Copied/.test(document.querySelector('[data-testid="edge-value-copy-status"]')?.textContent ?? ''))
    assert.equal(await clipboardText(app, 'edge values: copy the raw value'), '{"ready":true}\n')
    await page.click('[data-testid="edge-value-formatted"]')
    await page.click('[data-testid="edge-value-copy"]')
    await page.waitForFunction(() => /Copied/.test(document.querySelector('[data-testid="edge-value-copy-status"]')?.textContent ?? ''))
    assert.equal(await clipboardText(app, 'edge values: copy the formatted value'), formatted)
    await shot(page, '11-edge-values')
    // The canvas path: clicking an edge selects it and opens the same inspector.
    await page.locator('.react-flow__edge').first().dispatchEvent('click')
    await page.waitForSelector('[data-testid="edge-inspector"]')
    // A run recorded with the switch off says "not recorded" for both edges, never an empty value.
    const runChoices = await page.$$eval('[data-testid="value-picker-select"] option', (os) => os.map((o) => ({ value: o.value, text: o.textContent })))
    const unrecorded = runChoices.filter((o) => !/different version/.test(o.text))[1]
    assert.ok(unrecorded, 'an older run of the same version exists')
    await page.selectOption('[data-testid="value-picker-select"]', unrecorded.value)
    await stateOf('not_recorded')
    await edgeKey('fast.outputs.stdout')
    await stateOf('not_recorded')
    assert.equal(await page.locator('[data-testid="edge-value-text"]').count(), 0)
    // A run of another graph version shows no value until it is confirmed, and then says whose it is.
    const changed = path.join(graphDir, 'values-changed.yaml')
    fs.writeFileSync(changed, original.replace('fast branch done', 'fast branch done again'))
    await inGraphMenu('editor-close')
    await openForValues(changed)
    await edgeKey('fast.outputs.stdout')
    await stateOf('different_version')
    await page.selectOption('[data-testid="value-picker-select"]', runChoices[0].value)
    await page.waitForSelector('[data-testid="value-picker-confirm-button"]')
    assert.equal(await page.locator('[data-testid="edge-value-text"]').count(), 0, 'nothing is shown before the confirmation')
    await page.click('[data-testid="value-picker-confirm-button"]')
    await stateOf('value')
    assert.equal(await textNow(), 'fast branch done')
    assert.match(await page.textContent('[data-testid="edge-value-heading"]'), /different version/)
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')
    // Restart: the same values come back from the run store.
    await closeApp(app, 'edge values: restart')
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
    await openForValues(valuesGraph)
    await edgeKey('fast.outputs.stdout')
    await stateOf('value')
    assert.equal(await textNow(), 'fast branch done', 'replay equals live')
    // Keyboard only: from an edge row, the value region is a labelled, bounded, scrollable stop.
    // In the editor v2 panel the edge inspector sits above the Bindings rows, so it is reached backwards.
    await page.focus('[data-testid="binding-select"][data-from="fast.outputs.stdout"]')
    let reached = false
    for (let i = 0; i < 40 && !reached; i++) {
      await page.keyboard.press('Shift+Tab')
      reached = await page.evaluate(() => document.activeElement?.getAttribute('data-testid') === 'edge-value-region')
    }
    assert.ok(reached, 'the value region is reachable with the keyboard')
    assert.deepEqual(
      await page.evaluate(() => { const r = document.activeElement; const c = getComputedStyle(r); return [r.getAttribute('role'), r.tabIndex, c.overflowY, c.maxHeight !== 'none', !!r.getAttribute('aria-label')] }),
      ['region', 0, 'auto', true, true],
    )
    await page.keyboard.press('PageDown')
    await inGraphMenu('editor-close')
    await page.click('[data-testid="nav-inbox"]')

    // #56: New run chooses the graph in the native dialog and holds only a grant. It starts the run
    // from the saved file, only while that holds the graph it showed, and the renderer cannot send a path at all.
    const say = (word) => `schema_version: 0\nid: newrun\ninputs: {}\nnodes:\n  say:\n    type: shell\n    config: {command: /usr/bin/printf, args: ["${word}\\n"]}\nedges: []\noutputs: {}\n`
    const chosen = path.join(graphDir, 'new-run.yaml')
    fs.writeFileSync(chosen, say('first'))
    await stubOpenDialog(app, chosen)
    await page.click('[data-testid="nav-new"]')
    assert.equal(await page.locator('[data-testid="graph-path"]').count(), 0, 'New run has no field for a path')
    await page.click('[data-testid="choose"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run')
    assert.equal(await page.textContent('[data-testid="graph-label"]'), 'new-run.yaml')
    assert.equal((await page.content()).includes(work), false, 'the page never shows the path')
    // The file is saved again after it was chosen and checked: that graph was not shown, so the start is
    // refused and creates no run (ADR-0021). The file is checked again, and the next start runs its saved bytes.
    fs.writeFileSync(chosen, say('second'))
    await page.click('[data-testid="run"]')
    await page.waitForSelector('[data-testid="start-error"]')
    assert.match(await page.textContent('[data-testid="start-error"]'), /the graph file changed since it was shown/)
    assert.equal((await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs.filter((r) => r.graph_id === 'newrun').length, 0, 'a refused start creates no run')
    await page.waitForFunction(() => document.querySelector('[data-testid="run"]')?.disabled === false)
    await page.click('[data-testid="run"]')
    await waitRunStatus(page, 'succeeded', 20000)
    const listed = (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs
    const started = listed.filter((r) => r.graph_id === 'newrun')
    assert.equal(started.length, 1)
    const detail = await page.evaluate((id) => window.tarmind.request('GET', `/runs/${id}`), started[0].run_id)
    assert.ok(detail.body.graph.includes('second') && !detail.body.graph.includes('first'), 'the run used the saved bytes of the chosen file')
    // A path is refused by main before it reaches the engine, on both routes, in any key spelling.
    for (const [route, body] of [['/runs', { graph_path: chosen, inputs: [] }], ['/runs', { GRAPH_PATH: chosen }], ['/graphs/validate', { path: chosen }]]) {
      const refusedBody = await page.evaluate(([r, b]) => window.tarmind.request('POST', r, b), [route, body])
      assert.equal(refusedBody.status, 400, `${route} ${Object.keys(body)}`)
      assert.equal(refusedBody.body.error.message, 'body not allowed')
    }
    const afterRefusals = (await page.evaluate(() => window.tarmind.request('GET', '/runs'))).body.runs
    assert.equal(afterRefusals.length, listed.length, 'a refused path starts no run')

    // roadmap: F2.5i-AC6
    // F2.5i: with no run active, Settings saves the default max concurrency 1; main writes execution.json
    // and restarts the engine with --max-concurrency 1, so New run starts at 1 with both buttons at their
    // bound and the run records run_started.max_concurrency 1.
    stepReached('F2.5i max concurrency')
    const executionFile = path.join(work, 'user', 'execution.json')
    assert.equal(fs.existsSync(executionFile), false, 'nothing is saved before the field is used')
    await page.click('[data-testid="nav-settings"]')
    await page.click('[data-testid="settings-nav-execution"]')
    await page.waitForSelector('[data-testid="settings-concurrency-down"]:not([disabled])')
    assert.equal(await page.textContent('[data-testid="settings-concurrency-value"]'), '2', 'no saved value: the serve default')
    await page.click('[data-testid="settings-concurrency-down"]')
    await page.waitForSelector('[data-testid="concurrency-restarted"]', { timeout: 20000 })
    assert.equal(await page.textContent('[data-testid="concurrency-restarted"]'), 'Applied: the engine restarted.')
    assert.equal(await page.textContent('[data-testid="settings-concurrency-value"]'), '1')
    assert.deepEqual(JSON.parse(fs.readFileSync(executionFile, 'utf8')), { version: 1, maxConcurrency: 1 })
    if (!win) assert.equal(fs.statSync(executionFile).mode & 0o777, 0o600)
    await stubOpenDialog(app, chosen)
    await page.click('[data-testid="nav-new"]')
    await page.click('[data-testid="choose"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="preflight-status"]')?.textContent === 'Ready to run', null, { timeout: 15000 })
    await page.waitForFunction(() => document.querySelector('[data-testid="nr-conc-value"]')?.textContent === '1')
    assert.equal(await page.isDisabled('[data-testid="nr-conc-down"]'), true, 'minus is at 1')
    assert.equal(await page.isDisabled('[data-testid="nr-conc-up"]'), true, 'plus is at the configured limit')
    await page.click('[data-testid="run"]')
    await waitRunStatus(page, 'succeeded', 20000)
    await page.click('[data-testid="ri-overview"]')
    await page.waitForFunction(() => document.querySelector('[data-testid="run-concurrency"]')?.textContent === '1')
    // Restore the serve default (2) for the steps below; there is no reset action, so 2 is saved
    // (spec non-goal: "saving 2 has the same effect"). A one-core runner cannot go above 1 and keeps it.
    const { cores } = await page.evaluate(() => window.tarmind.executionSettings())
    if (cores >= 2) {
      await page.click('[data-testid="nav-settings"]')
      await page.click('[data-testid="settings-nav-execution"]')
      await page.click('[data-testid="settings-concurrency-up"]:not([disabled])')
      // Settings may still show the first save's notice: wait until this save is answered (not busy).
      await page.waitForFunction(() => document.querySelector('[data-testid="settings-concurrency-value"]')?.textContent === '2' && !!document.querySelector('[data-testid="concurrency-restarted"]') && document.querySelector('[data-testid="settings-concurrency-down"]')?.disabled === false, null, { timeout: 20000 })
      assert.deepEqual(JSON.parse(fs.readFileSync(executionFile, 'utf8')), { version: 1, maxConcurrency: 2 })
      assert.deepEqual(await page.evaluate(() => window.tarmind.executionSettings()), { saved: 2, file: 'ok', cores, used: 2, clamped: false, pending: false })
    }

    // roadmap: F2.14-AC5, F2.14-AC8 (the cancel step), F2.14-AC10
    // ADR-0079: an Agent run cancelled from the run inspector. The fake Claude Code CLI answers the
    // capability probes, then ignores SIGTERM and starts a grandchild that ignores it too, so the
    // engine has to force the tree after the grace. No provider, no network.
    if (!win) await cancelAgentRun(app, page, graphDir)
    if (!win) ({ app, page } = await keptShellLog(app, page, graphDir))

    // roadmap: F2.14-AC1, F2.14-AC4, F2.14-AC6, F2.14-AC8
    if (!win) ({ app, page } = await agentRunToSuccess(app, page, graphDir))
    if (!win) ({ app, page } = await loginShellKeys(app, page))
    if (!win) ({ app, page } = await repositoryList(app, page, graphDir))
    if (!win) ({ app, page } = await resumeInterrupted(app, page, graphDir))

    ;({ app, page } = await unsavedOnLeave(app, page, graphDir))
    // A fresh app: unsavedOnLeave ends on a page with its own dialog stubs.
    await closeApp(app, 'engine stops: restart the app')
    ;({ app, page } = await launch())
    await page.waitForSelector('[data-testid="inbox"]')
    await engineStops(app, page, graphDir)

    // 6. If the engine dies mid-run the UI says the connection was lost and keeps
    //    the last events it received; it must not invent a run status.
    stepReached('6. connection lost')
    await startDemo(app, page)
    await waitStatus(page, 'approve', 'waiting_human')
    // SIGKILL simulates a crash (SIGTERM would be a graceful, complete shutdown).
    // Only the sidecar this app started is killed: it is the engine child of the Electron main process.
    process.kill(sidecarPid(app), 'SIGKILL')
    await page.waitForSelector('[data-testid="connection-lost"]', { timeout: 15000 })
    assert.equal(await runStatus(page), 'lost')
    assert.match(await page.textContent('[data-testid="run-status"]'), /Connection lost/)
    assert.equal(await status(page, 'approve'), 'waiting_human')
    assert.equal(await status(page, 'apply'), 'pending')
    assert.equal(await page.locator('[data-testid="approval-box"] button.primary').isDisabled(), true)
    await shot(page, '7-connection-lost')
    // The inspector is full-bleed (F2.5g); the global bar of the next screen says the engine is gone.
    await page.click('[data-testid="nav-inbox"]')
    await page.waitForFunction(() => /Connection lost/.test(document.querySelector('[data-testid="connection-indicator"]')?.textContent || ''), null, { timeout: 15000 })
    assert.deepEqual(page.external, [], 'no request may leave the app')
    ;({ app, page } = await secondStart(app))
    await noOutboundRequests(app)
    console.log('desktop e2e: OK')
  } catch (err) {
    console.error(`desktop e2e: failed; last step reached: ${lastStep}`)
    throw err
  } finally {
    clearTimeout(watchdog)
    await closeApp(app, 'cleanup: close the app').catch((err) => console.error(err.message))
    fs.rmSync(work, { recursive: true, force: true })
  }
})().catch((err) => {
  console.error(err)
  process.exit(1)
})
