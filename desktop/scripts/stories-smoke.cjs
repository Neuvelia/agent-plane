'use strict'
// node scripts/stories-smoke.cjs   (after `npm run build-storybook`)
// AP_CHROMIUM=/path/to/chrome uses an installed browser instead of Playwright's.
// AP_STORIES_WORKERS=n sets how many stories render at once (default: up to 4).
// Opens every story in a real browser, in the dark and light themes (F2.5c),
// and fails on:
//   - a missing required story (screen states of F2.5a 6c, every primitive),
//   - any request that is not served by the static Storybook itself,
//   - a page error or console error, or a play function that fails or never finishes,
//   - an identifier whose break points (<wbr>) put spaces into an accessible name (#232),
//   - an axe-core accessibility violation (reduced motion; the screens-welcome stories also once with motion on),
//   - a broken profile menu interaction (keyboard, focus, theme switch, motion).
// AP_STORIES_THEMES=dark,light limits the themes (default: both).
// AP_STORIES_FILTER=text renders only the stories whose id contains text (for a focused local run).
const { chromium } = require('playwright')
const axeSource = require('node:fs').readFileSync(require.resolve('axe-core/axe.min.js'), 'utf8')
const http = require('node:http')
const fs = require('node:fs')
const path = require('node:path')
const assert = require('node:assert/strict')
const os = require('node:os')

const root = path.resolve(__dirname, '..', 'storybook-static')
const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png', '.map': 'application/json' }

// How long axe waits for finite animations to end: the usual cap, and the setup motion pass (up to about 3.3 s).
const SETTLE_MS = 2000
const WELCOME_SETTLE_MS = 4000

