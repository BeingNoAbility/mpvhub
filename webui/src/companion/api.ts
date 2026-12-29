import { getLocale, hasStoredLocale, isZhLocale, setLocale } from '../i18n';
import { hasStoredThemePref, setThemePref, type ThemePref } from '../shared/theme';
export type { CompanionShaderPackage } from '../shared/types';

const COMP_PREFS_COOKIE = 'mpvhub_comp_prefs';

export interface CompanionDefaults {
  defaultLocale?: string;
  defaultTheme?: 'auto' | 'light' | 'dark' | '';
}

export interface CompanionLocalPrefs {
  locale?: 'en' | 'zh-CN';
  theme?: ThemePref;
}

function parseAllowedLocale(v: unknown): 'en' | 'zh-CN' | undefined {
  if (typeof v !== 'string') return undefined;
  const norm = v.trim().toLowerCase().replace(/_/g, '-');
  if (isZhLocale(norm)) return 'zh-CN';
  if (norm === 'en' || norm.startsWith('en-')) return 'en';
  return undefined;
}

function parseAllowedTheme(v: unknown): ThemePref | undefined {
  return v === 'auto' || v === 'light' || v === 'dark' ? v : undefined;
}

export function readCompanionPrefsCookie(): CompanionLocalPrefs {
  if (typeof document === 'undefined' || !document.cookie) return {};
  try {
    const entries = document.cookie.split(';');
    for (const rawEntry of entries) {
      const idx = rawEntry.indexOf('=');
      if (idx <= 0) continue;
      if (rawEntry.slice(0, idx).trim() !== COMP_PREFS_COOKIE) continue;
      const rawVal = rawEntry.slice(idx + 1).trim();
      let decoded = rawVal;
      try {
        decoded = decodeURIComponent(rawVal);
      } catch {
        return {};
      }
      const out: CompanionLocalPrefs = {};
      for (const pair of decoded.split('&')) {
        const eq = pair.indexOf('=');
        if (eq <= 0) continue;
        const k = pair.slice(0, eq).trim();
        const v = pair.slice(eq + 1).trim();
        if (k === 'locale') {
          const loc = parseAllowedLocale(v);
          if (loc) out.locale = loc;
        } else if (k === 'theme') {
          const th = parseAllowedTheme(v);
          if (th) out.theme = th;
        }
      }
      return out;
    }
  } catch { /* ignore */ }
  return {};
}

export function writeCompanionPrefsCookie(patch: Partial<CompanionLocalPrefs>): CompanionLocalPrefs {
  const cur = readCompanionPrefsCookie();
  const next: CompanionLocalPrefs = { ...cur };
  if (patch.locale !== undefined) {
    const loc = parseAllowedLocale(patch.locale);
    if (loc) next.locale = loc;
  }
  if (patch.theme !== undefined) {
    const th = parseAllowedTheme(patch.theme);
    if (th) next.theme = th;
  }
  const parts: string[] = [];
  if (next.locale) parts.push(`locale=${next.locale}`);
  if (next.theme) parts.push(`theme=${next.theme}`);
  if (typeof document !== 'undefined' && parts.length > 0) {
    try {
      document.cookie = `${COMP_PREFS_COOKIE}=${encodeURIComponent(parts.join('&'))}; Path=/; Max-Age=31536000; SameSite=Strict`;
    } catch { /* ignore */ }
  }
  return next;
}

// Hydrate Companion client-only cookie overrides synchronously before first paint (precedence: cookie > localStorage).
export function hydrateCompanionCookiePrefs(): void {
  const cookie = readCompanionPrefsCookie();
  if (cookie.locale) {
    void setLocale(cookie.locale, { silent: true, persistLocalStorage: false });
  }
  if (cookie.theme) {
    setThemePref(cookie.theme, { silent: true, persistLocalStorage: false });
  }
}

// Resolve Companion preference precedence: cookie -> localStorage -> server defaultLocale/defaultTheme -> navigator/system.
export function applyCompanionServerDefaults(defaults?: CompanionDefaults | null): void {
  if (!defaults) return;
  const cookie = readCompanionPrefsCookie();
  if (!cookie.locale && !hasStoredLocale()) {
    const srvLoc = parseAllowedLocale(defaults.defaultLocale);
    if (srvLoc) {
      void setLocale(srvLoc, { silent: true, persistLocalStorage: false });
    }
  }
  if (!cookie.theme && !hasStoredThemePref()) {
    const srvTheme = parseAllowedTheme(defaults.defaultTheme);
    if (srvTheme) {
      setThemePref(srvTheme, { silent: true, persistLocalStorage: false });
    }
  }
}

