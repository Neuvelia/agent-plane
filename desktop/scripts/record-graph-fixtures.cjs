'use strict'
// node scripts/record-graph-fixtures.cjs   (needs `make build`)
// Records real answers of the graph document API (ADR-0021) for Storybook, so
// stories show what the engine actually says. Writes test/fixtures/graph-*.json.
const { spawn } = require('node:child_process')
const crypto = require('node:crypto')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

const root = path.resolve(__dirname, '..', '..')
const out = path.resolve(__dirname, '..', 'test', 'fixtures')

const PERMISSIONS = `schema_version: 0
id: release-check
inputs: {}
secrets:
  token: {secret_ref: env/RELEASE_TOKEN}
policy:
  mode: audit
  defaults: {network: "off"}
nodes:
  build:
    type: shell
    config:
      command: /usr/bin/make
      args: [build]
      cwd: /work/repo
      secret_env: {TOKEN: token}
      policy: {paths: {write: ["bin/**"]}, commands: [/usr/bin/make]}
  notes:
    type: shell
    config:
      command: /usr/bin/cat
      args: [NOTES.md]
      cwd: /work/repo
      policy: {shell: "off"} # switched off for this release: its command is refused
  polish:
    type: agent
    config:
      adapter: codex
      workspace: /work/repo
      task: Tidy the release notes.
      policy: {shell: "off", commands: [git]} # an agent's shell and commands cannot be enforced
  review:
    type: human
    config:
      prompt: Release this build?
    outputs:
      decision: {type: string, required: true}
edges: []
outputs: {}
`

const EDITOR_V2 = `# Fix an issue: read it, let an agent fix it in a bounded loop, check the change, ask a person.
schema_version: 0
id: fix-issue
name: Fix an issue
inputs: {}
nodes:
  read-issue:
    type: shell
    config:
      command: /usr/bin/cat
      args: [ISSUE.md]
    outputs:
      issue: {type: string, required: true}
      log: {type: string}
  fix:
    type: agent
    inputs:
      issue: {type: string, required: true}
    config:
      adapter: codex
      workspace: /work/repo
      task: Fix the issue below. Change only files under src/. Run the tests before you finish.
      allowed_paths: [src/]
    outputs:
      summary: {type: string, required: true}
      changed_files: {type: json, required: true}
    loop:
      max_attempts: 3
      gate:
        inputs:
          candidate: {type: json, required: true}
        config:
          check_id: scope
          kind: reported_file_scope
          input: candidate
          allowed_paths: [src/]
      bindings:
        - {from: candidate.outputs.changed_files, to: gate.inputs.candidate}
  tests:
    type: gate
    inputs:
      files: {type: json, required: true}
    config: {check_id: tests, kind: reported_file_scope, input: files, allowed_paths: [src/]}
    outputs:
      verdict: {type: string, required: true}
  review:
    type: human
    inputs:
      summary: {type: string, required: true}
      verdict: {type: string, required: true}
    config:
      prompt: Review the summary and the check. Accept the fix?
      context_inputs: [summary]
    outputs:
      decision: {type: string, required: true}
edges:
  - {from: read-issue.outputs.issue, to: fix.inputs.issue}
  - {from: fix.outputs.changed_files, to: tests.inputs.files}
  - {from: fix.outputs.summary, to: review.inputs.summary}
  - {from: tests.outputs.verdict, to: review.inputs.verdict}
outputs:
  decision: {from: review.outputs.decision}
metadata:
  layout:
    nodes:
      read-issue: {x: 0, y: 0}
      fix: {x: 286, y: 0}
      tests: {x: 598, y: 0}
      review: {x: 598, y: 260}
`

