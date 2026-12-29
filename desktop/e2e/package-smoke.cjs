'use strict'
// Smoke test of a built Linux package (REL1-AC19), without root:
//   xvfb-run -a node e2e/package-smoke.cjs PACKAGE [--version=X.Y.Z]
// It starts the app twice: as a person does, and with an environment that asks
// for no sandbox, which the app must refuse (ADR-0098).
// PACKAGE is a .deb (unpacked with dpkg-deb), an .AppImage (unpacked with
// --appimage-extract; add --mount to run the file itself, which needs FUSE) or
// the directory of an installed app, such as /opt/Tarmind.
//
// A packaged app takes no --inspect switch (its fuses), so the test reads the
// app through Chromium's DevTools port, on loopback, which the test asks for.
// No switch that weakens the sandbox is passed.
const { chromium } = require('playwright')
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const proc = require('./linux-proc.cjs')

const STARTUP_MS = 60_000
const QUIT_MS = 20_000
const REFUSAL_MS = 30_000
// A refused start has no further event, so what must be absent is looked for after this.
const ABSENCE_MS = 3_000
const REFUSAL = /does not start without the Chromium sandbox.*ELECTRON_DISABLE_SANDBOX/
// Switches that take the sandbox from a process. Chromium's own --no-zygote-sandbox
// is not one: it only names the helper that starts processes with their own sandbox.
const SANDBOX_OFF = /^--(no-sandbox|disable-(setuid-|namespace-|seccomp-filter-|gpu-)?sandbox)(=|$)/

// The executable that starts the app, and the directory that holds it.
function unpack(packagePath, work, mount) {
  if (fs.statSync(packagePath).isDirectory()) return { launch: path.join(packagePath, 'tarmind-desktop'), appDir: packagePath }
  if (packagePath.endsWith('.deb')) {
    execFileSync('dpkg-deb', ['-x', packagePath, path.join(work, 'root')])
    const appDir = path.join(work, 'root', 'opt', 'Tarmind')
    return { launch: path.join(appDir, 'tarmind-desktop'), appDir }
  }
  assert.ok(packagePath.endsWith('.AppImage'), 'the package is a .deb, an .AppImage or a directory')
  // The runtime mounts the file and runs AppRun; its directory is known only then.
  if (mount) return { launch: packagePath, appDir: null }
  execFileSync(packagePath, ['--appimage-extract'], { cwd: work, stdio: 'ignore' })
  const appDir = path.join(work, 'squashfs-root')
  return { launch: path.join(appDir, 'AppRun'), appDir }
}

// The person's environment as a fresh account has it. TARMIND_BIN names a
// script that records its start: a packaged app must never run it.
function freshEnv(work) {
  const marker = path.join(work, 'foreign-engine-ran')
  const foreign = path.join(work, 'foreign-engine')
  fs.writeFileSync(foreign, `#!/bin/sh\n: > ${JSON.stringify(marker)}\nexit 1\n`, { mode: 0o755 })
  const env = { ...process.env, HOME: path.join(work, 'home'), XDG_CONFIG_HOME: path.join(work, 'home', '.config'), XDG_CACHE_HOME: path.join(work, 'home', '.cache'), TARMIND_BIN: foreign, TARMIND_STORE_DIR: path.join(work, 'runs') }
  for (const name of ['NODE_OPTIONS', 'SHELL', 'APPDIR', 'APPIMAGE', 'ELECTRON_DISABLE_SANDBOX']) delete env[name]
  fs.mkdirSync(env.HOME)
  return { env, marker }
}

function start(launch, env, work) {
  // Its own process group: cleanup stops exactly what this test started.
  const child = spawn(launch, ['--remote-debugging-port=0', `--user-data-dir=${path.join(work, 'user-data')}`], { env, cwd: work, detached: true, stdio: ['ignore', 'ignore', 'pipe'] })
  let stderr = ''
  const endpoint = new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(`no DevTools port within ${STARTUP_MS} ms:\n${stderr}`)), STARTUP_MS)
    child.stderr.on('data', (chunk) => {
      stderr += chunk
      const found = /DevTools listening on (ws:\/\/127\.0\.0\.1:\d+\/\S+)/.exec(stderr)
      if (found) {
        clearTimeout(timer)
        resolve(found[1])
      }
    })
    child.on('exit', (code, signal) => {
      clearTimeout(timer)
      reject(new Error(`the app exited (${code ?? signal}) before it was ready:\n${stderr}`))
    })
  })
  return { child, endpoint, output: () => stderr }
}

async function until(what, condition, ms) {
  const deadline = Date.now() + ms
  for (;;) {
    const value = await condition()
    if (value) return value
    assert.ok(Date.now() < deadline, `timed out waiting for ${what}`)
    await new Promise((resolve) => setTimeout(resolve, 100))
  }
}

// What the renderer itself sees: the app's version and the engine behind the bridge.
async function readApp(browser) {
  const page = await until('the window', () => browser.contexts()[0]?.pages().find((p) => p.url().endsWith('/dist/index.html')), STARTUP_MS)
  await until('a running engine', async () => (await page.evaluate(() => window.tarmind?.engineState())) === 'running', STARTUP_MS)
  await page.waitForFunction(() => document.querySelector('#root')?.childElementCount > 0)
  const seen = await page.evaluate(async () => ({ appVersion: window.tarmind.appVersion, capabilities: await window.tarmind.request('GET', '/capabilities') }))
  assert.equal(seen.capabilities.status, 200, 'the engine answers through the app')
  return { page, appVersion: seen.appVersion, engineVersion: seen.capabilities.body.engine.version }
}

