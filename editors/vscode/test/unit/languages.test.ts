import test from 'node:test';
import assert from 'node:assert/strict';
import { isQuiet, suggestionSetting } from '../../src/languages.ts';
import { decodeTokens } from '../../src/tokens.ts';

test('each kind of file has its own switch for suggestions', () => {
  assert.equal(suggestionSetting('sql'), 'suggestions.sql');
  assert.equal(suggestionSetting('php'), 'suggestions.php');
  assert.equal(suggestionSetting('typescriptreact'), 'suggestions.code');
});

test('the status bar is quiet in a program only while nothing is set up', () => {
  assert.equal(isQuiet('java', 'unbound'), true);
  assert.equal(isQuiet('java', 'pending'), false);
  assert.equal(isQuiet('java', 'bound'), false);
  assert.equal(isQuiet('php', 'unbound'), false);
});

test('tokens count from the one before', () => {
  assert.deepEqual(decodeTokens([2, 4, 6, 0, 0, 0, 7, 1, 1, 0, 1, 3, 2, 9, 0], ['keyword', 'number']), [
    { line: 2, start: 4, length: 6, type: 'keyword' },
    { line: 2, start: 11, length: 1, type: 'number' },
    { line: 3, start: 3, length: 2, type: '' },
  ]);
});
