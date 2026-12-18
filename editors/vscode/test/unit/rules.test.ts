import test from 'node:test';
import assert from 'node:assert/strict';
import { MAX_RULES_BYTES, RulesSync, decodeRules, digestOf } from '../../src/rules.ts';

function setup(files: Record<string, string | null | Error>) {
  const sent: { root: string; text: string | null }[] = [];
  const sync = new RulesSync({
    read: async (root) => {
      const v = files[root];
      if (v instanceof Error) throw v;
      return v === null || v === undefined ? null : new TextEncoder().encode(v);
    },
    send: (root, text) => sent.push({ root, text }),
  });
  return { sync, sent, files };
}

test('sends the text, and null when there is no file', async () => {
  const { sync, sent } = setup({ 'file:///a': '[[rule]]\n', 'file:///b': null });
  await sync.syncAll(['file:///a', 'file:///b']);
  assert.deepEqual(sent, [
    { root: 'file:///a', text: '[[rule]]\n' },
    { root: 'file:///b', text: null },
  ]);
});

test('does not resend identical content, resends changed or forced', async () => {
  const { sync, sent, files } = setup({ 'file:///a': 'one' });
  await sync.sync('file:///a');
  await sync.sync('file:///a');
  assert.equal(sent.length, 1);
  files['file:///a'] = 'two';
  await sync.sync('file:///a');
  assert.equal(sent.length, 2);
  await sync.sync('file:///a', true);
  assert.equal(sent.length, 3);
});

test('a new session (reset) sends everything again', async () => {
  const { sync, sent } = setup({ 'file:///a': 'one' });
  await sync.sync('file:///a');
  sync.reset();
  await sync.sync('file:///a');
  assert.equal(sent.length, 2);
});

test('a deleted file is sent as null once', async () => {
  const { sync, sent, files } = setup({ 'file:///a': 'one' });
  await sync.sync('file:///a');
  files['file:///a'] = null;
  await sync.sync('file:///a');
  await sync.sync('file:///a');
  assert.deepEqual(sent.map((s) => s.text), ['one', null]);
});

test('an unreadable file counts as absent', async () => {
  const { sync, sent } = setup({ 'file:///a': new Error('denied') });
  await sync.sync('file:///a');
  assert.deepEqual(sent, [{ root: 'file:///a', text: null }]);
});

test('an oversize file is cut one byte past the limit so the server refuses it', () => {
  const text = decodeRules(new Uint8Array(MAX_RULES_BYTES + 5000).fill(97))!;
  assert.equal(text.length, MAX_RULES_BYTES + 1);
});

test('a byte order mark is dropped; digests differ for null and empty', () => {
  assert.equal(decodeRules(new Uint8Array([0xef, 0xbb, 0xbf, 0x61])), 'a');
  assert.notEqual(digestOf(''), digestOf(null));
});
