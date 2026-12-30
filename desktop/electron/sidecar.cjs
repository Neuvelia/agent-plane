'use strict'
// Locates the Go engine binary and, for a packaged app, checks its version
// (REL1 requirements 6 and 7, ADR-0030 decision 5). Pure apart from the one
// `version` process: platform, environment, the existence check and execFile
// are injected so every branch is testable on any host.
const childProcess = require('node:child_process')
const path = require('node:path')

const VERSION_TIMEOUT_MS = 10_000
const VERSION_MAX_BYTES = 4096

// The make target that builds this platform's package.
const packageTarget = (platform) => (platform === 'linux' ? '"make desktop-package-linux"' : '"make desktop-package"')

function binaryName(platform) {
  return platform === 'win32' ? 'tarmind.exe' : 'tarmind'
}

/** A checkout (`npm start`): TARMIND_BIN when set, otherwise bin/tarmind under the repository. */
function resolveSidecar({ platform, repoRoot, env, exists }) {
  const override = env.TARMIND_BIN
  const source = override ? 'TARMIND_BIN' : 'repo'
  const binary = override || path.join(repoRoot, 'bin', binaryName(platform))
  if (exists(binary)) return { path: binary, source }
  const origin = override ? 'TARMIND_BIN points to it' : 'default location'
  return {
    path: binary,
    source,
    error: `engine binary not found at ${binary} (${origin}). Run "make build" to create bin/${binaryName(platform)}, or set TARMIND_BIN to an existing tarmind binary.`,
  }
}

/**
 * A packaged app: only bin/tarmind in its own resources. No environment
 * variable is read, so nothing outside the package can swap its engine, and a
 * missing engine is an error, never a PATH lookup.
 */
function resolvePackagedSidecar({ platform, resourcesPath }, exists) {
  const binary = path.join(resourcesPath, 'bin', binaryName(platform))
  if (exists(binary)) return { path: binary, source: 'resources' }
  return {
    path: binary,
    source: 'resources',
    error: `the engine bundled with this app is missing at ${binary}. The package is incomplete: rebuild it with ${packageTarget(platform)} or install the app again.`,
  }
}

/** The sidecar for this app: `packaged` is Electron's app.isPackaged, never an environment value. */
function locateSidecar({ packaged, resourcesPath, platform, repoRoot, env, exists }) {
  if (packaged) return resolvePackagedSidecar({ platform, resourcesPath }, exists)
  return resolveSidecar({ platform, repoRoot, env, exists })
}

/** The error for an engine version other than the app's, or null when they are equal. */
function versionMismatch({ binary, expected, reported, platform = process.platform }) {
  if (reported === expected) return null
  return `the engine at ${binary} reports version ${reported}, but this app is version ${expected}. The app starts only the engine built with it: rebuild the package with ${packageTarget(platform)} (it stamps the engine with the app's version) or install the app again.`
}

/**
 * Runs `<binary> version` with an empty environment, a 10 s bound and a 4 KiB
 * output cap, then compares its first line with the app's version. Resolves
 * null when they match, otherwise the actionable error; an engine whose
 * version cannot be read is refused too. deps.execFile is replaceable in tests.
 */
function checkSidecarVersion(binary, expected, deps = {}) {
  const execFile = deps.execFile ?? childProcess.execFile
  const unreadable = (reason) => `cannot read the version of the engine at ${binary} (${reason}), so this app will not start it. Install the app again.`
  return new Promise((resolve) => {
    try {
      execFile(binary, ['version'], { env: {}, timeout: VERSION_TIMEOUT_MS, maxBuffer: VERSION_MAX_BYTES, windowsHide: true }, (err, stdout) => {
        if (err) return resolve(unreadable(err.message))
        const reported = String(stdout).split('\n')[0].trim()
        resolve(reported ? versionMismatch({ binary, expected, reported, platform: deps.platform }) : unreadable('empty output'))
      })
    } catch (err) {
      resolve(unreadable(err.message))
    }
  })
}

module.exports = { binaryName, checkSidecarVersion, locateSidecar, resolveSidecar, versionMismatch }
