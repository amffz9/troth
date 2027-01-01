import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { folderRow } from '../../src/folders.ts';
import type { State, Status } from '../../src/protocol.ts';

const target = { profile: 'p', database: 'd', connection: 'Local SQL', databaseName: 'Billing', readOnly: true, also: [] };
const status = (state: State, extra: Partial<Status> = {}): Status => ({ state, reason: 'because', action: 'none', ...extra });

test('a connected folder names its database in the words of the status bar', () => {
  const row = folderRow(status('bound', { target, catalog: { freshness: 'current', notes: [] } }));
  assert.deepEqual(row, { description: 'Local SQL / Billing \u00b7 Read-only', tooltip: 'because', icon: 'database', severity: 'normal', kind: 'connected' });
});

test('old names are said of the database they belong to', () => {
  const row = folderRow(status('bound', { target, catalog: { freshness: 'stale', notes: ['May have changed.'] } }));
  assert.equal(row.description, 'Local SQL / Billing \u00b7 Read-only \u00b7 Stale');
  assert.equal(row.icon, 'warning');
  assert.match(row.tooltip, /May have changed/);
});

test('a database that cannot be used now keeps its name', () => {
  assert.equal(folderRow(status('unavailable', { target })).description, 'Local SQL / Billing \u00b7 Unavailable');
  assert.equal(folderRow(status('unavailable')).description, 'Unavailable');
});

test('a folder that is not connected, or waits for it, is offered the connection', () => {
  const unbound = folderRow(status('unbound'));
  assert.equal(unbound.description, 'Not connected');
  assert.equal(unbound.kind, 'notConnected');
  const pending = folderRow(status('pending'));
  assert.equal(pending.description, 'Approve in Troth');
  assert.equal(pending.kind, 'notConnected');
});

test('a folder without a database names the dialect chosen for it', () => {
  assert.equal(folderRow(status('unbound', { dialect: { name: 'PostgreSQL', from: 'the whole folder' } })).description, 'Not connected \u00b7 PostgreSQL');
});

test('problems with the rule file leave the folder connected, so it can be disconnected', () => {
  for (const state of ['suspended', 'rules-invalid', 'rules-unknown', 'unbound-alias'] as const) assert.equal(folderRow(status(state)).kind, 'connected', state);
  assert.equal(folderRow(status('rules-invalid')).severity, 'error');
});

test('a folder Troth cannot place gets no database actions', () => {
  assert.equal(folderRow(status('unmapped')).kind, 'notPlaced');
});

test('no answer, and a Troth that knows the status of files only, are said as such', () => {
  assert.equal(folderRow(undefined).description, 'No answer');
  assert.match(folderRow(status('unsupported')).description, /^Update Troth/);
});

interface MenuItem {
  command: string;
  when?: string;
}

test('every button and menu entry runs a command that is declared, and inline ones have an icon', () => {
  const { contributes } = JSON.parse(readFileSync(new URL('../../package.json', import.meta.url), 'utf8'));
  const commands = new Map<string, { icon?: string }>(contributes.commands.map((c: { command: string; icon?: string }) => [c.command, c]));
  for (const items of Object.values<(MenuItem & { group?: string })[]>(contributes.menus)) {
    for (const item of items) {
      assert.ok(commands.has(item.command), item.command);
      if (item.group === 'inline' || item.group === 'navigation') assert.ok(commands.get(item.command)!.icon, item.command + ' has no icon');
    }
  }
  const ownCommands = contributes.viewsWelcome.flatMap((w: { contents: string }) => [...w.contents.matchAll(/\(command:(troth\.\w+)\)/g)].map((found) => found[1]));
  assert.deepEqual(ownCommands, ['troth.startTroth']);
  for (const command of ownCommands) assert.ok(commands.has(command), command);
});
