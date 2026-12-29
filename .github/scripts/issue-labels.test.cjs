// Run with: node --test .github/scripts/issue-labels.test.cjs .github/scripts/owner-decisions.test.cjs
const test = require('node:test');
const assert = require('node:assert/strict');
const { plan, autonomyChoice, run } = require('./issue-labels.cjs');

const event = (labels, extra = {}) => plan({ labels, action: 'labeled', eventLabel: null, body: '', ...extra });

test('an unclassified issue gets triage', () => {
  assert.deepEqual(plan({ labels: ['bug'], action: 'opened', body: '' }), { add: ['triage'], remove: [] });
});

test('a classified issue loses triage', () => {
  assert.deepEqual(event(['triage', 'claude-ready'], { eventLabel: 'claude-ready' }), { add: [], remove: ['triage'] });
});

test('a blocking label removes claude-ready and adds needs-owner', () => {
  for (const blocking of ['needs_decision', 'epic', 'spike', 'feature']) {
    assert.deepEqual(event(['claude-ready', blocking], { eventLabel: blocking }), {
      add: ['needs-owner'],
      remove: ['claude-ready'],
    });
  }
});

test('a blocking label wins even when claude-ready is the label just added', () => {
  assert.deepEqual(event(['needs_decision', 'needs-owner', 'claude-ready'], { eventLabel: 'claude-ready' }), {
    add: [],
    remove: ['claude-ready'],
  });
});

test('adding claude-ready to a needs-owner issue switches the class', () => {
  assert.deepEqual(event(['needs-owner', 'claude-ready'], { eventLabel: 'claude-ready' }), {
    add: [],
    remove: ['needs-owner'],
  });
});

test('adding needs-owner to a claude-ready issue switches the class', () => {
  assert.deepEqual(event(['claude-ready', 'needs-owner'], { eventLabel: 'needs-owner' }), {
    add: [],
    remove: ['claude-ready'],
  });
});

test('both class labels without a labeled event keep needs-owner', () => {
  assert.deepEqual(plan({ labels: ['claude-ready', 'needs-owner'], action: 'opened', body: '' }), {
    add: [],
    remove: ['claude-ready'],
  });
});

test('removing the last class label brings triage back', () => {
  assert.deepEqual(plan({ labels: ['bug'], action: 'unlabeled', eventLabel: 'claude-ready', body: '' }), {
    add: ['triage'],
    remove: [],
  });
});

const formBody = (choice) => `### Feature ID\n\nF2.5b\n\n### Autonomy\n\n${choice}\n\n### Details\n\nx`;

test('the form choice classifies a new issue', () => {
  assert.deepEqual(plan({ labels: ['triage'], action: 'opened', body: formBody('Claude can take it autonomously'), authorTrusted: true }), {
    add: ['claude-ready'],
    remove: ['triage'],
  });
  assert.deepEqual(plan({ labels: [], action: 'opened', body: formBody('Needs me (decision, environment or review)') }), {
    add: ['needs-owner'],
    remove: [],
  });
});

test('the form choice does not override a label already set', () => {
  assert.deepEqual(plan({ labels: ['needs-owner'], action: 'opened', body: formBody('Claude can take it autonomously'), authorTrusted: true }), {
    add: [],
    remove: [],
  });
});

test('the form choice is ignored after the issue was opened', () => {
  assert.deepEqual(plan({ labels: [], action: 'edited', body: formBody('Claude can take it autonomously'), authorTrusted: true }), {
    add: ['triage'],
    remove: [],
  });
});

test('the form choice cannot make a blocked issue claude-ready', () => {
  assert.deepEqual(plan({ labels: ['feature'], action: 'opened', body: formBody('Claude can take it autonomously'), authorTrusted: true }), {
    add: ['needs-owner'],
    remove: [],
  });
});

test('a claude-ready form choice by an untrusted author leaves the issue in triage', () => {
  assert.deepEqual(plan({ labels: [], action: 'opened', body: formBody('Claude can take it autonomously') }), {
    add: ['triage'],
    remove: [],
  });
});

