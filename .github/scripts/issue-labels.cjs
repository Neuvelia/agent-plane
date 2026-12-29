// Deterministic issue triage labels (docs/roadmap/issue-triage.md).
//
// The decision is a pure function of the issue's current labels, the event and
// the issue body, so it is tested without GitHub (issue-labels.test.cjs). No
// model judges anything here: the workflow only keeps the labels consistent
// with the rules a person or an agent applied.

const decisions = require('./owner-decisions.cjs');

const READY = 'claude-ready';
const OWNER = 'needs-owner';
const TRIAGE = 'triage';

// Labels that always mean the owner has to act first; claude-ready never
// survives next to one of them.
const BLOCKING = ['needs_decision', 'epic', 'spike', 'feature'];

const LABELS = [
  { name: READY, color: '0e8a16', description: 'Bounded task Claude can take autonomously (docs/roadmap/issue-triage.md)' },
  { name: OWNER, color: 'd93f0b', description: "Needs the owner's decision, environment or review before work" },
  { name: TRIAGE, color: 'fbca04', description: 'Not classified yet: claude-ready or needs-owner' },
];

// The issue forms (.github/ISSUE_TEMPLATE) render the dropdown as
// "### Autonomy" followed by the chosen option.
const AUTONOMY = /^###\s+Autonomy\s*$/;

function autonomyChoice(body) {
  const lines = (body || '').split('\n');
  const heading = lines.findIndex((line) => AUTONOMY.test(line));
  if (heading === -1) return null;
  const answer = (lines.slice(heading + 1).find((line) => line.trim() !== '') || '').trim();
  if (answer.startsWith('Claude can take it')) return READY;
  if (answer.startsWith('Needs me')) return OWNER;
  return null;
}

// plan returns the labels to add and remove so that the issue ends with
// exactly one of claude-ready / needs-owner, or with triage when neither. The
// repository is public, so a form answer of claude-ready counts only when
// authorTrusted says that the person who opened the issue has write access.
function plan({ labels, action, eventLabel, body, authorTrusted = false }) {
  const have = new Set(labels);
  if (action === 'opened' && !have.has(READY) && !have.has(OWNER)) {
    const choice = autonomyChoice(body);
    if (choice === OWNER || (choice === READY && authorTrusted)) have.add(choice);
  }
  if (BLOCKING.some((name) => have.has(name))) {
    have.delete(READY);
    have.add(OWNER);
  }
  if (have.has(READY) && have.has(OWNER)) {
    // A person switching the class adds one label and removes the other; the
    // label added by this event is the newer decision.
    have.delete(action === 'labeled' && eventLabel === READY ? OWNER : READY);
  }
  if (have.has(READY) || have.has(OWNER)) have.delete(TRIAGE);
  else have.add(TRIAGE);

  const before = new Set(labels);
  return {
    add: [...have].filter((name) => !before.has(name)).sort(),
    remove: [...before].filter((name) => !have.has(name)).sort(),
  };
}

// decide applies the owner's ticked decisions to a needs-owner issue. It
// returns the labels the issue should have and a follow-up note (or null). It
// only acts when every decision has exactly one ticked option; the note carries
// a hidden key so the same answers are reported once. recheck is the note to post
// instead when the issue turns out to have changed since the ticks were set.
function decide({ labels, text }) {
  const result = decisions.evaluate(decisions.parse(text));
  if (!result || !result.complete || !labels.includes(OWNER)) return { labels, note: null };
  const key = `<!-- owner-decisions: ${decisions.summary(result.chosen)} -->`;
  if (!result.ready) {
    const steps = result.chosen
      .filter((item) => item.outcome !== 'ready')
      .map((item) => `${item.id} → ${item.outcome}`)
      .join(', ');
    return { labels, note: `${key}\nAll owner decisions are ticked. Next steps before an agent can take this issue: ${steps}. It stays \`needs-owner\`.` };
  }
  const blocking = BLOCKING.filter((name) => labels.includes(name));
  if (blocking.length > 0) {
    const names = blocking.map((name) => `\`${name}\``).join(', ');
    return { labels, note: `${key}\nAll chosen options lead to \`claude-ready\`, but ${names} keeps the issue \`needs-owner\`. Remove it if the decision leaves a bounded task.` };
  }
  const next = labels.filter((name) => name !== OWNER).concat(READY);
  return {
    labels: next,
    note: `${key}\nAll owner decisions are ticked and lead to \`claude-ready\`. The issue is now \`claude-ready\`.`,
    recheck: `<!-- owner-decisions-recheck: ${decisions.summary(result.chosen)} -->\nAll owner decisions are ticked and lead to \`claude-ready\`, but the title or text of the issue changed after that. Please read it again and set \`claude-ready\` by hand if it is still right.`,
  };
}

// TRUSTED is the minimum permission of the person whose edit or new issue may
// make it claude-ready: anyone can open an issue or tick boxes in their own text.
const TRUSTED = new Set(['admin', 'maintain', 'write']);

async function ensureLabels(github, repo) {
  for (const label of LABELS) {
    try {
      await github.rest.issues.getLabel({ ...repo, name: label.name });
    } catch (error) {
      if (error.status !== 404) throw error;
      await github.rest.issues.createLabel({ ...repo, ...label });
    }
  }
}

// userTrusted says whether the user has write access. A deleted account (null)
// has none; an API error other than 404 fails the run.
async function userTrusted(github, repo, user) {
  if (!user || !user.login) return false;
  try {
    const { data } = await github.rest.repos.getCollaboratorPermissionLevel({ ...repo, username: user.login });
    return TRUSTED.has(data.permission);
  } catch (error) {
    if (error.status === 404) return false;
    throw error;
  }
}