// roadmap: F2.5g-AC6 (the revised run inspector stories are required and rendered like every other)
const REQUIRED = [
  'ui-workspace--projects', 'ui-workspace--project-selected', 'ui-workspace--project-search',
  'ui-workspace--project-no-results', 'ui-workspace--projects-empty', 'ui-workspace--projects-unavailable',
  'ui-workspace--menu-collapsed', 'ui-workspace--menu-collapsed-light', 'ui-workspace--menu-collapsed-settings', 'ui-workspace--menu-collapsed-editor', 'ui-workspace--menu-collapsed-inspector',
  'ui-workspace--navigation-tooltip', 'ui-workspace--settings-tooltip', 'ui-workspace--profile-tooltip',
  'ui-workspace--header-inbox', 'ui-workspace--header-runs', 'ui-workspace--header-new-run',
  'ui-workspace--header-approvals', 'ui-workspace--header-settings', 'ui-workspace--header-editor-empty',
  'ui-workspace--header-editor', 'ui-workspace--header-inspector', 'ui-workspace--header-editor-wrapped',
  'ui-workspace--settings-section-search', 'ui-workspace--adapters-overview', 'ui-workspace--adapter-expanded',
  'ui-workspace--adapter-connect', 'ui-workspace--adapter-connect-failed', 'ui-workspace--adapter-pending-restart',
  'ui-workspace--adapters-loading', 'ui-workspace--adapters-checking', 'ui-workspace--adapters-failed',
  'ui-workspace--adapters-disconnected', 'ui-workspace--adapter-connected', 'ui-shell--global-bar-starting',
  'screens--return-to-queue', 'screens--return-to-history', 'screens--return-to-approvals',
  'ui-primitives--pills', 'ui-primitives--buttons', 'ui-primitives--card-with-header', 'ui-primitives--segmented', 'ui-primitives--segmented-disabled', 'ui-primitives--kpis', 'ui-primitives--fields',
  'ui-data--outcomes', 'ui-data--events', 'ui-data--events-narrow-long-identifiers', 'ui-data--events-wide-long-identifiers', 'ui-data--timeline', 'ui-data--yaml',
  'ui-shell--sidebar-with-deferred-entries', 'ui-shell--sidebar-recent-runs', 'ui-shell--sidebar-recent-unavailable', 'ui-shell--sidebar-no-runs', 'ui-shell--rail', 'ui-shell--global-bar-connected', 'ui-shell--global-bar-lost', 'ui-shell--global-bar-with-search', 'ui-shell--breadcrumbs',
  'screens-command-palette--open', 'screens-command-palette--keyboard-navigation', 'screens-command-palette--filtered', 'screens-command-palette--actions-only', 'screens-command-palette--run-ids', 'screens-command-palette--nothing-matches', 'screens-command-palette--runs-loading', 'screens-command-palette--runs-unavailable',
  'ui-shell--profile-menu-closed', 'ui-shell--profile-menu-open', 'ui-shell--profile-menu-appearance', 'ui-shell--profile-menu-appearance-light', 'ui-shell--profile-menu-open-light',
  'ui-shell--profile-row-named', 'ui-shell--profile-menu-named', 'ui-shell--profile-menu-named-light', 'ui-shell--profile-menu-long-name',
  'ui-shell--keyboard-shortcuts', 'ui-shell--about-tarmind', 'ui-shell--about-engine-unreachable', 'ui-shell--about-tarmind-light',
  'screens--runs-list-empty', 'screens--runs-list-busy', 'screens--inbox-empty', 'screens--inbox-no-runs', 'screens--inbox-busy', 'screens--inbox-needs-attention', 'screens--inbox-failed-selected', 'screens--inbox-retries-used-up', 'screens--inbox-interrupted-selected', 'screens--inbox-running-selected', 'screens--inbox-filter-stopped', 'screens--inbox-filter-empty', 'screens--inbox-decided', 'screens--inbox-decided-here', 'screens--inbox-run-not-found', 'screens--inbox-stays-on-shown-item', 'screens--inbox-keyboard-focus', 'screens--inbox-decision-error', 'screens--inbox-connection-lost',
  'screens--inspector-running', 'screens--inspector-waiting-for-human', 'screens--inspector-failed-after-retries', 'screens--inspector-succeeded', 'screens--inspector-yaml-view', 'screens--inspector-split-view', 'screens--inspector-first-attempt', 'screens--inspector-compare-shell-attempts', 'screens--inspector-compare-agent-scope', 'screens--inspector-compare-scope-indeterminate', 'screens--compare-narrow-long-identifiers', 'screens--inspector-connection-lost', 'screens--inspector-run-not-found', 'screens--inspector-revised-failed', 'screens--inspector-revised-failed-light', 'screens--inspector-revised-running', 'screens--inspector-revised-running-light', 'screens--inspector-attempt-tiers', 'screens--inspector-attempt-tiers-running', 'screens--inspector-baseline-broken', 'screens--inspector-baseline-red', 'screens--inspector-usage-partly-reported', 'screens--inspector-usage-not-reported', 'screens--inspector-waiting-for-human-untrusted-text', 'screens--inbox-approval-untrusted-text', 'screens--approvals-untrusted-text',
  'screens--approvals-empty', 'screens--approvals-one-pending', 'screens--approvals-many-pending', 'screens--approvals-decision-error',
  'screens-settings--general', 'screens-settings--profile-name-set', 'screens-settings--recording-on', 'screens-settings--recording-missing-variable', 'screens-settings--recording-save-fails', 'screens-settings--recording-saved', 'screens-settings--recording-save-throws', 'screens-settings--recording-invalid-name', 'screens-settings--recording-unsaved-draft-kept', 'screens-settings--recording-load-fails', 'screens-settings--recording-tip-open', 'screens-settings--recording-nothing-active', 'screens-settings--jump-to-engine', 'screens-settings--engine-checking', 'screens-settings--engine-disconnected', 'screens-settings--agents-codex-available', 'screens-settings--agents-codex-not-configured', 'screens-settings--agents-codex-found-on-path', 'screens-settings--agents-codex-missing', 'screens-settings--agents-codex-unsupported-version', 'screens-settings--agents-detection-error', 'screens-settings--agents-rechecking', 'screens-settings--agents-request-failed', 'screens-settings--agents-engine-disconnected', 'screens-settings--about', 'screens-settings--about-engine-disconnected',
  // F2.5i Default max concurrency: every state of the field and its notices.
  'screens-settings--execution-saved', 'screens-settings--execution-none', 'screens-settings--execution-clamped', 'screens-settings--execution-file-invalid', 'screens-settings--execution-pending', 'screens-settings--execution-bound-unknown', 'screens-settings--execution-one-core', 'screens-settings--execution-restarted', 'screens-settings--execution-pending-runs-active', 'screens-settings--execution-restart-failed', 'screens-settings--execution-save-refused',
  // F3.9d T4: the recorded blast radius in the approval panel and the Inbox, every level, many reasons and not computed.
  'screens-blast-radius--panel-l-1', 'screens-blast-radius--panel-l-2', 'screens-blast-radius--panel-l-3', 'screens-blast-radius--panel-l-3-restored-file', 'screens-blast-radius--panel-omitted-reasons', 'screens-blast-radius--panel-not-computed', 'screens-blast-radius--panel-older-engine', 'screens-blast-radius--inbox-l-1', 'screens-blast-radius--inbox-l-2', 'screens-blast-radius--inbox-l-3', 'screens-blast-radius--inbox-l-3-restored-file', 'screens-blast-radius--inbox-omitted-reasons', 'screens-blast-radius--inbox-not-computed', 'screens-blast-radius--inbox-older-engine',
  'screens-editor--empty', 'screens-editor--empty-no-recent', 'screens-editor--opened', 'screens-editor--opened-config-error', 'screens-editor--opened-parse-error', 'screens-editor--unsaved', 'screens-editor--yaml-error-while-typing', 'screens-editor--new-graph', 'screens-editor--save-conflict', 'screens-editor--file-gone', 'screens-editor--save-failed', 'screens-editor--leave-prompt', 'screens-editor--open-failed',
  'screens-editor--canvas-graph', 'screens-editor--canvas-node-selected', 'screens-editor--canvas-connect-list', 'screens-editor--canvas-rename', 'screens-editor--canvas-delete-confirm', 'screens-editor--canvas-add-node', 'screens-editor--canvas-operation-refused', 'screens-editor--canvas-read-only-anchors', 'screens-editor--canvas-yaml-broken', 'screens-editor--canvas-empty-graph',
  'screens-editor--bindings-rows', 'screens-editor--bindings-with-issues', 'screens-editor--bindings-empty', 'screens-editor--bindings-add-form', 'screens-editor--bindings-replace-confirm', 'screens-editor--bindings-read-only', 'screens-editor--bindings-conflict',
  'screens-editor--graph-inputs-card', 'screens-editor--graph-input-removal-preview', 'screens-editor--graph-outputs-card', 'screens-editor--hint-unused-output-options', 'screens-editor--hint-unbound-input-options',
  'screens-editor--run-inputs-required', 'screens-editor--run-blocked-by-errors', 'screens-editor--run-failed-to-start', 'screens-editor--run-after-save-conflict', 'screens-editor--run-panel-permissions', 'screens-editor--run-panel-permissions-light', 'screens-editor--run-panel-predicted-refusal', 'screens-editor--run-panel-no-limits', 'screens-editor--run-panel-file-changed', 'screens-editor--run-panel-not-read', 'screens-editor--opening-graph',
  'screens-editor--issues-none', 'screens-editor--issues-warnings-only', 'screens-editor--issues-errors-and-warnings', 'screens-editor--issues-filtered', 'screens-editor--issues-focused-edge', 'screens-editor--issues-focused-node', 'screens-editor--issues-focused-port', 'screens-editor--issues-parse-error', 'screens-editor--issues-parse-error-column', 'screens-editor--issues-validating', 'screens-editor--issues-engine-unreachable',
  'screens-inspector--nothing-selected', 'screens-inspector--shell-with-json-predicate-loop', 'screens-inspector--advanced-section', 'screens-inspector--loop-command-gate', 'screens-inspector--loop-json-predicate-gate', 'screens-inspector--loop-reported-file-scope-gate', 'screens-inspector--agent-loop-changed-files-scope', 'screens-inspector--agent-task-from-input', 'screens-inspector--standalone-gate', 'screens-inspector--human-node', 'screens-inspector--unknown-node-type', 'screens-inspector--field-with-diagnostic', 'screens-inspector--loop-needs-an-output', 'screens-inspector--port-removal-preview', 'screens-inspector--read-only-while-yaml-is-broken', 'screens-inspector--checking', 'screens-inspector--engine-unreachable',
  'screens-inspector--loop-edits-are-targeted', 'screens-inspector--refused-rename-restores-name', 'screens-inspector--cancelled-rename-restores-name', 'screens-inspector--invalid-max-attempts', 'screens-inspector--map-key-collision', 'screens-inspector--gate-input-and-port-diagnostics', 'screens-inspector--output-rename-carries-type',
  'screens--runs-list-loading', 'screens--runs-list-error', 'screens--inbox-loading', 'screens--inbox-error', 'screens--approvals-loading', 'screens--approvals-error', 'screens--full-app-shell-engine-down',
  'screens-new-run--no-graph', 'screens-new-run--recent-graphs', 'screens-new-run--agent-graph-ready', 'screens-new-run--agent-graph-codex-not-configured', 'screens-new-run--agent-graph-checking-codex', 'screens-new-run--ready', 'screens-new-run--input-required', 'screens-new-run--input-filled', 'screens-new-run--warnings', 'screens-new-run--blocked', 'screens-new-run--validating', 'screens-new-run--engine-unreachable', 'screens-new-run--start-fails', 'screens-new-run--pick-fails',
  // F3.9f: the protected test command in the permissions panel.
  'screens-protected-test-command--held', 'screens-protected-test-command--cannot-be-held', 'screens-protected-test-command--no-localhost', 'screens-protected-test-command--audit-mode',
  'screens-welcome--step-welcome', 'screens-welcome--step-welcome-name-entered', 'screens-welcome--step-agents', 'screens-welcome--agents-how-to-install', 'screens-welcome--agents-how-to-add-key', 'screens-welcome--agents-none-installed', 'screens-welcome--agents-technical-details', 'screens-welcome--agents-git-missing', 'screens-welcome--agents-shell-missing', 'screens-welcome--agents-windows', 'screens-welcome--agents-checking', 'screens-welcome--agents-request-failed', 'screens-welcome--agents-engine-disconnected', 'screens-welcome--step-first-graph', 'screens-welcome--step-first-graph-with-agent', 'screens-welcome--step-first-graph-windows', 'screens-welcome--step-first-graph-repository-choice', 'screens-welcome--step-first-graph-blank-picked', 'screens-welcome--in-app-first-launch', 'screens-welcome--in-app-engine-disconnected', 'screens-welcome--in-app-first-launch-light', 'screens-welcome--step-agents-light', 'screens-welcome--step-first-graph-light', 'screens-welcome--agents-windows-light',
  'screens-edge-inspector--no-run', 'screens-edge-inspector--run-unavailable', 'screens-edge-inspector--different-version-none-chosen', 'screens-edge-inspector--different-version-needs-confirmation', 'screens-edge-inspector--different-version-confirmed', 'screens-edge-inspector--node-not-finished', 'screens-edge-inspector--node-waiting-for-person', 'screens-edge-inspector--node-failed', 'screens-edge-inspector--older-run', 'screens-edge-inspector--not-recorded', 'screens-edge-inspector--no-value-for-this-port', 'screens-edge-inspector--value-not-carried', 'screens-edge-inspector--value-string', 'screens-edge-inspector--value-json-formatted', 'screens-edge-inspector--value-json-raw', 'screens-edge-inspector--value-not-json', 'screens-edge-inspector--value-truncated', 'screens-edge-inspector--value-redacted', 'screens-edge-inspector--value-long', 'screens-edge-inspector--value-hidden-characters', 'screens-edge-inspector--value-empty', 'screens-edge-inspector--value-artifact-reference', 'screens-edge-inspector--live-run-value-arrived', 'screens-edge-inspector--connection-lost', 'screens-edge-inspector--connection-lost-before-value',
  'screens-editor--design-step-cards-light', 'screens-editor--design-step-cards', 'screens-editor--design-error-blocks-run', 'screens-editor--design-graph-menu', 'screens-editor--design-step-menu', 'screens-editor--design-empty-graph', 'screens-editor--design-problems-open', 'screens-editor--design-split-view', 'screens-editor--design-edge-selected', 'screens-editor--plus-four-steps', 'screens-editor--plus-four-steps-light', 'screens-editor--plus-twenty-steps', 'screens-editor--plus-twenty-steps-light', 'screens-editor--plus-menu', 'screens-editor--plus-menu-light',
  'screens-template-picker--default', 'screens-template-picker--windows-report', 'screens-template-picker--no-report', 'screens-template-picker--other-systems-open', 'screens-template-picker--agent-choice', 'screens-template-picker--no-agent-connected', 'screens-template-picker--agent-choice-windows', 'screens-template-picker--agent-draft-shows-placeholder', 'screens-template-picker--start-cards', 'screens-template-picker--start-all', 'screens-template-picker--start-windows', 'screens-template-picker--start-setup',
]