// fakeGitHub answers the calls run makes for one issue and records what it changes.
// failure is the status of a failed permission lookup, authorPermission the one
// of the user "author". rereads are the later answers for the issue (an Error
// fails that read), removalFailure the status of a failed label removal.
function fakeGitHub({ issue, permission, authorPermission = permission, failure, rereads = [], removalFailure }) {
  const reads = [issue, ...rereads];
  const added = [];
  const removed = [];
  const notes = [];
  const lookups = [];
  const github = {
    paginate: async () => notes.map((body) => ({ body })),
    rest: {
      issues: {
        getLabel: async () => ({}),
        get: async () => {
          const data = reads.length > 1 ? reads.shift() : reads[0];
          if (data instanceof Error) throw data;
          return { data };
        },
        addLabels: async ({ labels }) => added.push(...labels),
        removeLabel: async ({ name }) => {
          removed.push(name);
          if (removalFailure) throw Object.assign(new Error('removal failed'), { status: removalFailure });
        },
        listComments: async () => ({}),
        createComment: async ({ body }) => notes.push(body),
      },
      repos: {
        getCollaboratorPermissionLevel: async ({ username }) => {
          lookups.push(username);
          if (failure) throw Object.assign(new Error('lookup failed'), { status: failure });
          return { data: { permission: username === 'author' ? authorPermission : permission } };
        },
      },
    },
  };
  return { github, added, removed, notes, lookups };
}

const send = (fake, eventName, payload) =>
  run({ github: fake.github, context: { repo: { owner: 'o', repo: 'r' }, eventName, payload }, core: { info() {} } });

// openIssue sends an opened event whose sender is not the author, as after a transfer.
async function openIssue({ choice, permission, failure, user = { login: 'author' } }) {
  const issue = { number: 1, body: formBody(choice), labels: [], user };
  const fake = fakeGitHub({ issue, permission, failure });
  await send(fake, 'issues', { action: 'opened', issue, sender: { login: 'sender' } });
  return fake;
}

test('a new issue becomes claude-ready from the form only for an author with write access', async () => {
  const cases = { admin: 'claude-ready', maintain: 'claude-ready', write: 'claude-ready', read: 'triage', none: 'triage' };
  for (const [permission, label] of Object.entries(cases)) {
    const { added, lookups } = await openIssue({ choice: 'Claude can take it autonomously', permission });
    assert.deepEqual(added, [label], permission);
    assert.deepEqual(lookups, ['author']);
  }
});

test('an author GitHub knows no permission for is not trusted', async () => {
  const { added } = await openIssue({ choice: 'Claude can take it autonomously', failure: 404 });
  assert.deepEqual(added, ['triage']);
});

test('a new issue without an author is not trusted', async () => {
  const { added, lookups } = await openIssue({ choice: 'Claude can take it autonomously', permission: 'admin', user: null });
  assert.deepEqual(added, ['triage']);
  assert.deepEqual(lookups, []);
});

test('a failed permission lookup for a new issue fails the run', async () => {
  for (const failure of [403, 500]) {
    await assert.rejects(openIssue({ choice: 'Claude can take it autonomously', failure }), { status: failure });
  }
});

test('anyone may send a new issue to the owner', async () => {
  const { added, lookups } = await openIssue({ choice: 'Needs me (decision, environment or review)', permission: 'read' });
  assert.deepEqual(added, ['needs-owner']);
  assert.deepEqual(lookups, []);
});

test('an unknown or missing autonomy answer is no choice', () => {
  assert.equal(autonomyChoice(formBody('_No response_')), null);
  assert.equal(autonomyChoice('free text issue'), null);
  assert.equal(autonomyChoice(null), null);
});

const { decide } = require('./issue-labels.cjs');

const decisionComment = (a, b) =>
  `## Owner decisions\n\n**D1. Q?**\n- [${a}] A: x \`→ ready\`\n- [${b}] B: y \`→ ADR\`\n`;

test('ticked ready decisions turn needs-owner into claude-ready', () => {
  const result = decide({ labels: ['bug', 'needs-owner'], text: decisionComment('x', ' ') });
  assert.deepEqual(result.labels, ['bug', 'claude-ready']);
  assert.match(result.note, /^<!-- owner-decisions: D1=A:ready -->\n.*now `claude-ready`/);
});

test('a ticked ADR option keeps needs-owner and names the next step', () => {
  const result = decide({ labels: ['needs-owner'], text: decisionComment(' ', 'x') });
  assert.deepEqual(result.labels, ['needs-owner']);
  assert.match(result.note, /D1 → adr\. It stays `needs-owner`/);
});

test('a blocking label keeps needs-owner even when every option is ready', () => {
  const result = decide({ labels: ['feature', 'needs-owner'], text: decisionComment('x', ' ') });
  assert.deepEqual(result.labels, ['feature', 'needs-owner']);
  assert.match(result.note, /`feature` keeps the issue `needs-owner`/);
});

