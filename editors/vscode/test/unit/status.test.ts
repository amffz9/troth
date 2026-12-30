import test from 'node:test';
import assert from 'node:assert/strict';
import { describe, describeLink, withDialectNamed } from '../../src/status.ts';
import type { Action, State, Status } from '../../src/protocol.ts';

const base = (state: State, action: Action, extra: Partial<Status> = {}): Status => ({ state, reason: 'because', action, ...extra });

test('bound shows connection, database and read-only', () => {
  const s = describe(base('bound', 'none', { target: { profile: 'p', database: 'd', connection: 'Local SQL', databaseName: 'Billing', readOnly: true, also: [] }, catalog: { freshness: 'current', notes: [] } }));
  assert.equal(s.text, 'Troth \u00b7 Local SQL / Billing \u00b7 Read-only');
  assert.equal(s.severity, 'normal');
});

test('bound with stale names says so', () => {
  const s = describe(base('bound', 'none', { target: { profile: 'p', database: 'd', connection: 'C', databaseName: 'B', readOnly: false, also: [] }, catalog: { freshness: 'stale', notes: ['old'] } }));
  assert.equal(s.text, 'Troth \u00b7 C / B \u00b7 Stale');
  assert.equal(s.severity, 'warning');
  assert.match(s.tooltip, /old/);
});

const table: [State, Action, RegExp][] = [
  ['not-running', 'start-troth', /Troth is not running/],
  ['unsupported', 'none', /No names for this file/],
  ['no-root', 'none', /No names for this file/],
  ['unmapped', 'connect-workspace', /Connect workspace/],
  ['unbound', 'bind-folder', /Not connected/],
  ['no-target', 'bind-folder', /Not connected/],
  ['pending', 'wait', /Approve in Troth/],
  ['rules-unknown', 'send-rules', /Reading rules/],
  ['rules-invalid', 'fix-rules', /Rule file problem/],
  ['suspended', 'review-in-troth', /review in Troth/],
  ['unbound-alias', 'bind-alias-in-troth', /needs a target in Troth/],
  ['unavailable', 'open-troth', /Unavailable/],
];

for (const [state, action, text] of table) {
  test(`state ${state} has wording and keeps its action ${action}`, () => {
    const s = describe(base(state, action));
    assert.match(s.text, /^Troth \u00b7 /);
    assert.match(s.text, text);
    assert.equal(s.action, action);
    assert.ok(s.tooltip.length > 0);
  });
}

test('every state of the README table is covered', () => {
  const covered = new Set(table.map((r) => r[0]).concat('bound'));
  for (const s of ['bound', 'not-running', 'unsupported', 'no-root', 'unmapped', 'unbound', 'no-target', 'pending', 'rules-unknown', 'rules-invalid', 'suspended', 'unbound-alias', 'unavailable']) assert.ok(covered.has(s as State), s);
});

test('link states', () => {
  assert.match(describeLink('restart-needed')!.text, /Restart needed/);
  assert.equal(describeLink('not-running')!.action, 'start-troth');
  assert.equal(describeLink('running'), undefined);
});

test('a dialect chosen without a database is named, with where it was chosen', () => {
  const shown = withDialectNamed(describeLink('not-running')!, { name: 'PostgreSQL', from: 'the folder reports' });
  assert.equal(shown.text, 'Troth \u00b7 Troth is not running \u00b7 PostgreSQL');
  assert.equal(shown.tooltip, 'Start Troth to get names.\nIts SQL is read as PostgreSQL, chosen for the folder reports.');
  assert.equal(withDialectNamed(shown, undefined), shown);
});
