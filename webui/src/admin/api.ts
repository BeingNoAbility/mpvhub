import { getLocale, translate } from '../i18n';

let csrfToken = '';
let onAdminUnauth: (() => void) | null = null;
let inflightAdminCsrfRefresh: Promise<boolean> | null = null;

export function setAdminUnauthorizedHandler(fn: (() => void) | null) {
  onAdminUnauth = fn;
}

export function setAdminCsrf(token: string) {
  csrfToken = token;
}

export function getAdminCsrf(): string {
  return csrfToken;
}

async function refreshAdminCsrf(): Promise<boolean> {
  if (inflightAdminCsrfRefresh) return inflightAdminCsrfRefresh;
  inflightAdminCsrfRefresh = (async () => {
    try {
      const sess = await fetch('/api/auth/session', { cache: 'no-store' });
      if (!sess.ok) return false;
      const data = await sess.json().catch(() => null);
      if (data && typeof data.csrfToken === 'string' && data.csrfToken) {
        setAdminCsrf(data.csrfToken);
        return true;
      }
      return false;
    } catch {
      return false;
    } finally {
      inflightAdminCsrfRefresh = null;
    }
  })();
  return inflightAdminCsrfRefresh;
}

export interface AdminUiPrefs {
  uiMode?: 'simple' | 'pro' | '';
  theme?: 'auto' | 'light' | 'dark' | '';
  onboardingDone?: boolean;
}

export async function bootstrapAdminSession(): Promise<{
  ok: boolean;
  error?: string;
  uiPrefs?: AdminUiPrefs;
}> {
  try {
    const hash = window.location.hash || '';
    const m = hash.match(/token=([0-9a-fA-F]+)/);
    if (m?.[1]) {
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
        return { ok: true, uiPrefs: data.uiPrefs };
      }
    }
    // Recover CSRF token across F5 refreshes or duplicated tabs using HttpOnly session cookie.
    const sess = await fetch('/api/auth/session', { cache: 'no-store' });
    if (sess.ok) {
      const data = await sess.json();
      setAdminCsrf(data.csrfToken || '');
      return { ok: true, uiPrefs: data.uiPrefs };
    }
    return { ok: false, error: translate('admin.authExpired') };
  } catch {
    return { ok: false, error: translate('admin.authUnreachable') };
  }
}

export async function saveAdminUiPrefs(
  patch: Partial<AdminUiPrefs>,
): Promise<{ ok: boolean; uiPrefs?: AdminUiPrefs }> {
  return adminPost<{ ok: boolean; uiPrefs?: AdminUiPrefs }>('/api/admin/ui-prefs', patch);
}

export async function adminGet<T>(url: string): Promise<T> {
  const resp = await fetch(url, {
    cache: 'no-store',
    headers: { 'X-Mpvhub-Locale': getLocale() },
  });
  if (!resp.ok) {
    if (resp.status === 401 && onAdminUnauth) {
      csrfToken = '';
      onAdminUnauth();
    }
    const err = await resp.json().catch(() => ({ error: resp.statusText }));
    throw Object.assign(new Error(err.error || resp.statusText), { status: resp.status, body: err });
  }
  return resp.json();
}

export async function adminPost<T>(url: string, body: unknown): Promise<T> {
  const send = async () => {
    const resp = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': csrfToken,
        'X-Mpvhub-Locale': getLocale(),
      },
      body: JSON.stringify(body),
    });
    const data = await resp.json().catch(() => ({ error: resp.statusText }));
    return { resp, data };
  };

  let { resp, data } = await send();
  if (!resp.ok && resp.status === 403 && data?.error === 'invalid_csrf_token') {
    const refreshed = await refreshAdminCsrf();
    if (refreshed) {
      ({ resp, data } = await send());
    }
  }
  if (!resp.ok) {
    if (resp.status === 401 && onAdminUnauth) {
      csrfToken = '';
      onAdminUnauth();
    }
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}
