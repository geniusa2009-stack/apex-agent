// Observation must survive a navigation that is still in flight: the same read is retried until the page settles.
import assert from 'node:assert/strict';
import test from 'node:test';
import { isNavigationError, retryOnNavigation } from '../src/util.ts';

test('a page read interrupted by a navigation is retried', async () => {
  let calls = 0;
  let settles = 0;
  const value = await retryOnNavigation(
    async () => {
      calls++;
      if (calls < 3) throw new Error('page.evaluate: Execution context was destroyed, most likely because of a navigation');
      return 'observed';
    },
    async () => {
      settles++;
    },
  );
  assert.equal(value, 'observed');
  assert.equal(calls, 3);
  assert.equal(settles, 2);
});

test('a real failure surfaces at once instead of being retried', async () => {
  let calls = 0;
  await assert.rejects(
    retryOnNavigation(async () => {
      calls++;
      throw new Error('locator: element is not attached to the DOM');
    }),
    /not attached/,
  );
  assert.equal(calls, 1);
  assert.equal(isNavigationError(new Error('Execution context was destroyed')), true);
  assert.equal(isNavigationError(new Error('Timeout 30000ms exceeded')), false);
});