const server = http.createServer((req, res) => {
  const url = new URL(req.url, 'http://127.0.0.1')
  if (url.pathname === '/favicon.ico') return res.writeHead(204).end() // some browsers always ask
  let file = path.join(root, decodeURIComponent(url.pathname))
  if (!file.startsWith(root)) return res.writeHead(403).end()
  if (fs.existsSync(file) && fs.statSync(file).isDirectory()) file = path.join(file, 'index.html')
  if (!fs.existsSync(file)) return res.writeHead(404).end()
  res.writeHead(200, { 'Content-Type': types[path.extname(file)] ?? 'application/octet-stream' }).end(fs.readFileSync(file))
})

;(async () => {
  assert.ok(fs.existsSync(path.join(root, 'index.json')), 'run npm run build-storybook first')
  await new Promise((r) => server.listen(0, '127.0.0.1', r))
  const origin = `http://127.0.0.1:${server.address().port}`
  const index = JSON.parse(fs.readFileSync(path.join(root, 'index.json'), 'utf8'))
  const all = Object.values(index.entries).filter((e) => e.type === 'story').map((e) => e.id)
  const missing = REQUIRED.filter((id) => !all.includes(id))
  assert.deepEqual(missing, [], `missing stories: ${missing.join(', ')}`)
  const ids = process.env.AP_STORIES_FILTER ? all.filter((id) => id.includes(process.env.AP_STORIES_FILTER)) : all

  const browser = await chromium.launch(process.env.AP_CHROMIUM ? { executablePath: process.env.AP_CHROMIUM, args: ['--no-sandbox'] } : {}).catch((e) => {
    throw new Error(`${e.message}\nInstall the browser once with: npx playwright install chromium`)
  })
  const failures = []
  const workers = Math.max(1, Number(process.env.AP_STORIES_WORKERS) || Math.min(4, os.cpus().length))
  const themes = (process.env.AP_STORIES_THEMES || 'dark,light').split(',')
  // roadmap: F2.1b-AC5
  for (const theme of themes) {
    const queue = [...ids]
    // Each page takes the next story from the shared queue; failures name the
    // story that page was rendering, so the report matches a sequential run.
    const worker = async () => {
      // A context of its own: stories save settings in localStorage, which the pages of one context share, so a
      // story would start with what another one saved at the same moment.
      // Reduced motion: axe judges each story's settled frame, not a fade caught halfway.
      const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce' })
      const page = await context.newPage()
      let current = ''
      const fail = (msg) => failures.push(`[${theme}] ${current}: ${msg}`)
      page.on('request', (r) => {
        if (!r.url().startsWith(origin) && !r.url().startsWith('data:') && !r.url().startsWith('blob:')) fail(`external request ${r.url()}`)
      })
      // Storybook ends a story whose play function threw as "finished" and reports the error on its
      // channel; record it from the first moment the channel exists.
      await page.addInitScript(() => {
        const hook = setInterval(() => {
          const channel = window.__STORYBOOK_ADDONS_CHANNEL__
          if (!channel) return
          clearInterval(hook)
          channel.on('playFunctionThrewException', (e) => {
            window.__apPlayError = String((e && e.message) || e)
          })
        }, 5)
      })
      page.on('pageerror', (e) => fail(`page error ${e.message}`))
      page.on('console', (m) => m.type() === 'error' && fail(`console error ${m.text()}`))
      while (queue.length) {
        current = queue.shift()
        await checkStory(page, origin, current, `theme:${theme}`, fail)
      }
      await context.close()
    }
    await Promise.all(Array.from({ length: workers }, worker))
  }
  await checkWelcomeMotion(browser, origin, ids.filter((id) => id.startsWith('screens-welcome--')), (msg) => failures.push(`[welcome, normal motion] ${msg}`))
  await checkProfileMenu(browser, origin, (msg) => failures.push(`[profile menu] ${msg}`))
  await browser.close()
  server.close()
  if (failures.length) {
    console.error(failures.join('\n'))
    process.exit(1)
  }
  console.log(`stories ok: ${ids.length} stories x ${themes.length} themes, zero axe violations, zero external requests, profile menu interactions ok`)
})().catch((e) => {
  console.error(e)
  process.exit(1)
})

