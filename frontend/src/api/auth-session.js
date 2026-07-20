function createAuthSession() {
  let version = 0;
  let token = null;
  let user = null;

  return {
    currentVersion() {
      return version;
    },
    beginCredentialExchange() {
      version += 1;
      token = null;
      user = null;
      return version;
    },
    apply(payload, expectedVersion = version) {
      if (expectedVersion !== version || !payload?.accessToken || !payload?.user) return null;
      token = payload.accessToken;
      user = payload.user;
      return user;
    },
    accessToken() {
      return token;
    },
    currentUser() {
      return user;
    },
    clear(expectedVersion = version) {
      if (expectedVersion !== version) return false;
      token = null;
      user = null;
      return true;
    },
  };
}

const authSessionKey = Symbol.for('drawpilot.auth.session');

function getAuthSession() {
  if (!globalThis[authSessionKey]) {
    globalThis[authSessionKey] = createAuthSession();
  }
  return globalThis[authSessionKey];
}

module.exports = { createAuthSession, getAuthSession };