// F2.1b requirement 6 (the plus): four steps of every kind, and twenty steps in four branches.
const PLUS_4 = `schema_version: 0
id: plus-four
inputs: {}
nodes:
  read-issue:
    type: shell
    config: {command: /usr/bin/cat, args: [ISSUE.md]}
    outputs:
      stdout: {type: string, required: true}
      stderr: {type: string}
  fix:
    type: agent
    inputs:
      issue: {type: string, required: true}
    config: {adapter: codex, workspace: /work/repo, task: Fix the issue. Change only files under src/.}
    outputs:
      summary: {type: string, required: true}
  review:
    type: human
    inputs:
      summary: {type: string, required: true}
    config: {prompt: "Is this fix ready to merge?", context_inputs: [summary]}
    outputs:
      decision: {type: string, required: true}
  report:
    type: shell
    inputs:
      decision: {type: string, required: true}
    config: {command: /usr/bin/true}
edges:
  - {from: read-issue.outputs.stdout, to: fix.inputs.issue}
  - {from: fix.outputs.summary, to: review.inputs.summary}
  - {from: review.outputs.decision, to: report.inputs.decision}
outputs: {}
`

/** A start step and nineteen steps in four branches; the last step of each branch declares no output. */
function plusTwenty() {
  const nodes = ['  start:\n    type: shell\n    config: {command: /usr/bin/true}\n    outputs:\n      stdout: {type: string, required: true}']
  const edges = []
  let left = 19
  for (const [branch, length] of [['docs', 5], ['unit', 5], ['lint', 5], ['build', 4]]) {
    let from = 'start'
    for (let i = 1; i <= length && left > 0; i++, left--) {
      const id = `${branch}-${i}`
      const outputs = i === length ? '' : '\n    outputs:\n      stdout: {type: string, required: true}'
      nodes.push(`  ${id}:\n    type: shell\n    inputs:\n      text: {type: string, required: true}\n    config: {command: /usr/bin/true}${outputs}`)
      edges.push(`  - {from: ${from}.outputs.stdout, to: ${id}.inputs.text}`)
      from = id
    }
  }
  return `schema_version: 0\nid: plus-twenty\ninputs: {}\nnodes:\n${nodes.join('\n')}\nedges:\n${edges.join('\n')}\noutputs: {}\n`
}

const GRAPHS = {
  // valid, with the engine's "declared output not consumed" warning
  pair: `# Two shell nodes, not yet connected.
schema_version: 0
id: pair
inputs: {}

nodes:
  # the producer
  a:
    type: shell
    config:
      command: "true"
    outputs:
      stdout: {type: string}

  b:
    type: shell
    config:
      command: "true"
    inputs:
      text: {type: string}

edges: []
outputs: {}
`,
  // a node whose configuration the executors reject
  'config-error': `schema_version: 0
id: config-error
inputs: {}
nodes:
  work:
    type: shell
    config:
      command: ""
    outputs:
      stdout: {type: string}
edges: []
outputs:
  result: {from: work.outputs.stdout}
`,
  // a graph that declares a required input
  'with-inputs': `schema_version: 0
id: with-inputs
inputs:
  topic: {type: string, required: true}
nodes:
  echo:
    type: shell
    config: {command: /usr/bin/printf, args: ["%s\\n"]}
    inputs:
      topic: {type: string, required: true}
graph_input_bindings:
  - {from: inputs.topic, to: echo.inputs.topic}
edges: []
outputs: {}
`,
  // errors and warnings on a node, an edge and ports
  mixed: `schema_version: 0
id: mixed
inputs: {}
nodes:
  a:
    type: shell
    config: {command: ""}
    outputs:
      out: {type: string}
      spare: {type: string}
  b:
    type: shell
    config: {command: /usr/bin/true}
    inputs:
      n: {type: number, required: true}
      free: {type: string, required: true}
edges:
  - {from: a.outputs.out, to: b.inputs.n}
outputs: {}
`,
  // F2.3 E5a.2: an edge, a graph input binding, and candidates that are refused for different reasons
  bindings: `schema_version: 0
id: bindings
inputs:
  topic: {type: string, required: true}
nodes:
  a:
    type: shell
    config: {command: /usr/bin/true}
    outputs:
      stdout: {type: string, required: true}
  c:
    type: shell
    config: {command: /usr/bin/true}
    inputs:
      seed: {type: string, required: true}
    outputs:
      stdout: {type: string, required: true}
  b:
    type: shell
    config: {command: /usr/bin/true}
    inputs:
      text: {type: string, required: true}
      count: {type: number}
graph_input_bindings:
  - {from: inputs.topic, to: c.inputs.seed}
edges:
  - {from: a.outputs.stdout, to: b.inputs.text}
outputs: {}
`,
  // F2.1b: the graph of the "Graph editor v2" artboards: shell -> agent -> gate -> human.
  'editor-v2': EDITOR_V2,
  // the same graph with fix's required input left unconnected (the "error blocks run" artboard)
  'editor-v2-error': EDITOR_V2.replace('  - {from: read-issue.outputs.issue, to: fix.inputs.issue}\n', ''),
  // what a new graph starts as
  empty: 'schema_version: 0\nid: new-graph\ninputs: {}\nnodes: {}\nedges: []\noutputs: {}\n',
  // YAML the engine cannot read
  'parse-error': 'schema_version: 0\nid: [\nnodes: {}\n',
}

