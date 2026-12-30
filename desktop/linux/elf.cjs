'use strict'
// The architecture of an ELF file, read from its header only.
const fs = require('node:fs')

// e_machine values of the two architectures that are built.
const MACHINES = { 62: 'x64', 183: 'arm64' }

/** 'x64', 'arm64', or a description of what else the file is. */
function elfArch(file) {
  const header = Buffer.alloc(20)
  const fd = fs.openSync(file, 'r')
  try {
    if (fs.readSync(fd, header, 0, header.length, 0) < header.length) return 'not an ELF file'
  } finally {
    fs.closeSync(fd)
  }
  // Magic, 64-bit, little-endian: anything else is not a binary of these targets.
  if (header.subarray(0, 6).toString('latin1') !== '\x7fELF\x02\x01') return 'not an ELF file'
  const machine = header.readUInt16LE(18)
  return MACHINES[machine] ?? `ELF machine ${machine}`
}

module.exports = { elfArch }