async function checkStory(page, origin, id, globals, fail, settleMs = SETTLE_MS) {
  await page.goto(`${origin}/iframe.html?id=${id}&viewMode=story&globals=${globals}`)
  await page.waitForSelector('#storybook-root > *', { timeout: 15000 }).catch(() => fail('story did not render'))
  // Wait for the story to finish, play function included, so a failing play fails the smoke and
  // axe checks the state the play function reached, not the first render.
  const phase = await page
    .waitForFunction(() => {
      const p = window.__STORYBOOK_PREVIEW__?.currentRender?.phase
      return ['finished', 'errored', 'aborted'].includes(p) && p
    }, null, { timeout: 15000, polling: 50 })
    .then((h) => h.jsonValue())
    .catch(() => 'timeout')
  if (phase !== 'finished') return fail(`story did not finish (${phase}): its play function failed or never ended`)
  const playError = await page.evaluate(() => window.__apPlayError)
  if (playError) return fail(`play function failed: ${playError}`)
  // Only React Flow views fade in after fit-view; other stories are ready once rendered.
  if (await page.$('#storybook-root .react-flow')) await page.waitForTimeout(900)
  await settleAnimations(page, settleMs)
  const painted = await page.evaluate(() => document.documentElement.dataset.theme)
  const wanted = /theme:light/.test(globals) || /-light$/.test(id) ? 'light' : 'dark'
  if (painted !== wanted) fail(`theme ${painted} painted, ${wanted} expected`)
  await checkBreakPoints(page, fail)
  await page.addScriptTag({ content: axeSource })
  // The Storybook a11y addon runs its own axe on render; wait for it to finish.
  let result
  for (let tries = 0; tries < 20 && !result; tries++) {
    try {
      // Menus are portalled to <body>: check them too when one is open (F2.1b).
      result = await page.evaluate(() => axe.run(document.querySelector('.v2-menu') ? { include: [['#storybook-root'], ['.v2-menu']] } : '#storybook-root'))
    } catch (e) {
      if (!/already running/.test(String(e))) throw e
      await page.waitForTimeout(250)
    }
  }
  if (!result) return fail('axe never became available')
  for (const v of result.violations) fail(`axe ${v.id}: ${v.help} (${v.nodes.length} nodes) e.g. ${v.nodes[0].html.slice(0, 160)} -> ${(v.nodes[0].any[0] || v.nodes[0].all[0] || {}).message}`)
  if (id.startsWith('ui-workspace--')) await checkWorkspace(page, id, fail)
}

