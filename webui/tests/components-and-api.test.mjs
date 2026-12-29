import assert from 'node:assert/strict';
import test, { after, before } from 'node:test';
import { cleanupWebuiHarness, findElements, flushEffects, loadWebuiHarness } from './helpers/test-env.mjs';

let mod = null;

before(async () => {
  mod = await loadWebuiHarness();
});

after(() => {
  cleanupWebuiHarness();
});

test('RichTextView enforces https: image guard, renders link.text, and toggles native spoiler button under globalReveal', async () => {
  const { h, render, RichTextView, hasMaskedRichText } = mod;
  const root = document.createElement('div');

  const rich = {
    nodes: [
      { kind: 'image', url: 'https://cdn.example.com/safe.png', alt: 'Safe PNG' },
      { kind: 'image', url: 'http://insecure.example.com/blocked.png', alt: 'Insecure HTTP' },
      { kind: 'image', url: 'javascript:alert(1)', alt: 'XSS Img' },
      { kind: 'link', url: 'https://example.com/ep1', text: 'Episode 1' },
      { kind: 'link', url: 'javascript:alert(1)', text: 'No Link Here' },
      { kind: 'styled', style: 'masked', children: [{ kind: 'text', text: 'Hidden Plot' }] },
    ],
  };

  assert.equal(hasMaskedRichText(rich), true);
  render(h(RichTextView, { value: rich, revealMasked: false }), root);
  await flushEffects();

  const imgs = findElements(root, (el) => el.localName === 'img');
  assert.equal(imgs.length, 1);
  assert.equal(imgs[0].getAttribute('src'), 'https://cdn.example.com/safe.png');
  assert.ok(root.textContent.includes('Insecure HTTP'));
  assert.ok(root.textContent.includes('XSS Img'));

  const links = findElements(root, (el) => el.localName === 'a');
  assert.equal(links.length, 1);
  assert.equal(links[0].getAttribute('href'), 'https://example.com/ep1');
  assert.equal(links[0].textContent, 'Episode 1');
  assert.ok(root.textContent.includes('No Link Here'));

  // MaskedSpan uses semantic native <button type="button" class="spoiler"> with aria-pressed
  let spoilers = findElements(root, (el) => el.className.includes('spoiler'));
  assert.equal(spoilers.length, 1);
  assert.equal(spoilers[0].localName, 'button');
  assert.equal(spoilers[0].getAttribute('type'), 'button');
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler revealed');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'true');

  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  // Switch globalReveal === true -> reveals MaskedSpan, and clicking still hides it individually
  render(h(RichTextView, { value: rich, revealMasked: true }), root);
  await flushEffects();
  spoilers = findElements(root, (el) => el.className.includes('spoiler'));
  assert.equal(spoilers[0].className, 'spoiler revealed');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'true');

  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler revealed');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'true');

  // Toggling globalReveal back to false resets localOverride so it obeys globalReveal again
  render(h(RichTextView, { value: rich, revealMasked: false }), root);
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  render(null, root);
});

test('ModalDialog sets WCAG dialog ARIA attributes, moves focus, and handles Escape and backdrop scrim clicks', async () => {
  const { h, render, ModalDialog } = mod;
  const root = document.createElement('div');
  let closed = 0;

  render(
    h(
      ModalDialog,
      {
        labelledBy: 'dlg-title',
        onClose: () => {
          closed += 1;
        },
      },
      [
        h('h3', { id: 'dlg-title' }, 'Confirm Action'),
        h('button', { type: 'button', id: 'dlg-close' }, 'Close'),
      ],
    ),
    root,
  );
  await flushEffects();

  const dialogs = findElements(root, (el) => el.getAttribute('role') === 'dialog');
  assert.equal(dialogs.length, 1);
  assert.equal(dialogs[0].getAttribute('aria-modal'), 'true');
  assert.equal(dialogs[0].getAttribute('aria-labelledby'), 'dlg-title');
  assert.equal(document.activeElement?.getAttribute('id'), 'dlg-close');

  // Escape closes dialog
  let escPrevented = false;
  document.dispatchEvent({
    type: 'keydown',
    key: 'Escape',
    preventDefault() {
      escPrevented = true;
    },
    stopPropagation() {},
  });
  assert.equal(escPrevented, true);
  assert.equal(closed, 1);

  // Backdrop scrim button closes dialog cleanly
  const scrims = findElements(root, (el) => el.className.includes('modal-backdrop-scrim'));
  assert.equal(scrims.length, 1);
  assert.equal(scrims[0].localName, 'button');
  scrims[0].click();
  assert.equal(closed, 2);

  render(null, root);
});