let companionCsrf = '';
let onCompanionUnauth: (() => void) | null = null;
let inflightCompCsrfRefresh: Promise<boolean> | null = null;

export function setCompanionUnauthorizedHandler(fn: (() => void) | null) {
  onCompanionUnauth = fn;
}

export function clearCompanionCsrf() {
  companionCsrf = '';
}

async function refreshCompanionCsrf(): Promise<boolean> {
  if (inflightCompCsrfRefresh) return inflightCompCsrfRefresh;
  inflightCompCsrfRefresh = (async () => {
    try {
      const sess = await fetch('/api/companion/session', { cache: 'no-store' });
      if (!sess.ok) return false;
      const data = await sess.json().catch(() => null);
      if (data && typeof data.csrfToken === 'string' && data.csrfToken) {
        companionCsrf = data.csrfToken;
        return true;
      }
      return false;
    } catch {
      return false;
    } finally {
      inflightCompCsrfRefresh = null;
    }
  })();
  return inflightCompCsrfRefresh;
}

export async function bootstrapCompanionSession(): Promise<
  { ok: boolean; error?: string } & CompanionDefaults
> {
  try {
    const hash = window.location.hash || '';
    const m = hash.match(/pair=([0-9a-fA-F]+)/);
    if (m && m[1]) {
      const token = m[1];
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
      const resp = await fetch('/api/companion/pair', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token }),
      });
      if (resp.ok) {
        const data = await resp.json();
        companionCsrf = data.csrfToken || '';
        return {
          ok: true,
          defaultLocale: data.defaultLocale,
          defaultTheme: data.defaultTheme,
        };
      }
      const err = await resp.json().catch(() => ({ error: 'pairing_failed' }));
      return { ok: false, error: err.error };
    }

    const sess = await fetch('/api/companion/session', { cache: 'no-store' });
    if (sess.ok) {
      const data = await sess.json();
      companionCsrf = data.csrfToken || '';
      return {
        ok: true,
        defaultLocale: data.defaultLocale,
        defaultTheme: data.defaultTheme,
      };
    }
    return { ok: false };
  } catch {
    return { ok: false, error: 'network_unreachable' };
  }
}

export async function pairWithCode(code: string): Promise<
  { ok: boolean; status?: number; error?: string; attemptsRemaining?: number } & CompanionDefaults
> {
  const resp = await fetch('/api/companion/pair', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: code.trim() }),
  });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (resp.ok) {
    companionCsrf = data.csrfToken || '';
    return {
      ok: true,
      defaultLocale: data.defaultLocale,
      defaultTheme: data.defaultTheme,
    };
  }
  return {
    ok: false,
    status: resp.status,
    error: data.error,
    attemptsRemaining: typeof data.attemptsRemaining === 'number' ? data.attemptsRemaining : undefined,
  };
}

export async function compGet<T>(url: string): Promise<T> {
  const resp = await fetch(url, {
    cache: 'no-store',
    headers: { 'X-Mpvhub-Locale': getLocale() },
  });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (!resp.ok) {
    if (resp.status === 401 && onCompanionUnauth) {
      companionCsrf = '';
      onCompanionUnauth();
    }
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}

export async function compPost<T>(url: string, body: unknown): Promise<T> {
  const send = async () => {
    const resp = await fetch(url, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        'X-CSRF-Token': companionCsrf,
        'X-Mpvhub-Locale': getLocale(),
      },
      body: JSON.stringify(body),
    });
    const data = await resp.json().catch(() => ({ error: resp.statusText }));
    return { resp, data };
  };

  let { resp, data } = await send();
  if (!resp.ok && resp.status === 403 && data?.error === 'invalid_csrf_token') {
    const refreshed = await refreshCompanionCsrf();
    if (refreshed) {
      ({ resp, data } = await send());
    }
  }
  if (!resp.ok) {
    if (resp.status === 401 && onCompanionUnauth) {
      companionCsrf = '';
      onCompanionUnauth();
    }
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}
