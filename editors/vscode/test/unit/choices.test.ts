import test from 'node:test';
import assert from 'node:assert/strict';
import { appliesNow, menuRows, pathsTitle, rowsWithoutDatabase } from '../../src/choices.ts';
import type { ChoicesResult, ChoiceView, PathView } from '../../src/protocol.ts';

const choice = (id: string, connection: string, extra: Partial<ChoiceView> = {}): ChoiceView => ({
  id,
  connection,
  database: id,
  also: [],
  readOnly: false,
  default: false,
  aliases: [],
  ...extra,
});
const path = (extra: Partial<PathView> = {}): PathView => ({ path: 'reports', folder: true, applies: 'shop / Billing', from: 'the default approved in Troth', ...extra });
const answer = (choices: ChoiceView[], paths: PathView[]): ChoicesResult => ({ state: 'bound', reason: '', action: 'none', choices, paths });

test('one connection: no headings, facts beside each database', () => {
  const rows = menuRows(answer([choice('Billing', 'shop', { default: true, also: ['Archive'] }), choice('Reports', 'shop', { aliases: ['old'] })], [path()]));
  assert.deepEqual(rows.map((r) => r.label), ['$(blank) Billing', '$(blank) Reports', '', '$(blank) Other Database\u2026']);
  assert.equal(rows[0]!.description, 'shop \u00b7 also reads Archive \u00b7 default');
  assert.deepEqual(rows[1]!.pick, { choose: 'Reports' });
});

test('several connections: each has a heading that cannot be picked', () => {
  const rows = menuRows(answer([choice('A', 'one'), choice('B', 'two')], [path()]));
  assert.deepEqual(rows.slice(0, 4).map((r) => [r.label, !!r.pick]), [['one', false], ['$(blank) A', true], ['two', false], ['$(blank) B', true]]);
});

test('a tick marks an own choice, and picking it again clears it', () => {
  const own = path({ own: 'B', without: 'shop / A', withoutFrom: 'line 2 of .troth/scope.toml' });
  const rows = menuRows(answer([choice('A', 'shop'), choice('B', 'shop')], [own]));
  assert.equal(rows[1]!.label, '$(check) B');
  assert.equal(rows[1]!.pick, 'clear');
  const clear = rows.find((r) => r.label.includes('Clear Choice'))!;
  assert.equal(clear.description, 'then shop / A, from line 2 of .troth/scope.toml');
  // Of two paths only one has it: no tick, but there is something to clear.
  const mixed = menuRows(answer([choice('A', 'shop'), choice('B', 'shop')], [own, path()]));
  assert.equal(mixed[1]!.label, '$(blank) B');
  assert.ok(mixed.some((r) => r.pick === 'clear'));
});

test('the title says what applies, and from where', () => {
  assert.equal(pathsTitle([path()]), 'reports/');
  assert.equal(pathsTitle([path({ path: '.' })]), 'the whole folder');
  assert.equal(pathsTitle([path(), path()]), '2 files and folders');
  assert.equal(appliesNow([path()]), 'Now shop / Billing, from the default approved in Troth');
  assert.equal(appliesNow([path({ applies: '', from: 'The alias old has no database.' })]), 'The alias old has no database.');
  assert.equal(appliesNow([path(), path({ applies: 'x / y' })]), 'They have different databases now');
});

test('a dialect is offered only where a path has no database', () => {
  const offers = (paths: PathView[]) => menuRows(answer([choice('A', 'shop')], paths)).some((r) => r.pick === 'dialect');
  assert.ok(!offers([path()]));
  assert.ok(offers([path(), path({ applies: '' })]));
  assert.deepEqual(rowsWithoutDatabase().map((r) => r.pick), ['other', 'dialect']);
});

test('only the own choice of one path can be shared with the team', () => {
  const canShare = (paths: PathView[]) => menuRows(answer([choice('A', 'shop')], paths)).some((r) => r.pick === 'share');
  assert.ok(canShare([path({ own: 'A' })]));
  assert.ok(!canShare([path()]));
  assert.ok(!canShare([path({ own: 'A' }), path({ own: 'A' })]));
});
