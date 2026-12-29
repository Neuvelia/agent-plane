// Reads the "Owner decisions" section of a needs-owner issue
// (docs/roadmap/issue-triage.md) and says what the ticked options lead to.
// Pure functions only; the GitHub calls live in issue-labels.cjs.

// "##" in comments and agent-written bodies, "###" where an issue form renders
// the "Owner decisions" field. The section ends at the next heading.
const SECTION = /^#{2,3}\s+Owner decisions\s*$/;
const NEXT_SECTION = /^#{1,3}\s/;
const DECISION = /^\*\*(D\d+)\./;
const OPTION = /^\s*[-*]\s+\[( |x|X)\]\s+(?:([A-Z])[:.)])?/;
const MARKER = /`→\s*([A-Za-z]+)`$/;
// What a reader may take for a decision or an option although it is written in a
// form the two patterns above do not read (`### D2.`, `__D2.__`, `+ [ ]`).
const DECISION_LIKE = /^(?:[^\p{L}\p{N}]|\d+[.)]\s)*D\d+\b/iu;
const BOX = /\[[\sxX]\]/;
const OUTCOMES = new Set(['ready', 'adr', 'spec', 'split', 'blocked', 'close']);

// The text is untrusted and may be one long line, so every pattern here has to
// run in linear time: no two adjacent repeats that can match the same characters.
const FENCE = /^ {0,3}(`{3,}(?=[^`]*$)|~{3,})/;
const COMMENT_BLOCK = /^ {0,3}<!--/;
const CODE_SPAN = /(?<![`\\])(`+)(?!`)[^`]+\1(?!`)/g;
const HIDING_MARKUP = /<[!?]/;
const TAG = /<\/?[A-Za-z][A-Za-z0-9-]*(?=[\s/>]|$)/;
const LINE_SEPARATOR = /[\u2028\u2029]/;

// withoutComments removes the HTML comments that are closed on the same line.
function withoutComments(line) {
  let kept = '';
  let from = 0;
  for (;;) {
    const open = line.indexOf('<!--', from);
    const close = open === -1 ? -1 : line.indexOf('-->', open + 4);
    if (close === -1) return kept + line.slice(from);
    kept += line.slice(from, open);
    from = close + 3;
  }
}

// blockEnd returns the index of the last line of the block opened at start: the
// first line that closes it, or the last line of the text when none does.
function blockEnd(lines, start, closes) {
  const end = lines.findIndex((line, index) => index >= start && closes(line));
  return end === -1 ? lines.length - 1 : end;
}

// visibleLines returns the lines a reader sees as text: without fenced code and
// HTML comments, which GitHub hides to the end of the text when unclosed. It
// returns null when other hidden markup is left (for example a comment opened in
// the middle of a line), because then the reader may see something else. So does
// U+2028 or U+2029: a browser may break the line there, GitHub's Markdown does not.
function visibleLines(text) {
  if (LINE_SEPARATOR.test(text || '')) return null;
  const lines = (text || '').split(/\r\n|\r|\n/);
  const visible = [];
  for (let index = 0; index < lines.length; index += 1) {
    const fence = FENCE.exec(lines[index]);
    if (fence) {
      const close = new RegExp(`^ {0,3}${fence[1][0]}{${fence[1].length},}\\s*$`);
      index = blockEnd(lines, index + 1, (line) => close.test(line));
      continue;
    }
    if (COMMENT_BLOCK.test(lines[index])) {
      index = blockEnd(lines, index, (line) => line.includes('-->'));
      // GitHub renders the rest of the closing line as HTML, not as Markdown.
      const rest = lines[index].split('-->').slice(1).join('-->');
      if (HIDING_MARKUP.test(withoutComments(rest)) || TAG.test(rest)) return null;
      continue;
    }
    const line = withoutComments(lines[index]);
    if (HIDING_MARKUP.test(line.replace(CODE_SPAN, ''))) return null;
    visible.push(line);
  }
  return visible;
}

// section returns the lines of the only Owner decisions section, or null when
// there is none or more than one: then it is unclear which one was answered. A
// raw HTML tag in the section is refused too: it can hide text in an attribute.
function section(text) {
  const lines = visibleLines(text);
  if (lines === null) return null;
  const starts = lines.flatMap((line, index) => (SECTION.test(line) ? [index] : []));
  if (starts.length !== 1) return null;
  const rest = lines.slice(starts[0] + 1);
  const end = rest.findIndex((line) => NEXT_SECTION.test(line) && !DECISION_LIKE.test(line));
  const body = end === -1 ? rest : rest.slice(0, end);
  return body.some((line) => TAG.test(line.replace(CODE_SPAN, ''))) ? null : body;
}

// parse returns the decisions in order: [{id, options: [{key, checked, outcome}]}],
// or null when the text has no single, visible Owner decisions section. An option
// without a known marker has outcome "unknown", which never counts as ready. A
// line that only looks like a decision or an option adds an unreadable decision,
// which keeps the answers incomplete.
function parse(text) {
  const body = section(text);
  if (body === null) return null;
  const decisions = [];
  for (const line of body) {
    const header = DECISION.exec(line.trim());
    if (header) {
      decisions.push({ id: header[1], options: [] });
      continue;
    }
    const option = OPTION.exec(line);
    if (!option && (DECISION_LIKE.test(line) || BOX.test(line.replace(CODE_SPAN, '')))) {
      decisions.push({ id: '?', options: [], unreadable: true });
    }
    if (!option || decisions.length === 0) continue;
    const marker = MARKER.exec(line.trimEnd());
    const outcome = marker ? marker[1].toLowerCase() : '';
    decisions[decisions.length - 1].options.push({
      key: option[2] || String(decisions[decisions.length - 1].options.length + 1),
      checked: option[1] !== ' ',
      outcome: OUTCOMES.has(outcome) ? outcome : 'unknown',
    });
  }
  return decisions;
}

// evaluate returns null without decisions, {complete: false} unless every
// decision has exactly one ticked option, and otherwise the chosen options and
// whether all of them lead to ready.
function evaluate(decisions) {
  if (!decisions || decisions.length === 0) return null;
  const chosen = [];
  for (const decision of decisions) {
    const ticked = decision.options.filter((option) => option.checked);
    if (decision.unreadable || ticked.length !== 1) return { complete: false };
    chosen.push({ id: decision.id, key: ticked[0].key, outcome: ticked[0].outcome });
  }
  return { complete: true, ready: chosen.every((item) => item.outcome === 'ready'), chosen };
}

// ticksChanged says whether the edit from before to after set the ticks. With
// the same decisions and options it compares the boxes. When those differ, old
// and new ticks cannot be matched, so the ticks count only if the old text had
// none anywhere, not even in a hidden or malformed section.
function ticksChanged(before, after) {
  const now = options(after);
  const was = options(before);
  if (was.length > 0 && was.length === now.length && was.every((option, index) => option.name === now[index].name)) {
    return was.some((option, index) => option.checked !== now[index].checked);
  }
  return now.some((option) => option.checked) && !hasTickedOption(before);
}

function hasTickedOption(text) {
  return text.split('\n').some((line) => {
    const box = line.search(/\[[xX]\]/);
    return box !== -1 && line.includes('→', box);
  });
}

function options(text) {
  return (parse(text) || []).flatMap(({ id, options: list }) => list.map(({ key, checked }) => ({ name: `${id}${key}`, checked })));
}

// summary is a stable one-line key of the chosen options, used to post the
// follow-up comment only once per set of answers.
function summary(chosen) {
  return chosen.map((item) => `${item.id}=${item.key}:${item.outcome}`).join(';');
}

module.exports = { parse, evaluate, ticksChanged, summary };