// YAML the engine can read with a field it does not know: the answer has a column.
// The text is the one of TestParseColumnFixtureMatchesEngineOutput.
const PARSE_COLUMN = 'schema_version: 0\nid: g\nnodes:\n  a:\n    type: shell\n    colour: red\n'

;(async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ap-fixtures-'))
  // Set so that the recorded answers can be checked never to hold a secret's value.
  const child = spawn(path.join(root, 'bin', 'tarmind'), ['serve', '--store-dir', path.join(dir, 'runs')], { stdio: ['pipe', 'pipe', 'inherit'], env: { ...process.env, RELEASE_TOKEN: 'sentinel-release-token-value' } })
  const info = await new Promise((resolve, reject) => {
    let buf = ''
    child.stdout.on('data', (c) => {
      buf += c
      const nl = buf.indexOf('\n')
      if (nl >= 0) resolve(JSON.parse(buf.slice(0, nl)))
    })
    child.on('error', reject)
  })
  const call = async (method, p, body) => {
    const r = await fetch(`http://127.0.0.1:${info.port}${p}`, { method, headers: { Authorization: `Bearer ${info.token}`, 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    return { status: r.status, body: await r.json() }
  }
  const write = (name, data) => fs.writeFileSync(path.join(out, name), JSON.stringify(data, null, 1) + '\n')
  try {
    // AP_RECORD=add-next records only the graphs behind the plus and the engine's answers to its previews.
    if (!process.env.AP_RECORD || process.env.AP_RECORD === 'add-next') {
      const preview = {}
      for (const [name, text] of [['plus-4', PLUS_4], ['plus-20', plusTwenty()]]) {
        const file = path.join(dir, `${name}.yaml`)
        fs.writeFileSync(file, text)
        const grant = (await call('POST', '/graphs/grants', { path: file, mode: 'open' })).body.grant
        write(`graph-open-${name}.json`, (await call('POST', '/graphs/open', { grant })).body)
        if (name !== 'plus-4') continue
        for (const kind of ['shell', 'agent', 'gate', 'human']) {
          const id = `${kind}_1`
          const ops = [
            { op: 'add_node', id, type: kind },
            { op: 'add_port', node: id, direction: 'input', port: 'stderr', type: 'string', required: true },
            { op: 'add_edge', from: 'read-issue.outputs.stderr', to: `${id}.inputs.stderr` },
            { op: 'set_layout', nodes: { [id]: { x: 360, y: 260 } } },
          ]
          preview[kind] = (await call('POST', '/graphs/edit', { grant, base_hash: crypto.createHash('sha256').update(text).digest('hex'), text, ops_version: 1, ops })).body
        }
      }
      write('graph-edit-add-next.json', preview)
    }
    if (process.env.AP_RECORD === 'add-next') return
    // F3.9c: the requested permissions of a graph with a policy and a secret, and of one without.
    // AP_RECORD=permissions records only these.
    if (!process.env.AP_RECORD || process.env.AP_RECORD === 'permissions') {
      const file = path.join(dir, 'permissions.yaml')
      fs.writeFileSync(file, PERMISSIONS)
      const grant = (await call('POST', '/graphs/grants', { path: file, mode: 'open' })).body.grant
      write('graph-open-permissions.json', (await call('POST', '/graphs/open', { grant })).body)
      write('graph-validate-permissions.json', (await call('POST', '/graphs/validate', { grant })).body)
      write('permissions-audit.json', (await call('POST', '/graphs/permissions', { grant })).body)
      write('permissions-enforce.json', (await call('POST', '/graphs/permissions', { grant, policy_mode: 'enforce' })).body)
      const plain = PERMISSIONS.replace(/^secrets:\n.*\n/m, '').replace(/^policy:\n(  .*\n)+/m, '').replace(/^ +(secret_env|policy):.*\n/gm, '')
      const plainFile = path.join(dir, 'plain.yaml')
      fs.writeFileSync(plainFile, plain)
      const plainGrant = (await call('POST', '/graphs/grants', { path: plainFile, mode: 'open' })).body.grant
      write('permissions-quiet.json', (await call('POST', '/graphs/permissions', { grant: plainGrant })).body)
    }
    if (process.env.AP_RECORD === 'permissions') return
    // F2.12: the engine's answer for a draft of the agent template, whose agent and workspace are the values to fill.
    // AP_RECORD=templates records only this.
    const template = fs.readFileSync(path.join(root, '.agents', 'templates', 'agent-scoped-approval.yaml'), 'utf8').replace(/^id: agent-scoped-approval$/m, 'id: new-graph')
    if (process.env.AP_RECORD !== 'editor-v2') write('graph-validate-template-agent-scoped-approval.json', (await call('POST', '/graphs/validate', { text: template })).body)
    if (process.env.AP_RECORD === 'templates') return
    // F2.5e: New run's answers for a saved graph with an Agent node and a required input
    // (the fix-issue template with its agent and workspace filled). AP_RECORD=newrun records only this.
    const fixIssue = path.join(dir, 'fix-issue.yaml')
    fs.writeFileSync(fixIssue, fs.readFileSync(path.join(root, '.agents', 'templates', 'fix-issue.yaml'), 'utf8').replace(/^(\s*adapter:) "".*$/m, '$1 codex').replace(/^(\s*workspace:) "".*$/m, '$1 /work/repo'))
    const fixGrant = (await call('POST', '/graphs/grants', { path: fixIssue, mode: 'open' })).body.grant
    write('graph-open-fix-issue.json', (await call('POST', '/graphs/open', { grant: fixGrant })).body)
    // workspace_state describes a folder of this machine; stories and tests that show it set their own.
    const fixValidated = (await call('POST', '/graphs/validate', { grant: fixGrant })).body
    for (const info of Object.values(fixValidated.node_info ?? {})) delete info.workspace_state
    write('graph-validate-fix-issue.json', fixValidated)
    if (process.env.AP_RECORD === 'newrun') return
    // AP_RECORD=parse-column records only the answer to an unknown field (F2.4).
    if (!process.env.AP_RECORD || process.env.AP_RECORD === 'parse-column') write('graph-validate-parse-column.json', (await call('POST', '/graphs/validate', { text: PARSE_COLUMN })).body)
    if (process.env.AP_RECORD === 'parse-column') return
    // F2.11: this machine's capability report; stories derive the other states from it.
    if (process.env.AP_RECORD !== 'editor-v2') fs.writeFileSync(path.join(out, 'capabilities-linux.json'), JSON.stringify((await call('GET', '/capabilities')).body, null, 2) + '\n')
    if (process.env.AP_RECORD === 'capabilities') return
    // AP_RECORD=editor-v2 records only the graphs of the editor v2 artboards (F2.1b).
    const only = process.env.AP_RECORD === 'editor-v2' ? ['editor-v2', 'editor-v2-error'] : null
    for (const [name, text] of Object.entries(GRAPHS).filter(([n]) => !only || only.includes(n))) {
      const file = path.join(dir, `${name}.yaml`)
      fs.writeFileSync(file, text)
      const grant = (await call('POST', '/graphs/grants', { path: file, mode: 'open' })).body.grant
      const opened = await call('POST', '/graphs/open', { grant })
      if (opened.status !== 200) throw new Error(`open ${name}: ${opened.status}`)
      write(`graph-open-${name}.json`, opened.body)
      const validated = await call('POST', '/graphs/validate', { text })
      write(`graph-validate-${name}.json`, validated.body)
    }
    if (only) return
    // The canvas (E2.2): the demo graph, a file with anchors, and real answers to
    // the operations the canvas sends.
    const demoText = fs.readFileSync(path.join(root, '.agents', 'graphs', 'demo-vertical.yaml'), 'utf8')
    const hostile = fs.readFileSync(path.join(root, 'internal', 'adapter', 'yamlgraph', 'edit', 'testdata', 'hostile.yaml'), 'utf8')
    for (const [name, text] of [['demo', demoText], ['anchors', hostile]]) {
      const file = path.join(dir, `${name}.yaml`)
      fs.writeFileSync(file, text)
      const grant = (await call('POST', '/graphs/grants', { path: file, mode: 'open' })).body.grant
      const opened = await call('POST', '/graphs/open', { grant })
      write(`graph-open-${name}.json`, opened.body)
    }
    const edit = async (name, text, ops) => {
      const file = path.join(dir, 'edit.yaml')
      fs.writeFileSync(file, text)
      const grant = (await call('POST', '/graphs/grants', { path: file, mode: 'open' })).body.grant
      const r = await call('POST', '/graphs/edit', { grant, base_hash: crypto.createHash('sha256').update(text).digest('hex'), text, ops_version: 1, ops })
      write(`graph-edit-${name}.json`, r)
    }
    const pair = GRAPHS.pair
    await edit('add-node', pair, [{ op: 'add_node', id: 'shell_1', type: 'shell' }, { op: 'set_layout', nodes: { shell_1: { x: 80, y: 60 } } }])
    await edit('connect', pair, [{ op: 'add_edge', from: 'a.outputs.stdout', to: 'b.inputs.text' }])
    await edit('refused', pair, [{ op: 'add_edge', from: 'a.outputs.stdout', to: 'nope.inputs.x' }])
    await edit('move', pair, [{ op: 'set_layout', nodes: { a: { x: 40, y: 40 } } }])
    // F2.3: list_connections replaces N can_connect operations (one query per source port).
    await edit('list-connections-demo', demoText, [{ op: 'list_connections', from: 'fast.outputs.stdout' }])
    await edit('list-connections-bindings', GRAPHS.bindings, [{ op: 'list_connections', from: 'c.outputs.stdout' }])
    await edit('replace-bindings', GRAPHS.bindings, [{ op: 'remove_edge', from: 'a.outputs.stdout', to: 'b.inputs.text' }, { op: 'add_edge', from: 'c.outputs.stdout', to: 'b.inputs.text' }])
    // F2.3 E5a.3: hints list candidates for an unused output and for an unbound required input; removing a bound graph input.
    await edit('list-connections-pair-from', GRAPHS.pair, [{ op: 'list_connections', from: 'a.outputs.stdout' }])
    await edit('list-connections-mixed-to', GRAPHS.mixed, [{ op: 'list_connections', to: 'b.inputs.free' }])
    await edit('remove-graph-input-with-inputs', GRAPHS['with-inputs'], [{ op: 'remove_graph_input', id: 'topic' }])
    await edit('rename-demo', demoText, [{ op: 'rename_node', id: 'fast', new_id: 'quick' }])
    await edit('delete-demo', demoText, [{ op: 'remove_node', id: 'flaky' }])
  } finally {
    child.stdin.end()
    setTimeout(() => child.kill(), 500).unref()
  }
  console.log('recorded graph fixtures in', out)
})().catch((e) => {
  console.error(e)
  process.exit(1)
})