// answeredText returns the text whose ticked boxes this event set, or null: the
// new text of an edited comment or issue body whose ticks this edit changed.
// Ticks that were already there may come from anyone. The new text comes from
// the event, because the issue may have been edited again since.
function answeredText({ eventName, payload }) {
  if (payload.action !== 'edited' || !payload.changes || !payload.changes.body) return null;
  const { from } = payload.changes.body;
  if (from === undefined) return null;
  const edited = { issues: payload.issue, issue_comment: payload.comment }[eventName];
  if (!edited) return null;
  return decisions.ticksChanged(from || '', edited.body || '') ? edited.body : null;
}

// contentEdited says whether this event changed the title or the text of the issue.
function contentEdited({ eventName, payload }) {
  const changes = payload.changes || {};
  return eventName === 'issues' && payload.action === 'edited' && Boolean(changes.body || changes.title);
}

async function postOnce(github, repo, number, note) {
  const key = note.split('\n')[0];
  const comments = await github.paginate(github.rest.issues.listComments, { ...repo, issue_number: number, per_page: 100 });
  if (comments.some((comment) => (comment.body || '').includes(key))) return;
  const footer = '\n\n---\n_Posted by the `issue-labels` workflow (docs/roadmap/issue-triage.md)._';
  await github.rest.issues.createComment({ ...repo, issue_number: number, body: note + footer });
}

// removeLabel accepts that another run has already removed the label.
async function removeLabel(github, repo, number, name) {
  try {
    await github.rest.issues.removeLabel({ ...repo, issue_number: number, name });
  } catch (error) {
    if (error.status !== 404) throw error;
  }
}

// applyLabels takes claude-ready away before anything else can fail. After
// adding labels it asks stillValid; when that is false or fails, it takes the
// added labels away again, keeps the old ones and returns null.
async function applyLabels(github, repo, number, before, after, stillValid) {
  const add = after.filter((name) => !before.includes(name));
  const remove = before.filter((name) => !after.includes(name));
  if (remove.includes(READY)) await removeLabel(github, repo, number, READY);
  if (add.length > 0) await github.rest.issues.addLabels({ ...repo, issue_number: number, labels: add });
  let valid = false;
  try {
    valid = await stillValid();
  } finally {
    if (!valid) for (const name of add) await removeLabel(github, repo, number, name);
  }
  if (!valid) return null;
  for (const name of remove.filter((other) => other !== READY)) await removeLabel(github, repo, number, name);
  return { add, remove };
}

// sameContent says whether the issue still has the title and text of the event.
function sameContent(seen, now) {
  return seen.title === now.title && (seen.body || '') === (now.body || '');
}

// run handles one issues or issue_comment event. It reads the labels again
// instead of trusting the payload's, because several events of one edit run one
// after another. The text of an edit is parsed only when its sender is trusted.
//
// claude-ready from ticked decisions approves the issue the owner saw, which is
// the one in the event (also in a comment event). An author without write access
// can edit it at any time, so it is compared right before and after labelling: an
// edit before the label is seen here, a later one starts a run that sees the label.
async function run({ github, context, core }) {
  const repo = context.repo;
  const { payload } = context;
  const number = payload.issue.number;
  const readIssue = async () => (await github.rest.issues.get({ ...repo, issue_number: number })).data;

  let lookupError = null;
  const senderTrusted = payload.action === 'edited' && (await userTrusted(github, repo, payload.sender).catch((error) => {
    lookupError = error;
    return false;
  }));
  const text = senderTrusted ? answeredText(context) : null;
  const editsTrusted = text !== null && (await userTrusted(github, repo, payload.issue.user));
  await ensureLabels(github, repo);
  const issue = await readIssue();
  const current = issue.labels.map((label) => (typeof label === 'string' ? label : label.name));

  let labels = current;
  let note = null;
  let recheck;
  if (contentEdited(context) && current.includes(READY) && !senderTrusted) {
    // claude-ready approved the old text; the issue has to be classified again.
    labels = current.filter((name) => name !== READY);
  } else if (text !== null) {
    ({ labels, note, recheck } = decide({ labels: current, text }));
  }
  let compare = Boolean(recheck) && !editsTrusted;
  if (compare && !sameContent(payload.issue, issue)) {
    labels = current;
    note = recheck;
    compare = false;
  }
  const asksReady = context.eventName === 'issues' && payload.action === 'opened' && autonomyChoice(issue.body) === READY;
  const authorTrusted = asksReady && (await userTrusted(github, repo, issue.user));
  const fix = plan({
    labels,
    action: labels === current ? payload.action : 'labeled',
    eventLabel: labels === current ? (payload.label ? payload.label.name : null) : READY,
    body: issue.body,
    authorTrusted,
  });
  const after = labels.filter((name) => !fix.remove.includes(name)).concat(fix.add);
  const stillValid = async () => !compare || sameContent(payload.issue, await readIssue());
  const changed = await applyLabels(github, repo, number, current, after, stillValid);
  if (changed === null) note = recheck;
  if (note) await postOnce(github, repo, number, note);
  const { add, remove } = changed || { add: [], remove: [] };
  core.info(`#${number}: add [${add.join(', ')}], remove [${remove.join(', ')}]${note ? ', decisions noted' : ''}`);
  if (lookupError) throw lookupError;
}

module.exports = { plan, decide, run, autonomyChoice, LABELS, BLOCKING };