// roadmap: F2.5j-AC3
// CSS :hover and :focus-visible need real browser input. Synthetic mouse events
// in a story's play function do not exercise those selectors.
async function checkWorkspace(page, id, fail) {
  if (id === 'ui-workspace--navigation-tooltip') {
    const buttons = page.locator('.side button[data-testid^="nav-"], .side button.me')
    if (await buttons.count() !== 7) fail('expected six navigation buttons and a profile')
    const visible = (button) => button.evaluate((element) => {
      const label = element.querySelector('.nav-label')
      const style = label ? getComputedStyle(label) : getComputedStyle(element, '::after')
      return style.opacity === '1' && !!(label ? label.textContent : element.dataset.tip)
    })
    for (const button of await buttons.all()) {
      await button.hover()
      if (!await visible(button)) fail('missing hover label on ' + await button.getAttribute('data-testid'))
    }
    await page.mouse.move(600, 400)
    for (const [from, to] of [['nav-inbox', 'nav-runs'], ['nav-settings', 'profile']]) {
      await page.getByTestId(from).focus()
      await page.keyboard.press('Tab')
      if (!await visible(page.getByTestId(to))) fail('Tab did not reveal the label for ' + to)
    }
  }
  if (id === 'ui-workspace--header-editor-wrapped') {
    const wrapped = await page.locator('.er-bar').evaluate(bar => bar.offsetHeight > parseFloat(getComputedStyle(bar).getPropertyValue('--bar-height')))
    if (!wrapped) fail('the narrow editor did not exercise a second toolbar row')
  }
  if (id === 'ui-workspace--adapter-expanded') {
    await page.keyboard.press('Escape')
    if (await page.locator('#agent-popover').isVisible()) fail('Escape did not dismiss the adapter panel')
  }
}

