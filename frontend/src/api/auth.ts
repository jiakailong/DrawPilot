import { API_CONFIG } from '@/config/api-config';
import type { Response } from '@/types/api';
import responseParser from '@/api/http-response';
import singleFlight from '@/api/single-flight';
import authSession from '@/api/auth-session';
import authBootstrap from '@/api/auth-bootstrap';

export interface AuthUser {
  id: string;
  username: string;
  role: string;
}

interface AuthTokenPayload {
  accessToken: string;
  accessExpiresAt: string;
  user: AuthUser;
}

const { parseAPIResponse } = responseParser;
const { createSingleFlight } = singleFlight;
const { getAuthSession } = authSession;
const { currentOrRefresh } = authBootstrap;
const session = getAuthSession();

export const isAuthenticationFailure = (error: unknown): boolean => (
  typeof error === 'object' && error !== null && (error as { status?: unknown }).status === 401
);

const parse = async <T>(response: globalThis.Response): Promise<Response<T>> => (
  await parseAPIResponse(response, { authentication: true }) as Response<T>
);

const applyToken = (payload: AuthTokenPayload, expectedVersion?: number): AuthUser => {
  const user = session.apply(payload, expectedVersion);
  if (!user) throw new Error('认证状态已被新的登录请求替换，请重试。');
  return user as AuthUser;
};

const refresh = createSingleFlight(async (): Promise<AuthUser> => {
  const version = session.currentVersion();
  const response = await fetch(`${API_CONFIG.BASE_URL}/auth/refresh`, { method: 'POST', credentials: 'include' });
  const data = await parse<AuthTokenPayload>(response);
  return applyToken(data.data, version);
});

export async function authenticatedFetch(input: RequestInfo | URL, init: RequestInit = {}, retry = true): Promise<globalThis.Response> {
  const headers = new Headers(init.headers);
  if (session.accessToken()) headers.set('Authorization', `Bearer ${session.accessToken()}`);
  const response = await fetch(input, { ...init, headers, credentials: 'include' });
  if (response.status !== 401 || !retry) return response;
  const version = session.currentVersion();
  try {
    await refresh();
  } catch {
    session.clear(version);
    return response;
  }
  return authenticatedFetch(input, init, false);
}

export const authApi = {
  async register(username: string, password: string): Promise<AuthUser> {
    const version = session.beginCredentialExchange();
    const response = await fetch(`${API_CONFIG.BASE_URL}/auth/register`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, credentials: 'include', body: JSON.stringify({ username, password }) });
    const data = await parse<AuthTokenPayload>(response);
    return applyToken(data.data, version);
  },
  async login(username: string, password: string): Promise<AuthUser> {
    const version = session.beginCredentialExchange();
    const response = await fetch(`${API_CONFIG.BASE_URL}/auth/login`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, credentials: 'include', body: JSON.stringify({ username, password }) });
    const data = await parse<AuthTokenPayload>(response);
    return applyToken(data.data, version);
  },
  refresh,
  async restore(): Promise<AuthUser> {
    return await currentOrRefresh(session.currentUser(), refresh) as AuthUser;
  },
  currentUser(): AuthUser | null { return session.currentUser() as AuthUser | null; },
  async logout(): Promise<void> {
    try { await authenticatedFetch(`${API_CONFIG.BASE_URL}/auth/logout`, { method: 'POST' }); } finally { session.beginCredentialExchange(); }
  },
};
