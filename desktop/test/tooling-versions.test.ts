import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

// The versions of the build tooling that the advisories of #503 name. `npm
// audit` needs the network and runs in CI and `make vuln`; this check is offline
// and keeps the lock file at or above the fixed versions. A range is
// [first affected version, first fixed version).
const affected: Record<string, [string, string]> = {
  tar: ['0.0.0', '8.1.6'],
  minimatch: ['7.0.0', '11.0.8'],
  glob: ['13.0.5', '14.0.6'],
  semver: ['7.0.0', '7.8.6'],
}

interface Lock {
  packages: Record<string, { version?: string }>
}

const older = (a: string, b: string) => a.localeCompare(b, 'en', { numeric: true }) < 0

const nameOf = (path: string) => path.slice(path.lastIndexOf('node_modules/') + 'node_modules/'.length)

function affectedPackages(lock: Lock): string[] {
  return Object.entries(lock.packages).flatMap(([path, { version = '' }]) => {
    const range = affected[nameOf(path)]
    const hit = range !== undefined && !older(version, range[0]) && older(version, range[1])
    return hit ? [`${path}@${version}`] : []
  })
}

const lock = JSON.parse(readFileSync(resolve(__dirname, '../package-lock.json'), 'utf8')) as Lock

describe('build tooling versions', () => {
  it('[REL1-AC22] locks no version that an advisory of #503 names', () => {
    expect(Object.keys(lock.packages).map(nameOf)).toEqual(expect.arrayContaining(Object.keys(affected)))
    expect(affectedPackages(lock)).toEqual([])
  })

  it('[REL1-AC22] reports an affected copy at any depth and leaves older unaffected lines', () => {
    const old: Lock = {
      packages: {
        'node_modules/tar': { version: '7.5.24' },
        'node_modules/a/node_modules/minimatch': { version: '9.0.9' },
        'node_modules/b/node_modules/minimatch': { version: '3.1.5' },
        'node_modules/glob': { version: '13.0.7' },
        'node_modules/semver': { version: '7.8.6' },
      },
    }
    expect(affectedPackages(old)).toEqual([
      'node_modules/tar@7.5.24',
      'node_modules/a/node_modules/minimatch@9.0.9',
      'node_modules/glob@13.0.7',
    ])
  })
})
