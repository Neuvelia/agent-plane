'use strict'
// roadmap: REL1-AC19
// On a Mac with a desktop session: node e2e/mac-smoke.cjs FILE.dmg [--version=X]
const assert = require('node:assert/strict')
const { execFileSync, spawn } = require('node:child_process')
const { once } = require('node:events')
const fs = require('node:fs')
const path = require('node:path')
const { setTimeout: delay } = require('node:timers/promises')

function freshEnvironment(work) {
  const foreign = path.join(work, 'foreign-engine')
  fs.writeFileSync(foreign, '#!/bin/sh\n: > "$0.ran"\nexit 1\n', { mode: 0o700 })
  return {
    HOME: work, CFFIXED_USER_HOME: work, TMPDIR: work,
    PATH: '/usr/bin:/bin:/usr/sbin:/sbin',
    TARMIND_STORE_DIR: path.join(work, 'runs'), TARMIND_BIN: foreign,
  }
}

// Chromium's debugging pipe carries NUL-delimited JSON on inherited descriptors
// 3 and 4. No TCP debug port, inspector fuse change or app test hook is needed.
async function* messages(stream) {
  let partial = ''
  for await (const chunk of stream.setEncoding('utf8')) {
    const frames = (partial + chunk).split('\0')
    partial = frames.pop()
    for (const frame of frames) yield JSON.parse(frame)
  }
  throw new Error('the app closed its debugging pipe before the smoke completed')
}

function debuggingPipe(child) {
  const replies = messages(child.stdio[4])
  let id = 0
  // Only one call in flight. Ignore unsolicited events.
  return async (method, params = {}, sessionId) => {
    child.stdio[3].write(JSON.stringify({ id: ++id, method, params, sessionId }) + '\0')
    for (;;) {
      const { value } = await replies.next()
      if (value.id !== id) continue
      assert.ok(!value.error, method + ' failed')
      return value.result
    }
  }
}

async function until(description, condition, timeout) {
  const deadline = Date.now() + timeout
  do {
    const value = await condition()
    if (value) return value
    await delay(100)
  } while (Date.now() < deadline)
  throw new Error('timed out waiting for ' + description)
}

