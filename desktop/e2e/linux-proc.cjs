'use strict'
// What /proc says about the processes package-smoke.cjs started.
const fs = require('node:fs')

const read = (file) => {
  try {
    return fs.readFileSync(file, 'utf8')
  } catch {
    return null // the process is gone or is not ours to read
  }
}

// The state and parent of a process, from the fields after its name.
function stat(pid) {
  const text = read(`/proc/${pid}/stat`)
  if (text === null) return null
  const [state, parent] = text.slice(text.lastIndexOf(')') + 2).split(' ')
  return { state, parent: Number(parent) }
}

// Chromium rewrites its command line with spaces, so both separators count.
const args = (pid) => (read(`/proc/${pid}/cmdline`) ?? '').split(/[\0 ]/).filter(Boolean)

const alive = (pid) => !['Z', 'X', undefined].includes(stat(pid)?.state)

/** The process and every descendant, each with its arguments. */
function tree(rootPid) {
  const pids = fs.readdirSync('/proc').filter((name) => /^\d+$/.test(name)).map(Number)
  const parents = new Map(pids.map((pid) => [pid, stat(pid)?.parent]))
  const found = [rootPid]
  for (let i = 0; i < found.length; i++) found.push(...pids.filter((pid) => parents.get(pid) === found[i]))
  return found.map((pid) => ({ pid, args: args(pid) }))
}

const exe = (pid) => fs.readlinkSync(`/proc/${pid}/exe`)

const seccomp = (pid) => Number(/^Seccomp:\s*(\d)/m.exec(read(`/proc/${pid}/status`) ?? '')?.[1])

function socketInodes(pid) {
  let fds = []
  try {
    fds = fs.readdirSync(`/proc/${pid}/fd`)
  } catch {
    return new Set()
  }
  const links = fds.map((fd) => {
    try {
      return fs.readlinkSync(`/proc/${pid}/fd/${fd}`)
    } catch {
      return ''
    }
  })
  return new Set(links.map((l) => /^socket:\[(\d+)\]$/.exec(l)?.[1]).filter(Boolean))
}

// /proc/net writes an IPv4 address as little-endian hex.
const ipv4 = (hex) => hex.match(/../g).reverse().map((byte) => parseInt(byte, 16)).join('.')

/** The TCP addresses the process listens on. */
function listeners(pid) {
  const inodes = socketInodes(pid)
  return ['tcp', 'tcp6'].flatMap((table) =>
    (read(`/proc/${pid}/net/${table}`) ?? '')
      .split('\n')
      .slice(1)
      .map((line) => line.trim().split(/\s+/))
      .filter((f) => f[3] === '0A' && inodes.has(f[9]))
      .map((f) => {
        const [host, port] = f[1].split(':')
        return { host: table === 'tcp' ? ipv4(host) : `tcp6:${host}`, port: parseInt(port, 16) }
      }),
  )
}

/** Kills the group this test created for the app; nothing left is the normal case. */
function killGroup(pid) {
  try {
    process.kill(-pid, 'SIGKILL')
  } catch {
    // already gone
  }
}

module.exports = { alive, exe, killGroup, listeners, seccomp, tree }
