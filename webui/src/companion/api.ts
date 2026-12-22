let companionCsrf = '';

export async function bootstrapCompanionSession(): Promise<{ ok: boolean; error?: string }> {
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
      return { ok: true };
    }
    const err = await resp.json().catch(() => ({ error: 'pairing_failed' }));
    return { ok: false, error: err.error };
  }

  const sess = await fetch('/api/companion/session');
  if (sess.ok) {
    const data = await sess.json();
    companionCsrf = data.csrfToken || '';
    return { ok: true };
  }
  return { ok: false };
}

export async function pairWithCode(code: string): Promise<{ ok: boolean; error?: string; attemptsRemaining?: number }> {
  const resp = await fetch('/api/companion/pair', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code: code.trim() }),
  });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (resp.ok) {
    companionCsrf = data.csrfToken || '';
    return { ok: true };
  }
  return { ok: false, error: data.error, attemptsRemaining: data.attemptsRemaining };
}

export async function compGet<T>(url: string): Promise<T> {
  const resp = await fetch(url, { cache: 'no-store' });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (!resp.ok) {
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}

export async function compPost<T>(url: string, body: unknown): Promise<T> {
  const resp = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-CSRF-Token': companionCsrf,
    },
    body: JSON.stringify(body),
  });
  const data = await resp.json().catch(() => ({ error: resp.statusText }));
  if (!resp.ok) {
    throw Object.assign(new Error(data.error || resp.statusText), { status: resp.status, body: data });
  }
  return data as T;
}
