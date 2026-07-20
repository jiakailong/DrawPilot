import assert from 'node:assert/strict';
import test from 'node:test';
import singleFlight from '../src/api/single-flight.js';

const { createSingleFlight } = singleFlight;

test('createSingleFlight shares one in-flight refresh request', async () => {
  let calls = 0;
  let finish;
  const release = new Promise(resolve => { finish = resolve; });
  const refresh = createSingleFlight(async () => {
    calls += 1;
    return release;
  });

  const first = refresh();
  const second = refresh();
  assert.equal(first, second);
  assert.equal(calls, 1);

  finish('access-token');
  assert.equal(await first, 'access-token');

  await refresh();
  assert.equal(calls, 2);
});