// The running processes: one engine, the bundled one, listening on loopback
// only, and renderers inside the sandbox.
function checkProcesses(rootPid, appDir, devtoolsPort) {
  const tree = proc.tree(rootPid)
  const engines = tree.filter((p) => p.args.includes('serve'))
  assert.equal(engines.length, 1, `one "serve" process, got ${engines.length}`)
  const exe = proc.exe(engines[0].pid)
  const bundled = appDir ? fs.realpathSync(path.join(appDir, 'resources', 'bin', 'tarmind')) : null
  if (bundled) assert.equal(exe, bundled, 'the engine is the bundled one')
  else assert.match(exe, /\/\.mount_[^/]+\/resources\/bin\/tarmind$/, 'the engine is the one in the mounted AppImage')
  // The engine inherits the socket of the DevTools port this test asked Chromium for.
  const listening = proc.listeners(engines[0].pid).filter((address) => address.port !== devtoolsPort)
  assert.equal(listening.length, 1, `the engine listens once, got ${JSON.stringify(listening)}`)
  for (const p of tree) for (const address of proc.listeners(p.pid)) assert.equal(address.host, '127.0.0.1', `${p.args[0]} listens on ${address.host}`)
  assert.deepEqual(tree.flatMap((p) => p.args).filter((a) => SANDBOX_OFF.test(a)), [], 'no process runs with a sandbox switched off')
  const renderers = tree.filter((p) => p.args.includes('--type=renderer'))
  assert.ok(renderers.length > 0, 'a renderer process')
  for (const r of renderers) assert.equal(proc.seccomp(r.pid), 2, 'the renderer runs under a seccomp filter')
  return { tree, exe, address: listening[0] }
}

// The second start: the environment asks for no sandbox, so the app shows why
// and opens no window, starts no renderer and no engine. Closing its native
// dialog is left to the unit test, which shows that the app then exits with 1.
async function checkRefusal(launch, work) {
  const dir = path.join(work, 'refusal')
  fs.mkdirSync(dir)
  const { env } = freshEnv(dir)
  env.ELECTRON_DISABLE_SANDBOX = '1'
  const app = start(launch, env, dir)
  let browser
  try {
    browser = await chromium.connectOverCDP(await app.endpoint)
    await until('the refusal of an environment that asks for no sandbox', () => REFUSAL.test(app.output()), REFUSAL_MS)
    await new Promise((resolve) => setTimeout(resolve, ABSENCE_MS))
    assert.deepEqual(browser.contexts().flatMap((c) => c.pages()).map((p) => p.url()), [], 'a refused start opens no window')
    const started = proc.tree(app.child.pid).filter((p) => p.args.includes('serve') || p.args.includes('--type=renderer'))
    assert.deepEqual(started.map((p) => p.args.join(' ')), [], 'a refused start runs no engine and no renderer')
    assert.ok(!fs.existsSync(env.TARMIND_STORE_DIR), 'a refused start writes no run store')
  } catch (err) {
    console.error(app.output())
    throw err
  } finally {
    await browser?.close().catch(() => {})
    proc.killGroup(app.child.pid)
  }
}

async function smoke({ packagePath, mount, version }) {
  assert.equal(process.platform, 'linux', 'this smoke test reads /proc')
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'tarmind-package-smoke-'))
  let app
  let browser
  try {
    const { launch, appDir } = unpack(path.resolve(packagePath), work, mount)
    const { env, marker } = freshEnv(work)
    app = start(launch, env, work)
    const endpoint = await app.endpoint
    browser = await chromium.connectOverCDP(endpoint)
    const seen = await readApp(browser)
    const running = checkProcesses(app.child.pid, appDir, Number(new URL(endpoint).port))
    const reported = execFileSync(running.exe, ['version'], { env: {}, encoding: 'utf8' }).split('\n')[0]
    assert.equal(reported, seen.appVersion, 'the bundled engine reports the app version')
    assert.equal(seen.engineVersion, seen.appVersion, 'the running engine reports the app version')
    if (version) assert.equal(seen.appVersion, version)
    assert.ok(!fs.existsSync(marker), 'TARMIND_BIN is ignored by a packaged app')
    // Closing the window is how a person quits: the app and its engine must go.
    await seen.page.evaluate(() => window.close()).catch(() => {})
    await until('the app and its engine to exit', () => running.tree.every((p) => !proc.alive(p.pid)), QUIT_MS)
    await checkRefusal(launch, work)
    console.log(`package smoke: OK - ${path.basename(packagePath)}: version ${seen.appVersion}, engine ${running.exe} on ${running.address.host}:${running.address.port}, ${running.tree.length} processes gone after quitting; a start that asks for no sandbox was refused`)
  } catch (err) {
    if (app) console.error(app.output())
    throw err
  } finally {
    await browser?.close().catch(() => {})
    if (app) proc.killGroup(app.child.pid)
    fs.rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 })
  }
}

function parseArgs(argv) {
  const files = argv.filter((a) => !a.startsWith('--'))
  assert.equal(files.length, 1, 'usage: node e2e/package-smoke.cjs PACKAGE [--mount] [--version=X]')
  return { packagePath: files[0], mount: argv.includes('--mount'), version: argv.find((a) => a.startsWith('--version='))?.slice('--version='.length) }
}

smoke(parseArgs(process.argv.slice(2))).catch((err) => {
  console.error(err.message)
  process.exit(1)
})
