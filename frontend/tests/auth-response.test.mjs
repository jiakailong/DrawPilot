import assert from 'node:assert/strict';
import test from 'node:test';
import responseParser from '../src/api/http-response.js';

const { parseAPIResponse } = responseParser;

test('parseAPIResponse turns a plain-text authentication 404 into an actionable error', async () => {
  const response = new Response('404 page not found', {
    status: 404,
    headers: { 'content-type': 'text/plain' },
  });

  await assert.rejects(
    () => parseAPIResponse(response, { authentication: true }),
    /认证服务未启用或接口地址错误/,
  );
});

test('parseAPIResponse preserves a JSON authentication failure status for route guards', async () => {
  const response = new Response(JSON.stringify({ code: '4010', info: 'authentication required' }), {
    status: 401,
    headers: { 'content-type': 'application/json' },
  });

  await assert.rejects(
    () => parseAPIResponse(response, { authentication: true }),
    (error) => error?.message === 'authentication required' && error?.status === 401,
  );
});