/** No accessible name may hold a space where the text only has a <wbr>. Playwright's own snapshot hides such spaces, so this asks the browser. */
async function checkBreakPoints(page, fail) {
  const gaps = await page.evaluate(() => {
    const word = (node, pattern) => pattern.exec(node?.textContent ?? '')?.[0] ?? ''
    return [...new Set([...document.querySelectorAll('#storybook-root wbr')].map((w) => `${word(w.previousSibling, /\S+$/)} ${word(w.nextSibling, /^\S+/)}`))]
  })
  if (gaps.length === 0) return
  const cdp = await page.context().newCDPSession(page)
  const { nodes } = await cdp.send('Accessibility.getFullAXTree')
  await cdp.detach()
  const names = nodes.map((n) => String(n.name?.value ?? ''))
  const spoken = gaps.filter((g) => names.some((n) => n.includes(g)))
  if (spoken.length) fail(`a break point is a space in an accessible name: ${spoken.slice(0, 3).map((g) => JSON.stringify(g)).join(', ')}`)
}

/**
 * The setup screens once with motion on (dark): the pass above runs with reduced motion, so
 * axe never saw the normal-motion path (for example the checking-state row spinners). checkStory
 * waits for the finite animations to end before axe runs, so axe judges the settled frame; the setup
 * motion runs for up to about 3.3 s (ADR-0048 section 4), past the usual cap, so this pass waits longer.
 */
async function checkWelcomeMotion(browser, origin, ids, fail) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, reducedMotion: 'no-preference' })
  const page = await context.newPage()
  let current = ''
  const failStory = (msg) => fail(`${current}: ${msg}`)
  page.on('request', (r) => {
    if (!r.url().startsWith(origin) && !r.url().startsWith('data:') && !r.url().startsWith('blob:')) failStory(`external request ${r.url()}`)
  })
  // As the main pass: a play function that threw is only reported on the channel.
  await page.addInitScript(() => {
    const hook = setInterval(() => {
      const channel = window.__STORYBOOK_ADDONS_CHANNEL__
      if (!channel) return
      clearInterval(hook)
      channel.on('playFunctionThrewException', (e) => {
        window.__apPlayError = String((e && e.message) || e)
      })
    }, 5)
  })
  page.on('pageerror', (e) => failStory(`page error ${e.message}`))
  page.on('console', (m) => m.type() === 'error' && failStory(`console error ${m.text()}`))
  for (const id of ids) {
    current = id
    await checkStory(page, origin, id, 'theme:dark', failStory, WELCOME_SETTLE_MS)
  }
  await context.close()
}

/**
 * Waits for finite animations (menu and dialog entrances, Settings panes and
 * notices) so axe measures final colours, not a fade. Bounded (2 s unless a
 * caller asks for more); infinite animations (a pulsing status dot, a flowing
 * edge) are left running.
 */
async function settleAnimations(page, limitMs = SETTLE_MS) {
  await page.evaluate(async (limit) => {
    const finite = document.getAnimations().filter((a) => a.playState === 'running' && a.effect?.getComputedTiming().iterations !== Infinity)
    await Promise.race([Promise.all(finite.map((a) => a.finished.catch(() => undefined))), new Promise((r) => setTimeout(r, limit))])
  }, limitMs)
}

