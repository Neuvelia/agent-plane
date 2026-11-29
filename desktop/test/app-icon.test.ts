import { readFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { dockIconPath, windowIconPath } from '../electron/icon.cjs'

const PNG = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])

function pngSize(file: string) {
  const b = readFileSync(file)
  expect(b.subarray(0, 8)).toEqual(PNG)
  return [b.readUInt32BE(16), b.readUInt32BE(20)]
}

describe('desktop app icon', () => {
  it('picks the window icon per platform and none on macOS', () => {
    expect(windowIconPath('win32')).toMatch(/icon\.ico$/)
    expect(windowIconPath('linux')).toMatch(/512x512\.png$/)
    expect(windowIconPath('darwin')).toBeUndefined()
  })

  it('sets the Dock icon only on macOS', () => {
    expect(dockIconPath('darwin')).toMatch(/icon\.png$/)
    expect(dockIconPath('linux')).toBeUndefined()
    expect(dockIconPath('win32')).toBeUndefined()
  })

  it('points at existing files', () => {
    for (const p of ['win32', 'linux']) expect(existsSync(windowIconPath(p)!)).toBe(true)
    expect(existsSync(dockIconPath('darwin')!)).toBe(true)
  })

  it('ships ICO, ICNS and PNG files of the right format and sizes', () => {
    const build = join(__dirname, '..', 'build')
    const ico = readFileSync(join(build, 'icon.ico'))
    expect([...ico.subarray(0, 4)]).toEqual([0, 0, 1, 0])
    expect(ico.readUInt16LE(4)).toBe(7)
    expect(readFileSync(join(build, 'icon.icns')).subarray(0, 4).toString('latin1')).toBe('icns')
    expect(pngSize(join(build, 'icon.png'))).toEqual([1024, 1024])
    for (const n of [16, 24, 32, 48, 64, 128, 256, 512, 1024]) {
      expect(pngSize(join(build, 'icons', `${n}x${n}.png`))).toEqual([n, n])
    }
  })
})
