'use strict'
// Lists what a built Linux package holds and checks it (REL1-AC18, AC17):
//   node e2e/package-contents.cjs PACKAGE.deb|PACKAGE.AppImage...
// Nothing of the package is run, so a package of another architecture can be
// checked. A .deb needs dpkg-deb, an AppImage unsquashfs.
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { findViolations, listFiles, squashfsOffset } = require('./package-rules.cjs')

function extract(file, work) {
  const root = path.join(work, 'root')
  if (file.endsWith('.deb')) {
    execFileSync('dpkg-deb', ['-x', file, root])
    execFileSync('dpkg-deb', ['-e', file, path.join(work, 'control')])
    const listing = execFileSync('dpkg-deb', ['-c', file], { encoding: 'utf8' })
    return { kind: 'deb', root, listing, control: path.join(work, 'control'), app: path.join(root, 'opt', 'Tarmind') }
  }
  assert.ok(file.endsWith('.AppImage'), `${file}: a .deb or an .AppImage`)
  execFileSync('unsquashfs', ['-q', '-n', '-o', String(squashfsOffset(file)), '-d', root, file], { stdio: ['ignore', 'ignore', 'inherit'] })
  return { kind: 'AppImage', root, app: root }
}

function check(file) {
  const named = /^tarmind-desktop-(.+)-linux-(amd64|arm64)\.(deb|AppImage)$/.exec(path.basename(file))
  assert.ok(named, `${file}: the name is not tarmind-desktop-<version>-linux-<arch>.<format>`)
  const [, version, arch] = named
  const work = fs.mkdtempSync(path.join(os.tmpdir(), 'tarmind-package-contents-'))
  try {
    const unpacked = extract(path.resolve(file), work)
    console.log(`\n${path.basename(file)}: ${fs.statSync(file).size} bytes`)
    for (const entry of listFiles(unpacked.root)) console.log(`  ${entry.mode.toString(8).padStart(4, '0')} ${String(entry.size).padStart(10)} ${entry.path}`)
    const violations = findViolations({ ...unpacked, version, arch })
    for (const violation of violations) console.log(`  VIOLATION: ${violation}`)
    console.log(`${path.basename(file)}: ${violations.length ? `${violations.length} violations` : 'OK'}`)
    return violations.length === 0
  } finally {
    fs.rmSync(work, { recursive: true, force: true })
  }
}

const files = process.argv.slice(2)
assert.ok(files.length > 0, 'usage: node e2e/package-contents.cjs PACKAGE...')
process.exit(files.map(check).every(Boolean) ? 0 : 1)
