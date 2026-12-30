import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { expect, vi } from 'vitest'

const asar = createRequire(import.meta.url)('@electron/asar') as {
  createPackage(source: string, destination: string): Promise<void>
  extractFile(archive: string, name: string): Buffer
}

/** Packs source, which holds only a package.json, and returns when the archive is whole. */
export async function packAsar(source: string, archive: string) {
  await asar.createPackage(source, archive)
  // createPackage resolves before its write stream has finished.
  const packed = readFileSync(join(source, 'package.json'), 'utf8')
  await vi.waitFor(() => expect(asar.extractFile(archive, 'package.json').toString()).toBe(packed), { interval: 1 })
}