async function readApp(call, version) {
  const page = await until('the packaged renderer', async () => {
    const { targetInfos } = await call('Target.getTargets')
    return targetInfos.find((target) => target.type === 'page' && target.url.endsWith('/dist/index.html'))
  }, 30_000)
  const { sessionId } = await call('Target.attachToTarget', { targetId: page.targetId, flatten: true })
  const evaluate = async (expression) => {
    const reply = await call('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }, sessionId)
    assert.ok(!reply.exceptionDetails, 'renderer evaluation failed')
    return reply.result.value
  }
  await until('the UI and running engine', () => evaluate(
    '(async () => !!document.querySelector("#root")?.childElementCount && await window.tarmind?.engineState() === "running")()'
  ), 30_000)
  const seen = await evaluate(`(async () => {
    const response = await window.tarmind.request('GET', '/capabilities')
    return { status: response.status, engine: response.body?.engine?.version, app: window.tarmind.appVersion }
  })()`)
  assert.equal(seen.status, 200, 'the sidecar answers through the renderer bridge')
  assert.ok(seen.app, 'missing app version')
  assert.equal(seen.engine, seen.app, 'the running engine reports the app version')
  if (version) assert.equal(seen.app, version)
  return { targetId: page.targetId, version: seen.app }
}

function lsof(...args) {
  return execFileSync('/usr/sbin/lsof', ['-w', '-nP', '-a', ...args], { encoding: 'utf8', timeout: 5000 })
}

function bundledPid(output, parent) {
  // lsof filtered by the extracted executable's file identity, not argv.
  const processes = output.split('\n').filter((line) => /^[pR]/.test(line))
  assert.match(processes[0] ?? '', /^p[1-9]\d*$/, 'no bundled engine')
  assert.deepEqual(processes.slice(1), ['R' + parent], 'expected one bundled engine parented by this app')
  return Number(processes[0].slice(1))
}

function loopbackListener(output, pid) {
  const fields = output.split('\n').filter((line) => /^[pn]/.test(line))
  assert.equal(fields[0], 'p' + pid, 'wrong listener owner')
  assert.equal(fields.length, 2, 'expected exactly one TCP listener')
  assert.match(fields[1], /^n127\.0\.0\.1:[1-9]\d*$/, 'expected an IPv4 loopback listener')
  return fields[1].slice(1)
}

function gone(pid) {
  try {
    process.kill(pid, 0)
    return false
  } catch (error) {
    if (error.code === 'ESRCH') return true
    throw error
  }
}

async function checkLaunch(child, app, env, version) {
  const call = debuggingPipe(child)
  const seen = await readApp(call, version)
  const binary = path.join(app, 'Contents/Resources/bin/tarmind')
  const pid = bundledPid(lsof('-d', 'txt', '-FpR', binary), child.pid)
  const address = loopbackListener(lsof('-p', String(pid), '-iTCP', '-sTCP:LISTEN', '-Fpn'), pid)
  // Closing the last window triggers app.quit() and the normal stdin shutdown.
  await call('Target.closeTarget', { targetId: seen.targetId })
  await until('the app and sidecar to exit', () => child.exitCode !== null && gone(pid) && gone(-child.pid), 20_000)
  assert.equal(child.exitCode, 0, 'the app must quit cleanly')
  assert.ok(!fs.existsSync(env.TARMIND_BIN + '.ran'), 'the packaged app ran TARMIND_BIN')
  console.log(`macOS smoke OK: ${seen.version}, bundled sidecar ${pid} on ${address}, TARMIND_BIN ignored, app and sidecar exited`)
}

async function smoke(app, work, version) {
  const env = freshEnvironment(work)
  const child = spawn(path.join(app, 'Contents/MacOS/Tarmind'), [
    '--remote-debugging-pipe', '--user-data-dir=' + path.join(work, 'profile'),
  ], { env, cwd: work, detached: true, stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] })
  await once(child, 'spawn')
  const { promise: failure, reject } = Promise.withResolvers()
  const interrupt = () => reject(new Error('packaged smoke interrupted'))
  const timer = setTimeout(() => reject(new Error('timed out checking the packaged app')), 90_000)
  process.once('SIGINT', interrupt)
  process.once('SIGTERM', interrupt)
  child.stdio[3].on('error', reject)
  try {
    await Promise.race([checkLaunch(child, app, env, version), failure])
  } catch (failure) {
    // Never target another Tarmind instance by name. Only this launch owns the group.
    try {
      process.kill(-child.pid, 'SIGKILL')
    } catch (error) {
      if (error.code !== 'ESRCH') throw error
    }
    await until('smoke cleanup', () => gone(-child.pid), 5000)
    throw failure
  } finally {
    clearTimeout(timer)
    process.off('SIGINT', interrupt)
    process.off('SIGTERM', interrupt)
  }
}

async function main([dmg, option, ...extra]) {
  assert.equal(process.platform, 'darwin', 'this smoke test needs macOS')
  assert.ok(dmg?.endsWith('.dmg') && !extra.length && (!option || /^--version=.+$/.test(option)),
    'usage: node e2e/mac-smoke.cjs FILE.dmg [--version=X]')
  const { withMacApp } = require('./mac-contents.cjs')
  // Keep the profile path short for Chromium's Unix domain socket.
  const work = fs.mkdtempSync('/private/tmp/tarmind-smoke-')
  try {
    await withMacApp(dmg, (app) => smoke(app, work, option?.slice('--version='.length)))
  } finally {
    fs.rmSync(work, { recursive: true, force: true, maxRetries: 5 })
  }
}

module.exports = { freshEnvironment, bundledPid, loopbackListener, messages }
if (require.main === module) main(process.argv.slice(2)).catch((error) => {
  console.error(error.message)
  process.exitCode = 1
})
