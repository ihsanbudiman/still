import test from 'node:test';
import assert from 'node:assert/strict';
import { add, multiply } from '../src/calc.mjs';

test('add adds two numbers', () => {
  assert.equal(add(2, 3), 5);
});

test('add handles negatives and zero', () => {
  assert.equal(add(-1, 1), 0);
  assert.equal(add(0, 0), 0);
});

test('multiply still works', () => {
  assert.equal(multiply(3, 4), 12);
});