test('ExtPanel ignores stale mount extEvent and never deadlocks in loading=true when silent reload supersedes mount fetch', async () => {
  const { h, render, ExtPanel } = mod;
  const origFetch = globalThis.fetch;
  const root = document.createElement('div');
  const pendingResolvers = [];
  let schemaCalls = 0;

  try {
    globalThis.fetch = (url) => {
      if (String(url).endsWith('/schema')) {
        schemaCalls += 1;
        return new Promise((resolve) => {
          pendingResolvers.push(resolve);
        });
      }
      return Promise.resolve({ ok: true, status: 200, json: async () => ({ occupied: {} }) });
    };

    const ext = {
      protocolVersion: 'ext-v1',
      pluginId: 'sample/ext',
      displayName: 'Sample Ext',
      capabilities: { adminSchema: true, adminSave: true },
      configFile: 'script-opts/sample.json',
    };

    const staleEvent = { kind: 'schema', windowId: 'win-1', pluginId: 'sample/ext', seq: 42 };
    render(h(ExtPanel, { instanceId: 'win-1', ext, mode: 'live', extEvent: staleEvent }), root);
    await flushEffects();
    assert.equal(schemaCalls, 1, 'Stale historical extEvent on mount must not trigger a second schema fetch');

    const liveEvent = { kind: 'schema', windowId: 'win-1', pluginId: 'sample/ext', seq: 43 };
    render(h(ExtPanel, { instanceId: 'win-1', ext, mode: 'live', extEvent: liveEvent }), root);
    await flushEffects();
    assert.equal(schemaCalls, 2, 'New ext.schema event should trigger silent reload');

    const schemaPayload = {
      pluginId: 'sample/ext',
      displayName: 'Sample Ext',
      configFile: 'script-opts/sample.json',
      capabilities: { adminSchema: true, adminSave: true },
      values: { enabled: true },
      fields: [{ key: 'enabled', label: 'Enabled', type: 'bool' }],
    };

    pendingResolvers[0]({ ok: true, status: 200, json: async () => schemaPayload });
    await flushEffects();
    pendingResolvers[1]({ ok: true, status: 200, json: async () => schemaPayload });
    await flushEffects();

    assert.ok(root.textContent.includes('Sample Ext'), 'Expected loaded schema heading to render');
    assert.equal(root.textContent.includes('ext.loading'), false, 'Must not remain deadlocked in loading');
    assert.equal(
      root.textContent.includes('Loading Sample Ext'),
      false,
      'Must not remain deadlocked in loading',
    );
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});

test('adminPost and compPost auto-recover once on 403 invalid_csrf_token', async () => {
  const { adminPost, setAdminCsrf, getAdminCsrf, compPost, clearCompanionCsrf } = mod;
  const origFetch = globalThis.fetch;

  try {
    setAdminCsrf('stale-admin-csrf');
    const calls = [];
    globalThis.fetch = async (url, init = {}) => {
      calls.push({ url, method: init.method || 'GET', csrf: init.headers?.['X-CSRF-Token'] });
      if (url === '/api/auth/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'fresh-admin-csrf' }) };
      }
      if (init.headers?.['X-CSRF-Token'] === 'stale-admin-csrf') {
        return {
          ok: false,
          status: 403,
          statusText: 'Forbidden',
          json: async () => ({ error: 'invalid_csrf_token' }),
        };
      }
      return { ok: true, status: 200, json: async () => ({ ok: true }) };
    };
    const res = await adminPost('/api/admin/test', { a: 1 });
    assert.deepEqual(res, { ok: true });
    assert.equal(getAdminCsrf(), 'fresh-admin-csrf');
    assert.equal(calls.length, 3);
    assert.equal(calls[1].url, '/api/auth/session');
    assert.equal(calls[2].csrf, 'fresh-admin-csrf');

    clearCompanionCsrf();
    let compAttempts = 0;
    globalThis.fetch = async (url, init = {}) => {
      if (url === '/api/companion/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'fresh-comp-csrf' }) };
      }
      compAttempts += 1;
      if (init.headers?.['X-CSRF-Token'] !== 'fresh-comp-csrf') {
        return {
          ok: false,
          status: 403,
          statusText: 'Forbidden',
          json: async () => ({ error: 'invalid_csrf_token' }),
        };
      }
      return { ok: true, status: 200, json: async () => ({ paused: true }) };
    };
    const compRes = await compPost('/api/companion/instances/w1/playback', { action: 'toggle_pause' });
    assert.deepEqual(compRes, { paused: true });
    assert.equal(compAttempts, 2);

    let stuckAttempts = 0;
    globalThis.fetch = async (url) => {
      if (url === '/api/companion/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'still-bad' }) };
      }
      stuckAttempts += 1;
      return {
        ok: false,
        status: 403,
        statusText: 'Forbidden',
        json: async () => ({ error: 'invalid_csrf_token' }),
      };
    };
    await assert.rejects(() => compPost('/api/companion/instances/w1/playback', {}), /invalid_csrf_token/);
    assert.equal(stuckAttempts, 2);
  } finally {
    globalThis.fetch = origFetch;
  }
});
