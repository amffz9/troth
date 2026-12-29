import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ownDialect, withDialect } from '../../src/dialects.ts';

test('a dialect is given to several paths, changed and taken away', () => {
  let choices = withDialect([{ uri: 'file:///other', dialect: 'sqlite' }], ['file:///a', 'file:///b'], 'mysql');
  assert.equal(ownDialect(choices, ['file:///a', 'file:///b']), 'mysql');
  choices = withDialect(choices, ['file:///b'], 'postgres');
  assert.equal(ownDialect(choices, ['file:///a', 'file:///b']), undefined);
  choices = withDialect(choices, ['file:///a', 'file:///b'], '');
  assert.equal(ownDialect(choices, ['file:///a']), '');
  assert.deepEqual(choices, [{ uri: 'file:///other', dialect: 'sqlite' }]);
});