// roadmap: F2.5c-AC5
// roadmap: F2.5c-AC6
// The profile menu in a real browser: keyboard model, focus return, the
// submenu's alignment, the theme switch and motion (on, and off under reduced motion).
async function checkProfileMenu(browser, origin, fail) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } })
  const page = await context.newPage()
  page.on('pageerror', (e) => fail(`page error ${e.message}`))
  const expect = (cond, msg) => cond || fail(msg)
  const focused = () => page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? document.activeElement?.tagName)
  const theme = () => page.evaluate(() => document.documentElement.dataset.theme)
  const menuOpen = async () => (await page.$('[data-testid="profile-menu"]:not(.closing)')) !== null
  const level = () => page.evaluate(() => [document.querySelector('[data-testid="profile-appearance"]').getBoundingClientRect().bottom, [...document.querySelectorAll('.pm-sub .mi')].pop().getBoundingClientRect().bottom])
  // A story that starts with the submenu open places it on first mount, too.
  await page.goto(`${origin}/iframe.html?id=ui-shell--profile-menu-appearance&viewMode=story&globals=theme:dark`)
  await page.waitForSelector('[data-testid="profile-submenu"]')
  await settleAnimations(page)
  const [lt, ll] = await level()
  expect(Math.abs(lt - ll) <= 1, `on first mount the submenu's last item (${ll}) is not level with its trigger (${lt})`)
  await page.goto(`${origin}/iframe.html?id=ui-shell--profile-menu-closed&viewMode=story&globals=theme:dark`)
  await page.waitForSelector('[data-testid="profile"]')

  // Open by click: the menu animates in and focus lands on its first item.
  await page.click('[data-testid="profile"]')
  await page.waitForSelector('[data-testid="profile-menu"]')
  expect((await page.evaluate(() => getComputedStyle(document.querySelector('.pm')).animationName)) === 'pm-in', 'the menu has no entrance animation')
  expect((await focused()) === 'profile-settings', `first item not focused on open: ${await focused()}`)
  expect((await page.getAttribute('[data-testid="profile"]', 'aria-expanded')) === 'true', 'button not expanded')
  // Arrows rove and wrap; Home and End jump.
  await page.keyboard.press('ArrowUp')
  expect((await focused()) === 'profile-about', `ArrowUp from the first item should wrap to About: ${await focused()}`)
  await page.keyboard.press('Home')
  expect((await focused()) === 'profile-settings', 'Home did not reach Settings')
  for (let i = 0; i < 2; i++) await page.keyboard.press('ArrowDown')
  expect((await focused()) === 'profile-appearance', `two ArrowDowns should reach Appearance: ${await focused()}`)
  // ArrowRight opens the submenu on the checked choice; it lines up with its trigger.
  await page.keyboard.press('ArrowRight')
  await page.waitForSelector('[data-testid="profile-submenu"]')
  await settleAnimations(page)
  expect((await focused()) === 'profile-theme-dark', `the checked choice should take focus: ${await focused()}`)
  // Nothing clips the menu or its submenu (the sidebar scrolls; both are fixed in the viewport):
  // the middle of each one's right edge is the menu itself.
  const unclipped = await page.evaluate(() => ['.pm', '.pm-sub'].every((sel) => {
    const el = document.querySelector(sel)
    const r = el.getBoundingClientRect()
    const hit = document.elementFromPoint(r.right - 8, r.top + r.height / 2)
    return hit !== null && el.contains(hit)
  }))
  expect(unclipped, 'the menu or its submenu is clipped or covered')
  const [trigger, last] = await level()
  expect(Math.abs(trigger - last) <= 1, `submenu's last item (${last}) is not level with its trigger (${trigger})`)
  // Picking Light paints it at once, closes the submenu and returns focus to its trigger; the menu stays open.
  await page.keyboard.press('ArrowUp')
  await page.keyboard.press('Enter')
  expect((await theme()) === 'light', `Light was not applied: ${await theme()}`)
  await page.waitForSelector('[data-testid="profile-submenu"]', { state: 'detached' })
  expect((await focused()) === 'profile-appearance', `focus did not return to Appearance: ${await focused()}`)
  expect(await menuOpen(), 'the menu closed after picking a theme')
  // Enter opens the submenu too; ArrowLeft closes only the submenu.
  await page.keyboard.press('Enter')
  await page.waitForSelector('[data-testid="profile-submenu"]')
  await page.keyboard.press('ArrowLeft')
  await page.waitForSelector('[data-testid="profile-submenu"]', { state: 'detached' })
  expect((await focused()) === 'profile-appearance', 'ArrowLeft did not return focus to the trigger')
  // Review M1: a submenu opened by pointer still takes the keyboard. ArrowRight and Enter on its
  // open trigger move focus to the checked choice; ArrowLeft brings it back.
  await page.click('[data-testid="profile-appearance"]')
  await page.waitForSelector('[data-testid="profile-submenu"]')
  expect((await focused()) === 'profile-appearance', `a pointer click should leave focus on the trigger: ${await focused()}`)
  await page.keyboard.press('ArrowRight')
  expect((await focused()) === 'profile-theme-light', `ArrowRight on a pointer-opened submenu should focus the checked choice: ${await focused()}`)
  await page.keyboard.press('ArrowLeft')
  await page.waitForSelector('[data-testid="profile-submenu"]', { state: 'detached' })
  await page.click('[data-testid="profile-appearance"]')
  await page.waitForSelector('[data-testid="profile-submenu"]')
  await page.keyboard.press('Enter')
  // Wait on the outcome, not a clock: focus reaches the checked choice (or the step fails).
  await page.waitForFunction(() => document.activeElement?.getAttribute('data-testid') === 'profile-theme-light', null, { timeout: 2000 }).catch(() => undefined)
  expect((await page.$('[data-testid="profile-submenu"]:not(.closing)')) !== null, 'Enter on an open trigger closed its submenu')
  expect((await focused()) === 'profile-theme-light', `Enter on an open trigger should focus the checked choice: ${await focused()}`)
  await page.keyboard.press('Escape')
  await page.waitForSelector('[data-testid="profile-submenu"]', { state: 'detached' })
  await page.keyboard.press('Home')
  for (let i = 0; i < 2; i++) await page.keyboard.press('ArrowDown')
  // Escape closes the menu (with an exit animation) and returns focus to the profile button.
  await page.keyboard.press('Escape')
  expect((await page.$('.pm.closing')) !== null, 'the menu left without an exit animation')
  await page.waitForSelector('[data-testid="profile-menu"]', { state: 'detached' })
  expect((await focused()) === 'profile', `Escape did not return focus to the profile button: ${await focused()}`)
  expect((await page.getAttribute('[data-testid="profile"]', 'aria-expanded')) === 'false', 'button still expanded')
  // ArrowUp on the button opens on the last item; a press outside closes.
  await page.keyboard.press('ArrowUp')
  await page.waitForSelector('[data-testid="profile-menu"]')
  expect((await focused()) === 'profile-about', `ArrowUp on the button should focus the last item: ${await focused()}`)
  await page.mouse.click(1200, 40)
  await page.waitForSelector('[data-testid="profile-menu"]', { state: 'detached' })
  // Back to Dark by pointer; the disabled Help item does nothing.
  await page.click('[data-testid="profile"]')
  await page.click('[data-testid="profile-help"]', { force: true })
  expect(await menuOpen(), 'the disabled Help item closed the menu')
  await page.click('[data-testid="profile-appearance"]')
  await page.click('[data-testid="profile-theme-dark"]')
  expect((await theme()) === 'dark', 'Dark was not applied')
  // roadmap: F2.5c-AC8
  // In the whole app: About closes on a backdrop press and focus returns to the profile button;
  // app shortcuts do nothing while a window is open; a window closed just before a shortcut
  // never closes the next one (review m1, m2).
  await page.emulateMedia({ reducedMotion: 'no-preference' })
  await page.goto(`${origin}/iframe.html?id=screens--full-app-shell&viewMode=story&globals=theme:dark`)
  await page.waitForSelector('[data-testid="profile"]')
  const openAbout = async () => {
    await page.click('[data-testid="profile"]')
    await page.click('[data-testid="profile-about"]')
    await page.waitForSelector('[data-testid="about-dialog"][open]')
    await settleAnimations(page)
  }
  await openAbout()
  const route = () => page.evaluate(() => document.querySelector('main')?.innerHTML.length)
  const before = await route()
  await page.keyboard.press('ControlOrMeta+,')
  await page.keyboard.press('ControlOrMeta+/')
  expect((await page.$('[data-testid="shortcuts-dialog"]')) === null, 'Ctrl/Cmd+/ opened a second window over About')
  expect((await route()) === before, 'Ctrl/Cmd+, changed the screen behind About')
  await page.mouse.click(4, 4)
  await page.waitForSelector('[data-testid="about-dialog"]', { state: 'detached' })
  expect((await focused()) === 'profile', `focus did not return to the profile button after a backdrop press: ${await focused()}`)
  await openAbout()
  await page.click('[data-testid="about-dialog-close"]')
  await page.keyboard.press('ControlOrMeta+/')
  // The shortcut list's entrance (160 ms) outlasts About's old exit timer (140 ms): once it has
  // settled, a late onClose from About would already have closed it.
  await page.waitForSelector('[data-testid="shortcuts-dialog"][open]')
  await settleAnimations(page)
  expect((await page.$('[data-testid="shortcuts-dialog"][open]')) !== null, 'the closing About window closed the shortcut list opened after it')
  await page.keyboard.press('Escape')
  await page.waitForSelector('[data-testid="shortcuts-dialog"]', { state: 'detached' })

  // Review N1: an app shortcut closes the menu even when focus is outside it.
  await page.goto(`${origin}/iframe.html?id=screens--full-app-shell&viewMode=story&globals=theme:dark`)
  await page.waitForSelector('[data-testid="profile"]')
  await page.click('[data-testid="profile"]')
  await page.waitForSelector('[data-testid="profile-menu"]')
  await page.click('.pm-who')
  await page.keyboard.press('ControlOrMeta+/')
  await page.waitForSelector('[data-testid="profile-menu"]', { state: 'detached' })
  await page.waitForSelector('[data-testid="shortcuts-dialog"][open]')
  await page.keyboard.press('Escape')
  await page.waitForSelector('[data-testid="shortcuts-dialog"]', { state: 'detached' })

  // Review m4: the YAML editor's CodeMirror base theme follows the app theme.
  const editorClasses = async (theme) => {
    await page.goto(`${origin}/iframe.html?id=screens-editor--opened&viewMode=story&globals=theme:${theme}`)
    // The editor opens in the Visual view (F2.1b); Split puts the YAML on screen.
    await page.click('[data-testid="view-split"]')
    await page.waitForSelector('.cm-editor')
    return page.evaluate(() => [...document.querySelector('.cm-editor').classList].sort().join(' '))
  }
  const darkEditor = await editorClasses('dark')
  const lightEditor = await editorClasses('light')
  expect(darkEditor !== lightEditor, `the YAML editor looks the same in both themes (${darkEditor})`)

  // Reduced motion: no animation, and the menu leaves at once.
  await page.goto(`${origin}/iframe.html?id=ui-shell--profile-menu-closed&viewMode=story&globals=theme:dark`)
  await page.waitForSelector('[data-testid="profile"]')
  await page.click('[data-testid="profile"]')
  await page.waitForSelector('[data-testid="profile-menu"]')
  await page.emulateMedia({ reducedMotion: 'reduce' })
  expect((await page.evaluate(() => getComputedStyle(document.querySelector('.pm')).animationName)) === 'none', 'the menu animates under reduced motion')
  await page.keyboard.press('Escape')
  await page.waitForSelector('[data-testid="profile-menu"]', { state: 'detached', timeout: 50 }).catch(() => fail('the menu lingered under reduced motion'))
  await context.close()
}