test('incomplete decisions change nothing and say nothing', () => {
  assert.deepEqual(decide({ labels: ['needs-owner'], text: decisionComment(' ', ' ') }), {
    labels: ['needs-owner'],
    note: null,
  });
});

test('decisions on an issue that is not needs-owner change nothing', () => {
  assert.deepEqual(decide({ labels: ['claude-ready'], text: decisionComment('x', ' ') }), {
    labels: ['claude-ready'],
    note: null,
  });
});

// editText sends one edit of an issue (needs-owner unless labels says otherwise), or of a comment on it.
// The author of the issue has no write access unless authorPermission says so. now is what differs in the
// issue when the run first reads it, later what differs when it reads it again.
async function editText({ eventName = 'issues', before, after, now = {}, later, changes = { body: { from: before } }, labels: names = ['needs-owner'], ...answers }) {
  const labels = names.map((name) => ({ name }));
  const isComment = eventName === 'issue_comment';
  const seen = { number: 1, title: 'Title', body: isComment ? 'free text' : after, labels, user: { login: 'author' } };
  const rereads = later ? [later instanceof Error ? later : { ...seen, ...later }] : [];
  const fake = fakeGitHub({ permission: 'write', authorPermission: 'read', ...answers, issue: { ...seen, ...now }, rereads });
  const payload = { action: 'edited', changes, issue: seen, sender: { login: 'editor' }, ...(isComment && { comment: { body: after } }) };
  fake.resend = () => send(fake, eventName, payload).then(() => null, (error) => error);
  fake.error = await fake.resend();
  return fake;
}

const twoDecisions = (d1, d2) => `Intro\n\n${decisionComment(d1, ' ')}\n**D2. Q?**\n- [${d2}] A: z \`→ ready\`\n`;

function assertPromoted(fake, message) {
  assert.deepEqual([fake.added, fake.removed, fake.notes.length], [['claude-ready'], ['needs-owner'], 1], message);
}

function assertUntouched(fake, message) {
  assert.equal(fake.error, null, message);
  assert.deepEqual([fake.added, fake.removed, fake.notes], [[], [], []], message);
}

test('a trusted person ticking one box per edit makes the issue claude-ready at the last one', async () => {
  for (const eventName of ['issues', 'issue_comment']) {
    for (const eol of ['\n', '\r\n']) {
      const text = (d1, d2) => twoDecisions(d1, d2).replace(/\n/g, eol);
      assertUntouched(await editText({ eventName, before: text(' ', ' '), after: text('x', ' ') }), eventName);
      assertPromoted(await editText({ eventName, before: text('x', ' '), after: text('x', 'x') }), eventName);
    }
  }
});

test('a trusted person adding a whole ticked section makes the issue claude-ready', async () => {
  assertPromoted(await editText({ before: 'Intro', after: twoDecisions('x', 'x') }));
  assertPromoted(await editText({ before: null, after: twoDecisions('x', 'x') }));
});

test('an unrelated edit by a trusted person does not accept ticks that were already there', async () => {
  const ticked = twoDecisions('x', 'x');
  for (const eventName of ['issues', 'issue_comment']) {
    assertUntouched(await editText({ eventName, before: ticked, after: ticked.replace('Intro', 'Better intro') }), eventName);
  }
  assertUntouched(await editText({ after: ticked, changes: { title: { from: 'old' } } }), 'title only');
  assertUntouched(await editText({ after: ticked, changes: null }), 'no changes');
  assertUntouched(await editText({ after: ticked, changes: { body: {} } }), 'old text unknown');
});

test('the ticks are read from the event, not from the issue as it is now', async () => {
  const open = twoDecisions(' ', ' ');
  assertUntouched(await editText({ before: open, after: twoDecisions('x', ' '), now: { body: twoDecisions('x', 'x') } }));
  assertPromoted(await editText({ before: open, after: twoDecisions('x', 'x'), now: { body: open }, authorPermission: 'write' }));
});

const lastTick = (extra) => editText({ before: twoDecisions('x', ' '), after: twoDecisions('x', 'x'), ...extra });
const otherContent = [{ title: 'Other title' }, { body: 'other text' }];

