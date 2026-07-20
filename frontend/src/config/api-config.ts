export const API_CONFIG = {
  // Prefer a same-origin path. Next.js proxies it server-side in development
  // and deployment, so a browser never has to reach the Go service's loopback
  // address directly.
  BASE_URL: (typeof window !== 'undefined' && window.__ENV?.NEXT_PUBLIC_API_BASE_URL) 
    ? window.__ENV.NEXT_PUBLIC_API_BASE_URL 
    : (process.env.NEXT_PUBLIC_API_BASE_URL || '/api/v1'),
};
