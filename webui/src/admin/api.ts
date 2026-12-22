let csrfToken = '';

export function setAdminCsrf(token: string) {
  csrfToken = token;
}

export function getAdminCsrf(): string {
  return csrfToken;
}

export async function bootstrapAdminSession(): Promise<{ ok: boolean; error?: string }> {
  const hash = window.location.hash || '';
  const m = hash.match(/token=([0-9a-fA-F]+)/);
  if (m && m[1]) {
    const token = m[1];
    // Immediately scrub #token from URL bar and browser history.
    window.history.replaceState(null, '', window.location.pathname + window.location.search);
    const resp = await fetch('/api/auth/exchange', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    });
    if (resp.ok) {
      const data = await resp.json();
      setAdminCsrf(data.csrfToken || '');
      return { ok: true };
    }
  }
  // Recover CSRF token across F5 refreshes or duplicated tabs using HttpOnly session cookie.
  const sess = await fetch('/api/auth/session');
  if (sess.ok) {
    const data = await sess.json();
    setAdminCsrf(data.csrfToken || '');
    return { ok: true };
  }
  return { ok: false, error: '会话已失效或尚未认证' };
}

export async function adminGet<T>(url: string): Promise<T> {
  const resp = await fetch(url, { cache: 'no-store' });
  if (!resp.ok) {
    const err = await resp.json().catch(() => ({ error: resp.statusText }));
    throw Object.assign(new Error(err.error || resp.statusText), { status: resp.status, body: err });
  }
  return resp.json();
}

export async function adminPost<T>(url: string, body: unknown): Promise<T> {
  const resp = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-CSRF-Token': csrfToken,
    },
    body: JSON.stringify(body),
  });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (!resp.ok) {
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}
