import test from 'node:test';
import assert from 'node:assert/strict';
import { isWireUri, objectTitle, objectUri, partsFromWire, wireUriFrom } from '../../src/uris.ts';

test('wire form encodes every segment', () => {
  assert.equal(objectUri({ profile: 'p-shop', database: 'billing', schema: 'dbo', name: 'Orders' }), 'troth://object/p-shop/billing/dbo/Orders');
  assert.equal(objectUri({ profile: 'p', database: 'd', schema: 'dbo', name: 'My Table' }), 'troth://object/p/d/dbo/My%20Table');
  assert.equal(objectUri({ profile: 'p-billing', database: 'p-billing/billing', schema: 'dbo', name: 'Orders' }), 'troth://object/p-billing/p-billing%2Fbilling/dbo/Orders');
});

test('an id with a slash survives the trip through a VS Code Uri', () => {
  const wire = 'troth://object/p-billing/p-billing%2Fbilling/dbo/Orders';
  const parts = partsFromWire(wire)!;
  assert.equal(parts.scheme, 'troth');
  assert.equal(parts.authority, 'object');
  assert.equal(wireUriFrom(parts), wire);
  assert.equal(objectTitle(parts), 'dbo.Orders');
});

test('empty schema is allowed', () => {
  const wire = 'troth://object/p/d//Orders';
  assert.equal(wireUriFrom(partsFromWire(wire)!), wire);
});

test('refuses other schemes, hosts and shapes', () => {
  assert.equal(partsFromWire('file:///a/b'), undefined);
  assert.equal(partsFromWire('troth://object/a/b/c'), undefined);
  assert.equal(partsFromWire('troth://object/a/b/c/d/e'), undefined);
  assert.equal(partsFromWire('troth://object//b/c/d'), undefined);
  assert.equal(isWireUri('troth://object/a/b/c/d?x'), false);
  assert.equal(wireUriFrom({ scheme: 'file', authority: 'object', path: '/a', query: 'troth://object/a/b/c/d' }), undefined);
  assert.equal(wireUriFrom({ scheme: 'troth', authority: 'object', path: '/a/b/c/d' }), undefined);
});
