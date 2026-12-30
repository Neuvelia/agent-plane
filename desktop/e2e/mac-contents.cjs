'use strict'
// roadmap: REL1-AC17, REL1-AC18
// node e2e/mac-contents.cjs Tarmind-<version>-<arch>.dmg ...
// For locally built images only. Runs the copied sidecar's version command.
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { createHash } = require('node:crypto')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const asar = require('@electron/asar')
const { checkSidecarVersion } = require('../electron/sidecar.cjs')
const { listFiles } = require('./package-rules.cjs')

const repo = path.resolve(__dirname, '../..')

// Both the smoke and the contents check use the copy someone would install.
// Never recursively remove a mount point, even when detach fails.
async function withMacApp(dmgPath, callback) {
  assert.equal(process.platform, 'darwin', 'a macOS runner is required to mount a DMG')
  const work = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'tarmind-dmg-')))
  const mount = path.join(work, 'volume')
  const app = path.join(work, 'Tarmind.app')
  try {
    execFileSync('hdiutil', ['attach', '-readonly', '-nobrowse', '-mountpoint', mount, path.resolve(dmgPath)])
    try {
      const source = path.join(mount, 'Tarmind.app')
      assert.ok(fs.lstatSync(source).isDirectory(), 'expected a Tarmind.app directory in the DMG')
      assert.equal(fs.readlinkSync(path.join(mount, 'Applications')), '/Applications')
      execFileSync('ditto', [source, app])
    } finally {
      execFileSync('hdiutil', ['detach', mount])
    }
    checkBundlePaths(app)
    return await callback(app)
  } finally {
    fs.rmSync(app, { recursive: true, force: true })
    if (!fs.existsSync(mount)) fs.rmdirSync(work)
  }
}

// Electron 45.8.2 ships the same Chromium notices on both macOS targets.
// Compare both distributions again when upgrading Electron.
const chromiumDigest = 'c53638bf45845d195cc3db2c21163eb4b515e7c8e4dd2d3637881d4be235f1b8'

const licenses = ['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES', 'LICENSE.electron.txt']

// Validate parents first. lstat on a leaf alone still follows directory
// links. Electron frameworks elsewhere in the bundle legitimately use links.
function checkBundlePaths(app) {
  assert.equal(fs.realpathSync(path.dirname(app)), path.dirname(app), 'expected a canonical parent for the app')
  const contents = path.join(app, 'Contents')
  const resources = path.join(contents, 'Resources')
  const mac = path.join(contents, 'MacOS')
  const bin = path.join(resources, 'bin')
  for (const directory of [app, contents, mac, resources, bin]) {
    assert.ok(fs.lstatSync(directory).isDirectory(), `expected a directory inside the app: ${directory}`)
  }
  const files = [
    path.join(contents, 'Info.plist'), path.join(mac, 'Tarmind'), path.join(bin, 'tarmind'),
    ...[...licenses, 'LICENSES.chromium.html', 'app.asar'].map((name) => path.join(resources, name)),
  ]
  for (const file of files) {
    assert.ok(fs.lstatSync(file).isFile(), `expected a regular file inside the app: ${file}`)
  }
}

function checkLicenses(resources, expectedDigest = chromiumDigest) {
  for (const name of licenses) {
    const source = name === 'LICENSE.electron.txt' ? path.join(repo, 'desktop/node_modules/electron/LICENSE') : path.join(repo, name)
    const bundled = fs.readFileSync(path.join(resources, name))
    assert.ok(bundled.equals(fs.readFileSync(source)), `${name} differs from ${source}`)
    if (name === 'THIRD_PARTY_NOTICES') {
      for (const font of ['LICENSE-Geist.txt', 'LICENSE-Geist-Mono.txt']) assert.ok(bundled.includes(`Bundled font: ${font}`), font)
    }
  }
  const chromium = fs.readFileSync(path.join(resources, 'LICENSES.chromium.html'))
  assert.equal(createHash('sha256').update(chromium).digest('hex'), expectedDigest, 'unexpected LICENSES.chromium.html')
}

function checkArchive(resources, version) {
  const archive = path.join(resources, 'app.asar')
  const packaged = JSON.parse(asar.extractFile(archive, 'package.json').toString())
  assert.equal(packaged.version, version, 'app.asar version differs from the DMG name')
  const stray = asar.listPackage(archive).filter((entry) => /\.map$|\.d\.cts$|^\/(src|test|e2e|linux|node_modules|storybook-static|\.storybook)(\/|$)/.test(entry.replaceAll('\\', '/')))
  assert.deepEqual(stray, [], 'unexpected files in app.asar')
}

function run(command, args) {
  return execFileSync(command, args, { encoding: 'utf8' }).trim()
}

async function checkMacApp(app, dmgPath, tools = { run, checkSidecarVersion }) {
  const named = /^Tarmind-(.+)-(arm64|x64)\.dmg$/.exec(path.basename(dmgPath))
  assert.ok(named, `${dmgPath}: expected Tarmind-<version>-<arm64|x64>.dmg`)
  const [, version, arch] = named
  const contents = path.join(app, 'Contents')
  const resources = path.join(contents, 'Resources')
  const sidecar = path.join(resources, 'bin', 'tarmind')
  checkBundlePaths(app)
  tools.run('codesign', ['--verify', '--deep', '--strict', app])
  for (const binary of [path.join(contents, 'MacOS', 'Tarmind'), sidecar]) {
    fs.accessSync(binary, fs.constants.X_OK)
    const actual = tools.run('lipo', ['-archs', binary])
    assert.equal(actual, arch === 'x64' ? 'x86_64' : 'arm64', `${binary} is ${actual}, the DMG is for ${arch}`)
  }
  const bundleVersion = tools.run('plutil', ['-extract', 'CFBundleShortVersionString', 'raw', path.join(contents, 'Info.plist')])
  assert.equal(bundleVersion, version, 'Info.plist version differs from the DMG name')
  checkLicenses(resources, tools.chromiumDigest)
  checkArchive(resources, version)
  const error = await tools.checkSidecarVersion(sidecar, version)
  assert.equal(error, null, error)
}

async function main(files) {
  assert.ok(files.length, 'usage: node e2e/mac-contents.cjs DMG...')
  for (const file of files) {
    await withMacApp(file, async (app) => {
      console.log(`${file}: ${fs.statSync(file).size} bytes`)
      for (const entry of listFiles(app)) console.log(`  ${entry.mode.toString(8).padStart(4, '0')} ${String(entry.size).padStart(10)} Tarmind.app/${entry.path}`)
      await checkMacApp(app, file)
      console.log(`${file}: OK`)
    })
  }
}

module.exports = { withMacApp, checkMacApp }
if (require.main === module) main(process.argv.slice(2)).catch((error) => {
  console.error(error)
  process.exitCode = 1
})
