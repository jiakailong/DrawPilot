function compactPreview(body) {
  return String(body || '').replace(/\s+/g, ' ').trim().slice(0, 160);
}

function responseError(message, status) {
  const error = new Error(message);
  error.status = status;
  return error;
}

async function parseAPIResponse(response, options = {}) {
  const raw = await response.text();
  let payload;
  try {
    payload = JSON.parse(raw);
  } catch {
    if (options.authentication && response.status === 404) {
      throw responseError('认证服务未启用或接口地址错误：请确认后端已启用 AUTH_ENABLED=true 并已重启。', response.status);
    }
    const preview = compactPreview(raw);
    throw responseError(`服务返回了非 JSON 响应（HTTP ${response.status}）${preview ? `：${preview}` : ''}`, response.status);
  }
  if (!response.ok || payload?.code !== '0000') {
    throw responseError(payload?.info || `HTTP ${response.status}`, response.status);
  }
  return payload;
}

module.exports = { parseAPIResponse };
