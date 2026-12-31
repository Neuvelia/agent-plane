import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

// F2.1: no graph rule lives in TypeScript. Whether two ports connect, which
// nodes are valid or what an edge means is always the engine's answer. This
// scans the renderer sources for the validator's diagnostic codes and for
// port-type comparison; stories, fixtures and the Storybook bridge are recordings and are skipped.
const files = (dir: string): string[] =>
  readdirSync(dir).flatMap((n) => {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) return files(p)
    return /\.(ts|tsx)$/.test(n) && !/\.stories\.tsx$/.test(n) && !/[\\/]storybook[\\/]/.test(p) ? [p] : []
  })

describe('no graph rules in the renderer', () => {
  const sources = files(join(__dirname, '..', 'src')).map((p) => ({ p, text: readFileSync(p, 'utf8') }))

  // Capture diagnostics (E_DIFF_*, ADR-0026 Q9) are not validator codes: only diffView.tsx may name them, to localize them.
  // The refusal codes of a resume (E_RESUME_*, F3.3a) are not validator codes either: only resumeModel.ts may name them, to explain them.
  const notValidator: [file: string, codes: RegExp][] = [['diffView.tsx', /E_DIFF_[A-Z_]+/g], ['resumeModel.ts', /E_RESUME_[A-Z_]+/g]]
  const validatorCodes = (s: { p: string; text: string }) => notValidator.reduce((text, [file, codes]) => (s.p.endsWith(file) ? text.replace(codes, '') : text), s.text)
  it('never names a validator diagnostic code', () => {
    const hits = sources.filter((s) => !s.p.endsWith('hints.ts') && /['"`][EW]_[A-Z][A-Z_]{4,}['"`]/.test(validatorCodes(s))).map((s) => s.p)
    expect(hits).toEqual([])
  })
  // F2.3 requirement 7: the hint list derives from exactly two diagnostic codes, named in one file and nowhere else.
  it('names only the two hint codes, and only in hints.ts', () => {
    const named = sources.filter((s) => /['"`][EW]_[A-Z][A-Z_]{4,}['"`]/.test(validatorCodes(s).replace(/^\s*\/\/.*$/gm, ''))).map((s) => s.p.split(/[\\/]/).pop())
    expect(named).toEqual(['hints.ts'])
    const hints = sources.find((s) => s.p.endsWith('hints.ts'))!
    expect([...hints.text.matchAll(/'([EW]_[A-Z_]+)'/g)].map((m) => m[1]).sort()).toEqual(['E_REQUIRED_INPUT_UNBOUND', 'W_DECLARED_OUTPUT_UNUSED'])
  })

  it('never compares port types or decides connectability', () => {
    const hits = sources.filter((s) => /\.type\s*[!=]==?\s*[a-z]+\.type\b|canConnect\s*=|isCompatible|typesMatch/.test(s.text)).map((s) => s.p)
    expect(hits).toEqual([])
  })

  // F2.12: the template picker copies bundled text and replaces one `id:` line. It
  // never parses template YAML, names a node type to decide anything or lists a config key.
  const picker = sources.filter((s) => /[\\/](templates\.ts|templatePreview\.ts|TemplatePicker\.tsx|TemplateSetup\.tsx|StartScreen\.tsx)$/.test(s.p))
  it('scans the template picker', () => {
    expect(picker.map((s) => s.p.split(/[\\/]/).pop()).sort()).toEqual(['StartScreen.tsx', 'TemplatePicker.tsx', 'TemplateSetup.tsx', 'templatePreview.ts', 'templates.ts'])
  })
  it('the template picker never parses YAML or branches on a node type or config key', () => {
    const hits = picker.filter((s) => /from ['"](yaml|js-yaml|@codemirror\/lang-yaml)['"]|YAML\.parse|JSON\.parse|\.type\s*[!=]==?\s*['"`]|config\??\.\w+|workspace|allowed_paths/.test(s.text)).map((s) => s.p)
    expect(hits).toEqual([])
  })

  // F2.13 requirement 11: the repository fill of a template takes its places only from the index's
  // placeholder paths. It never reads the template text, parses YAML or branches on a node type.
  it('the template repository fill reads only the index', () => {
    const fill = sources.find((s) => s.p.endsWith('templateFill.ts'))!
    expect(fill.text).toMatch(/from '\.\.\/\.\.\/\.agents\/templates\/index\.json'/)
    expect(fill.text).not.toMatch(/\.yaml|from ['"](yaml|js-yaml|@codemirror\/lang-yaml)['"]|YAML\.parse|JSON\.parse|\.type\s*[!=]==?|from ['"]\.\/templates['"]/)
    // The config keys it may name: the Agent workspace of requirement 11, and the adapter and
    // sign-in names of F2.12 requirement 11 (ADR-0089).
    const keys = [...fill.text.matchAll(/config\\?\.(\w+)|path: \['(\w+)'\]/g)].map((m) => m[1] ?? m[2])
    expect(new Set(keys)).toEqual(new Set(['workspace', 'adapter', 'environment_refs']))
  })

  // F2.3: the bindings files read the engine's answers (list_connections, diagnostics, the batch itself).
  // They may map references to operations, but never compare port types, name a validator code or search for a cycle.
  const bindingFiles = sources.filter((s) => /[\\/]editor[\\/](bindings|connections|selection|graphData|hints)\.ts$|[\\/]editor[\\/](BindingsPanel|AddBindingForm|TargetOptions|NeedsConnection|GraphInputsCard|GraphOutputsCard)\.tsx$/.test(s.p))
  it('scans the bindings panel files', () => {
    expect(bindingFiles.map((s) => s.p.split(/[\\/]/).pop()).sort()).toEqual(['AddBindingForm.tsx', 'BindingsPanel.tsx', 'GraphInputsCard.tsx', 'GraphOutputsCard.tsx', 'NeedsConnection.tsx', 'TargetOptions.tsx', 'bindings.ts', 'connections.ts', 'graphData.ts', 'hints.ts', 'selection.ts'])
  })
  const code = (text: string) => {
    const bare = text.replace(/^\s*\/\/.*$/gm, '').replace(/\/\*\*[\s\S]*?\*\//g, '')
    return /\.type\s*[!=]==?|\btype\s*[!=]==?\s*\w+\.type|[EW]_[A-Z]{3,}|\.code\s*[!=]==?/.test(bare) || /cycle/i.test(bare)
  }
  it('the bindings files never compare types, name a code or look for cycles', () => {
    const hits = bindingFiles.filter((s) => !s.p.endsWith('hints.ts')).filter((s) => code(s.text)).map((s) => s.p)
    expect(hits).toEqual([])
  })

  // F2.3b (ADR-0040): a JSON Pointer is the engine's to parse and resolve. No renderer file unescapes
  // a pointer token or walks a value along one; the select files only send the text and show the answer.
  it('[F2.3b-AC9] never parses or resolves a JSON Pointer', () => {
    const hits = sources.filter((s) => /~0|~1|\.split\(\s*['"`]\/['"`]\s*\)|replace(All)?\(\s*\/?['"`]?~/.test(s.text.replace(/^\s*\/\/.*$/gm, ''))).map((s) => s.p)
    expect(hits).toEqual([])
    const select = sources.filter((s) => /[\\/]editor[\\/](selectable\.ts|SelectEditor\.tsx)$/.test(s.p))
    expect(select.map((s) => s.p.split(/[\\/]/).pop()).sort()).toEqual(['SelectEditor.tsx', 'selectable.ts'])
  })

  // F2.2: the inspector renders the sidecar's descriptors. It must not branch on
  // a node type or name a config key to decide what is valid.
  const inspector = sources.filter((s) => s.p.includes(join('editor', 'inspector')))
  it('scans the inspector', () => {
    expect(inspector.length).toBeGreaterThanOrEqual(5)
  })
  it('the inspector never branches on a node type', () => {
    const hits = inspector.filter((s) => /\.type\s*[!=]==?\s*['"`](shell|agent|gate|human)['"`]|case\s+['"`](shell|agent|gate|human)['"`]/.test(s.text)).map((s) => s.p)
    expect(hits).toEqual([])
  })
  // fieldText.ts is the help catalogue, keyed by descriptor ids such as shell.config.command.
  it('the inspector never checks a config value by key', () => {
    const hits = inspector.filter((s) => !s.p.endsWith('fieldText.ts')).filter((s) => /config\??\.(command|adapter|workspace|task|kind|prompt|check_id|allowed_paths)\b|config\[['"`][a-z_]+['"`]\]/.test(s.text)).map((s) => s.p)
    expect(hits).toEqual([])
  })

  // F3.9c (ADR-0039): permissions, their states and sources are the engine's answer. No renderer file reads a
  // graph's policy to evaluate it, and only the translation table names an enforcement state.
  it('[F3.9c-AC2] imports and holds no policy evaluation', () => {
    // Comments and the field descriptor ids ('node.config.policy') are not code that reads a policy.
    const read = (text: string) => text.replace(/^\s*\/\/.*$/gm, '').replace(/'node\.config\.policy[\w.]*'/g, '')
    const hits = sources.filter((s) => /\b(config|definition|def)\??(\.policy\b|\[['"]policy['"]\])|ReadGraphPolicy|EffectiveMode/.test(read(s.text))).map((s) => s.p)
    expect(hits).toEqual([])
    // `contained` is left out: it is also a word of the blast radius.
    const naming = sources.filter((s) => !/[\\/]i18n[\\/]/.test(s.p) && /\b(prevented|delegated|unobserved|unenforceable)\b:|['"`](prevented|delegated|unobserved|unenforceable)['"`]/.test(s.text)).map((s) => s.p.split(/[\\/]/).pop())
    expect(naming).toEqual(['permissionsText.ts'])
  })
})
