import assert from 'node:assert/strict';
import test from 'node:test';
import authBootstrap from '../src/api/auth-bootstrap.js';

const { currentOrRefresh } = authBootstrap;

test('currentOrRefresh keeps the just-authenticated user without refreshing an older cookie', async () => {
  let refreshCalls = 0;
  const user = { id: 'user-b', username: 'bob', role: 'user' };

  const restored = await currentOrRefresh(user, async () => {
    refreshCalls += 1;
    return { id: 'user-a', username: 'alice', role: 'user' };
  });

  assert.equal(restored.username, 'bob');
  assert.equal(refreshCalls, 0);
});
