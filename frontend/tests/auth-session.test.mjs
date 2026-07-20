import assert from 'node:assert/strict';
import test from 'node:test';
import authSession from '../src/api/auth-session.js';

const { createAuthSession } = authSession;

test('explicit login prevents an earlier refresh from overwriting the selected user', () => {
  const session = createAuthSession();
  const staleRefresh = session.currentVersion();
  const login = session.beginCredentialExchange();

  assert.equal(session.apply({ accessToken: 'token-old', user: { id: 'old', username: 'alice', role: 'user' } }, staleRefresh), null);
  assert.equal(session.apply({ accessToken: 'token-new', user: { id: 'new', username: 'bob', role: 'user' } }, login)?.username, 'bob');
  assert.equal(session.currentUser()?.username, 'bob');
  assert.equal(session.accessToken(), 'token-new');
});

test('getAuthSession shares one in-memory session across route bundles', () => {
  const { getAuthSession } = authSession;
  assert.equal(typeof getAuthSession, 'function');
  assert.equal(getAuthSession(), getAuthSession());
});