function assertRecheckNote(fake) {
  assert.equal(fake.notes.length, 1);
  assert.match(fake.notes[0], /^<!-- owner-decisions-recheck: D1=A:ready;D2=A:ready -->\n.*set `claude-ready` by hand/);
}

test('an issue changed since the last tick is not promoted when its author has no write access', async () => {
  for (const eventName of ['issues', 'issue_comment']) {
    for (const now of otherContent) {
      const fake = await lastTick({ eventName, now });
      assert.equal(await fake.resend(), null);
      assert.deepEqual([fake.error, fake.added, fake.removed], [null, [], []]);
      assertRecheckNote(fake);
    }
  }
});

test('an issue changed while claude-ready was being added loses it again', async () => {
  for (const eventName of ['issues', 'issue_comment']) {
    for (const later of otherContent) {
      for (const removalFailure of [undefined, 404]) {
        const fake = await lastTick({ eventName, later, removalFailure });
        assert.deepEqual([fake.error, fake.added, fake.removed], [null, ['claude-ready'], ['claude-ready']]);
        assertRecheckNote(fake);
      }
    }
  }
});

test('claude-ready is taken away again when the issue cannot be read after adding it', async () => {
  const fake = await lastTick({ later: new Error('read failed') });
  assert.equal(fake.error.message, 'read failed');
  assert.deepEqual([fake.added, fake.removed, fake.notes], [['claude-ready'], ['claude-ready'], []]);
});

test('a change by an author with write access does not stop the promotion', async () => {
  for (const change of otherContent) {
    assertPromoted(await lastTick({ now: change, later: change, authorPermission: 'write' }));
  }
});

test('ticks by someone without write access change nothing', async () => {
  const edit = { before: twoDecisions(' ', ' '), after: twoDecisions('x', 'x') };
  for (const eventName of ['issues', 'issue_comment']) {
    for (const refused of [{ permission: 'read' }, { permission: 'none' }, { failure: 404 }]) {
      const fake = await editText({ eventName, ...edit, ...refused });
      assertUntouched(fake, JSON.stringify(refused));
      assert.deepEqual(fake.lookups, ['editor']);
    }
  }
});

test('a failed permission lookup for ticked decisions fails the run', async () => {
  const fake = await editText({ before: twoDecisions(' ', ' '), after: twoDecisions('x', 'x'), failure: 500 });
  assert.equal(fake.error.status, 500);
  assert.deepEqual([fake.added, fake.removed, fake.notes], [[], [], []]);
});

const readyEdit = (extra) => editText({ before: 'approved text', after: 'other text', labels: ['bug', 'claude-ready'], ...extra });

test('an edit of the text or title by someone without write access sends a claude-ready issue back to triage', async () => {
  for (const changes of [{ body: { from: 'approved text' } }, { title: { from: 'approved title' } }]) {
    for (const how of [{ permission: 'read' }, { failure: 404 }]) {
      const fake = await readyEdit({ changes, ...how });
      assert.equal(fake.error, null);
      assert.deepEqual([fake.added, fake.removed, fake.notes], [['triage'], ['claude-ready'], []]);
    }
  }
});

test('an edit by someone with write access keeps claude-ready', async () => {
  assertUntouched(await readyEdit({ permission: 'write' }));
});

test('an edited comment does not change a claude-ready issue', async () => {
  assertUntouched(await readyEdit({ eventName: 'issue_comment', permission: 'read' }));
});

test('an untrusted edit of an issue that is not claude-ready changes nothing', async () => {
  assertUntouched(await readyEdit({ labels: ['needs-owner'], permission: 'read' }));
});

test('a failed permission lookup for an edited claude-ready issue takes the label away and fails the run', async () => {
  const fake = await readyEdit({ failure: 500 });
  assert.equal(fake.error.status, 500);
  assert.deepEqual([fake.added, fake.removed, fake.notes], [['triage'], ['claude-ready'], []]);
});

test('the text of an edit by someone without write access is not parsed', async () => {
  const unread = { get from() { throw new Error('the old text was read'); } };
  for (const eventName of ['issues', 'issue_comment']) {
    const fake = await readyEdit({ eventName, permission: 'read', changes: { body: unread } });
    assert.equal(fake.error, null, eventName);
  }
});

test('a long run of blank lines after the autonomy heading is read in linear time', () => {
  const start = process.cpuUsage();
  assert.equal(autonomyChoice(`### Autonomy${'\n'.repeat(1500)}`), null);
  assert.ok(process.cpuUsage(start).user < 5e5);
});
