// THIRD_PARTY_NOTICES must name every dependency at its current version and hold
// the installed license texts of the npm packages and fonts.
import { readFileSync, readdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { fontProblems, packageProblems, shippedDevDependencies, textProblems } from '../scripts/license-policy.mjs';

const desktop = resolve(__dirname, '..');
const read = (path: string) => readFileSync(resolve(desktop, path), 'utf8').replace(/\r\n/g, '\n');
const notices = read('../THIRD_PARTY_NOTICES');
const licenses = (dir: string) =>
  readdirSync(resolve(desktop, dir))
    .filter((name) => /^(licen[sc]e|copying|notice)/i.test(name))
    .sort();
const text = (path: string) => read(path).trim();
const rule = '-'.repeat(78);
const hasEntry = (title: string, body: string) => notices.includes(`${title}\n${rule}\n\n${body}\n`);
const lock = JSON.parse(read('package-lock.json')) as {
  packages: Record<string, { dev?: boolean; version: string; license?: string }>;
};
const shipped = Object.entries(lock.packages)
  .filter(([path, meta]) => path !== '' && !meta.dev)
  .map(([path, meta]) => ({ path, name: path.split('node_modules/').pop(), ...meta }));
const requiredModules = [...read('../go.mod').matchAll(/^\s+([a-z][\w./-]+) (v\S+)/gm)];
const listed = (prefix: string) =>
  [...notices.matchAll(new RegExp(`^${prefix} (\\S+ \\S+)`, 'gm'))].map((match) => match[1]).sort();

describe('third-party notices [REL1-AC8]', () => {
  it('lists the Go modules go.mod requires', () => {
    const required = requiredModules.map((m) => `${m[1]} ${m[2]}`);
    expect(required.length).toBeGreaterThan(0);
    expect(listed('Go module')).toEqual(required.sort());
  });

  it('lists the production npm packages of the lock file', () => {
    expect(listed('npm package')).toEqual(shipped.map((p) => `${p.name} ${p.version}`).sort());
  });

  it('holds the installed license text of every npm package', () => {
    const differing = shipped.filter((p) => {
      const body = licenses(p.path).map((file) => text(`${p.path}/${file}`)).join('\n\n');
      return body === '' || !hasEntry(`npm package ${p.name} ${p.version} (${p.license})`, body);
    });
    expect(differing.map((p) => p.name)).toEqual([]);
  });

  it('holds the license text of every bundled font', () => {
    const fonts = licenses('src/design/fonts');
    expect(fonts.length).toBeGreaterThan(0);
    const differing = fonts.filter((file) => !hasEntry(`Bundled font: ${file}`, text(`src/design/fonts/${file}`)));
    expect(differing).toEqual([]);
  });
});

// The entries of the notices whose text a person approves.
const approvedEntries = notices
  .split(`${rule}\n`)
  .flatMap((title, i, parts) => (/^(Go (module|standard)|Bundled font:) /.test(title) && i % 2 === 1 ? [{ name: title.trim(), text: String(parts[i + 1]) }] : []));

describe('licenses of shipped software [REL1-AC16]', () => {
  it('accepts every dependency of today', () => {
    expect(packageProblems(shipped.map((p) => ({ name: p.path, license: p.license })))).toEqual([]);
    expect(approvedEntries).toHaveLength(1 + requiredModules.length + licenses('src/design/fonts').length);
    expect(textProblems(approvedEntries)).toEqual([]);
    expect(fontProblems(readdirSync(resolve(desktop, 'src/design/fonts')))).toEqual([]);
  });

  it('checks Electron, which is shipped although it is a development dependency', () => {
    expect(shippedDevDependencies).toContain('electron');
    const checked = shippedDevDependencies.map((name) => ({ name, license: lock.packages[`node_modules/${name}`]?.license }));
    expect(packageProblems(checked)).toEqual([]);
  });

  it('refuses a license that is not accepted, a missing one and an expression', () => {
    const problems = packageProblems([
      { name: 'fine', license: 'MIT' },
      { name: 'copyleft', license: 'GPL-3.0-only' },
      { name: 'silent' },
      { name: 'choice', license: '(MIT OR GPL-3.0-only)' },
    ]);
    expect(problems).toEqual([
      'npm package copyleft: license GPL-3.0-only is not accepted',
      'npm package silent: license not stated is not accepted',
      'npm package choice: license (MIT OR GPL-3.0-only) is not accepted',
    ]);
  });

  it('refuses the changed license of a known Go module, but not other line breaks', () => {
    const known = approvedEntries.filter(({ name }) => name.startsWith('Go module golang.org/x/sys'));
    expect(known).toHaveLength(1);
    expect(textProblems(known.map(({ name, text: body }) => ({ name, text: body.replace(/\n/g, '\r\n') })))).toEqual([]);
    const changed = textProblems(known.map(({ text: body }) => ({ name: 'changed', text: `${body} Not for resale.` })));
    expect(changed).toEqual([expect.stringMatching(/^changed: its license text is not approved \(hash [0-9a-f]{64}\)$/)]);
  });

  it('refuses a font of another family and one whose license file is gone', () => {
    expect(fontProblems(['geist-latin-wght-normal.woff2', 'other-latin-wght-normal.woff2', 'LICENSE-Geist-Mono.txt'])).toEqual([
      'bundled font geist-latin-wght-normal.woff2: no license file is known for it',
      'bundled font other-latin-wght-normal.woff2: no license file is known for it',
    ]);
  });

  it('puts the full Apache License 2.0 into the notices', () => {
    const apache = text('scripts/Apache-2.0.txt');
    expect(apache).toContain('TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION');
    expect(hasEntry('Apache License 2.0, for the parts named above', apache)).toBe(true);
  });
});
