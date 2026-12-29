import test, { after, before } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import * as esbuild from 'esbuild';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const webuiDir = path.resolve(__dirname, '..');

// Minimal synchronous DOM implementation for mounting real Preact components without extra npm deps.
class MockNode {
  constructor(nodeType) {
    this.nodeType = nodeType;
    this.parentNode = null;
    this.childNodes = [];
  }
  get firstChild() {
    return this.childNodes[0] || null;
  }
  get nextSibling() {
    if (!this.parentNode) return null;
    const idx = this.parentNode.childNodes.indexOf(this);
    return idx >= 0 && idx + 1 < this.parentNode.childNodes.length ? this.parentNode.childNodes[idx + 1] : null;
  }
}

class MockText extends MockNode {
  constructor(data) {
    super(3);
    this._data = String(data ?? '');
  }
  get data() {
    return this._data;
  }
  set data(v) {
    this._data = String(v ?? '');
  }
  get nodeValue() {
    return this._data;
  }
  set nodeValue(v) {
    this._data = String(v ?? '');
  }
  get textContent() {
    return this._data;
  }
  set textContent(v) {
    this._data = String(v ?? '');
  }
}

class MockElement extends MockNode {
  constructor(tagName) {
    super(1);
    this.tagName = String(tagName).toUpperCase();
    this.localName = String(tagName).toLowerCase();
    this.attributes = Object.create(null);
    this.dataset = Object.create(null);
    this.style = Object.create(null);
    this.onclick = null;
    this.onkeydown = null;
    this._domEvents = new Map();
  }
  get className() {
    return this.attributes.class || '';
  }
  set className(v) {
    if (v === '' || v == null) delete this.attributes.class;
    else this.attributes.class = String(v);
  }
  get tabIndex() {
    return this.attributes.tabindex !== undefined ? Number(this.attributes.tabindex) : -1;
  }
  set tabIndex(v) {
    if (v === null || v === undefined) delete this.attributes.tabindex;
    else this.attributes.tabindex = String(v);
  }
  focus() {
    if (globalThis.document) globalThis.document.activeElement = this;
  }
  contains(node) {
    let cur = node;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }
  querySelectorAll(sel) {
    const out = [];
    const wantButtons = sel.includes('button');
    findElements(this, (el) => {
      if (wantButtons && el.localName === 'button' && el.getAttribute('disabled') === null) return true;
      return false;
    }, out);
    return out;
  }
  querySelector(sel) {
    return this.querySelectorAll(sel)[0] || null;
  }
  setAttribute(name, value) {
    this.attributes[String(name).toLowerCase()] = String(value);
  }
  getAttribute(name) {
    const key = String(name).toLowerCase();
    return Object.prototype.hasOwnProperty.call(this.attributes, key) ? this.attributes[key] : null;
  }
  removeAttribute(name) {
    delete this.attributes[String(name).toLowerCase()];
  }
  appendChild(child) {
    return this.insertBefore(child, null);
  }
  insertBefore(child, before) {
    if (child.parentNode) {
      child.parentNode.removeChild(child);
    }
    child.parentNode = this;
    if (before && this.childNodes.includes(before)) {
      this.childNodes.splice(this.childNodes.indexOf(before), 0, child);
    } else {
      this.childNodes.push(child);
    }
    return child;
  }
  removeChild(child) {
    const idx = this.childNodes.indexOf(child);
    if (idx >= 0) {
      this.childNodes.splice(idx, 1);
      child.parentNode = null;
    }
    return child;
  }
  addEventListener(type, fn) {
    const key = String(type).toLowerCase();
    if (!this._domEvents.has(key)) this._domEvents.set(key, new Set());
    this._domEvents.get(key).add(fn);
  }
  removeEventListener(type, fn) {
    const key = String(type).toLowerCase();
    this._domEvents.get(key)?.delete(fn);
  }
  dispatchEvent(ev) {
    const key = String(ev.type).toLowerCase();
    const handlers = this._domEvents.get(key);
    if (handlers) {
      for (const fn of [...handlers]) fn.call(this, ev);
    }
    return true;
  }
  click() {
    this.dispatchEvent({ type: 'click', stopPropagation() {}, preventDefault() {}, target: this, currentTarget: this });
  }
  get textContent() {
    return this.childNodes.map((c) => c.textContent).join('');
  }
  set textContent(v) {
    this.childNodes = [];
    if (v !== '' && v != null) this.appendChild(new MockText(v));
  }
}

function findElements(root, pred, out = []) {
  for (const child of root.childNodes || []) {
    if (child.nodeType === 1) {
      if (pred(child)) out.push(child);
      findElements(child, pred, out);
    }
  }
  return out;
}

function installMockDom() {
  const docEl = new MockElement('html');
  const docEvents = new Map();
  const mockDoc = {
    documentElement: docEl,
    activeElement: null,
    title: '',
    cookie: '',
    createElement: (tag) => new MockElement(tag),
    createElementNS: (_ns, tag) => new MockElement(tag),
    createTextNode: (txt) => new MockText(txt),
    addEventListener(type, fn) {
      const key = String(type).toLowerCase();
      if (!docEvents.has(key)) docEvents.set(key, new Set());
      docEvents.get(key).add(fn);
    },
    removeEventListener(type, fn) {
      const key = String(type).toLowerCase();
      docEvents.get(key)?.delete(fn);
    },
    dispatchEvent(ev) {
      const key = String(ev.type).toLowerCase();
      const handlers = docEvents.get(key);
      if (handlers) {
        for (const fn of [...handlers]) fn.call(mockDoc, ev);
      }
      return true;
    },
  };
  const storage = new Map();
  const sessStorage = new Map();
  const mockWin = {
    document: mockDoc,
    location: { hash: '', pathname: '/', search: '' },
    history: { replaceState() {} },
    setTimeout: globalThis.setTimeout.bind(globalThis),
    clearTimeout: globalThis.clearTimeout.bind(globalThis),
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: {
      getItem: (k) => (sessStorage.has(k) ? sessStorage.get(k) : null),
      setItem: (k, v) => sessStorage.set(k, String(v)),
      removeItem: (k) => sessStorage.delete(k),
    },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  };
  globalThis.document = mockDoc;
  globalThis.window = mockWin;
  Object.defineProperty(globalThis, 'navigator', {
    value: { language: 'en', languages: ['en'] },
    configurable: true,
  });
  return { mockDoc, mockWin };
}

function flushEffects() {
  return new Promise((resolve) => setTimeout(resolve, 15));
}

let tmpDir = '';
let mod = null;

before(async () => {
  installMockDom();
  tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mpvhub-webui-test-'));
  const bundlePath = path.join(tmpDir, 'harness.mjs');
  await esbuild.build({
    stdin: {
      contents: `
        export { h, render, options } from 'preact';
        export {
          pickExtDisplayName,
          pickShaderPackageName,
          eventToMpvKey,
          normalizeKeyToken,
          formatMpvKeyDisplay,
          shouldShowKeyDisplayHint,
        } from './src/shared/types.ts';
        export { isZhLocale, matchSupportedLocale, pickLocalizedField } from './src/i18n/index.tsx';
        export { RichTextView, hasMaskedRichText } from './src/shared/RichTextView.tsx';
        export { ModalDialog } from './src/shared/Controls.tsx';
        export { adminPost, setAdminCsrf, getAdminCsrf } from './src/admin/api.ts';
        export { compPost, clearCompanionCsrf } from './src/companion/api.ts';
        export { default as ExtPanel } from './src/admin/ExtPanel.tsx';
        export { hasConfigurableOptions } from './src/admin/StorePanel.tsx';
        export { default as en } from './src/i18n/locales/en.ts';
        export { default as zhCN } from './src/i18n/locales/zh-CN.ts';
        export { default as adminEn } from './src/i18n/locales/admin-en.ts';
        export { default as adminZhCN } from './src/i18n/locales/admin-zh-CN.ts';
      `,
      resolveDir: webuiDir,
      loader: 'ts',
    },
    bundle: true,
    format: 'esm',
    platform: 'neutral',
    mainFields: ['module', 'main'],
    jsx: 'automatic',
    jsxImportSource: 'preact',
    outfile: bundlePath,
  });
  mod = await import(pathToFileURL(bundlePath).href);
  mod.options.debounceRendering = (fn) => fn();
  mod.options.requestAnimationFrame = (fn) => queueMicrotask(fn);
});

after(() => {
  if (tmpDir) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

test('pickExtDisplayName resolves exact, case-insensitive exact, base prefix, zh-* variants, and fallback', () => {
  const { pickExtDisplayName } = mod;
  const ext = {
    displayName: 'Fallback Extension',
    displayNameL10n: {
      zh: '中文通用',
      'zh-CN': '简体扩展',
      'zh-TW': '繁體擴展',
      ja: '日本語拡張',
    },
  };
  assert.equal(pickExtDisplayName(ext, 'zh-CN'), '简体扩展');
  assert.equal(pickExtDisplayName(ext, 'zh-cn'), '简体扩展');
  assert.equal(pickExtDisplayName(ext, 'ZH-tw'), '繁體擴展');
  assert.equal(pickExtDisplayName(ext, 'zh-HK'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'zh-Hans'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'zh'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'ja-JP'), '日本語拡張');
  assert.equal(pickExtDisplayName(ext, 'en'), 'Fallback Extension');
  assert.equal(pickExtDisplayName({ displayName: 'Plain' }, 'zh-CN'), 'Plain');

  // When only zh-CN is declared, all Chinese tags (zh-TW, zh-HK, zh-Hans, zh-SG, zh) resolve to zh-CN
  const zhOnlyExt = {
    displayName: 'Remote Media Browser',
    displayNameL10n: { 'zh-CN': '手机远程选片' },
  };
  for (const tag of ['zh', 'zh-CN', 'zh-Hans', 'zh-SG', 'zh-TW', 'zh-HK', 'ZH-tw', 'zh_CN']) {
    assert.equal(pickExtDisplayName(zhOnlyExt, tag), '手机远程选片', `Failed for tag ${tag}`);
  }
  assert.equal(pickExtDisplayName(zhOnlyExt, 'en'), 'Remote Media Browser');
});

test('pickShaderPackageName & pickLocalizedField resolve exact locale first then generalized zh* fallback', () => {
  const { pickShaderPackageName, pickLocalizedField, isZhLocale, matchSupportedLocale } = mod;

  for (const tag of ['zh', 'zh-CN', 'zh-Hans', 'zh-SG', 'zh-TW', 'zh-HK', 'ZH-HK']) {
    assert.equal(isZhLocale(tag), true, `isZhLocale(${tag})`);
    assert.equal(matchSupportedLocale(tag), 'zh-CN', `matchSupportedLocale(${tag})`);
  }
  assert.equal(isZhLocale('en'), false);
  assert.equal(isZhLocale('en-US'), false);
  assert.equal(isZhLocale('ja'), false);

  const shaderPkg = {
    packageId: 'mpvhub/anime4k',
    name: 'Anime4K',
    l10n: {
      'zh-CN': { name: 'Anime4K 动漫超分' },
      'zh-TW': { name: 'Anime4K 動漫超分' },
    },
  };
  // Exact match wins over zh-CN fallback
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-TW'), 'Anime4K 動漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'ZH-tw'), 'Anime4K 動漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-CN'), 'Anime4K 动漫超分');
  // Other Chinese variants fall back cleanly to zh-CN
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-HK'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-Hans'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-SG'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh'), 'Anime4K 动漫超分');
  // English & non-Chinese fall back to pkg.name
  assert.equal(pickShaderPackageName(shaderPkg, 'en'), 'Anime4K');
  assert.equal(pickShaderPackageName(shaderPkg, 'en-US'), 'Anime4K');
  // Graceful fallback when l10n or name is absent
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr', name: 'AMD FSR' }, 'zh-CN'), 'AMD FSR');
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr' }, 'zh-CN'), 'mpvhub/fsr');
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr' }, 'en'), 'mpvhub/fsr');

  // pickLocalizedField generalized zh* resolution
  const l10nMap = { 'zh-CN': { label: '画质增强' }, 'zh-TW': { label: '畫質增強' } };
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-TW'), '畫質增強');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-HK'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-Hans'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'en'), 'Quality');
});

test('eventToMpvKey handles shifted punctuation, SHARP, macOS Option/Dead fallback, and non-QWERTY layouts', () => {
  const { eventToMpvKey } = mod;
  const mkEv = (props) => ({
    key: '',
    code: '',
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    metaKey: false,
    ...props,
  });

  // Cancel & modifier-only
  assert.equal(eventToMpvKey(mkEv({ key: 'Escape', code: 'Escape' })), '__CANCEL__');
  assert.equal(eventToMpvKey(mkEv({ key: 'Shift', code: 'ShiftLeft', shiftKey: true })), null);
  assert.equal(eventToMpvKey(mkEv({ key: 'Control', code: 'ControlLeft', ctrlKey: true })), null);
  assert.equal(eventToMpvKey(mkEv({ key: 'Alt', code: 'AltLeft', altKey: true })), null);

  // Shifted punctuation strips redundant Shift+
  assert.equal(eventToMpvKey(mkEv({ key: '!', code: 'Digit1', shiftKey: true })), '!');
  assert.equal(eventToMpvKey(mkEv({ key: '@', code: 'Digit2', shiftKey: true })), '@');
  assert.equal(eventToMpvKey(mkEv({ key: '?', code: 'Slash', shiftKey: true })), '?');
  assert.equal(eventToMpvKey(mkEv({ key: '{', code: 'BracketLeft', shiftKey: true })), '{');
  assert.equal(eventToMpvKey(mkEv({ key: '?', code: 'Slash', ctrlKey: true, shiftKey: true })), 'Ctrl+?');

  // '#' maps to SHARP without redundant Shift+; ';' is rejected
  assert.equal(eventToMpvKey(mkEv({ key: '#', code: 'Digit3', shiftKey: true })), 'SHARP');
  assert.equal(eventToMpvKey(mkEv({ key: '#', code: 'Digit3', ctrlKey: true, shiftKey: true })), 'Ctrl+SHARP');
  assert.equal(eventToMpvKey(mkEv({ key: '#', code: 'Backslash', shiftKey: false })), 'SHARP');
  assert.equal(eventToMpvKey(mkEv({ key: ';', code: 'Semicolon' })), null);

  // macOS Option+key producing Dead or non-ASCII falls back to physical ev.code
  assert.equal(eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE', altKey: true })), 'Alt+e');
  assert.equal(eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE', altKey: true, shiftKey: true })), 'Alt+Shift+e');
  assert.equal(eventToMpvKey(mkEv({ key: 'å', code: 'KeyA', altKey: true })), 'Alt+a');
  assert.equal(eventToMpvKey(mkEv({ key: '¡', code: 'Digit1', altKey: true })), 'Alt+1');
  assert.equal(eventToMpvKey(mkEv({ key: '\u00A0', code: 'Space', altKey: true })), 'Alt+SPACE');
  assert.equal(eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE' })), null);

  // Non-QWERTY layouts (e.g. AZERTY pressing physical KeyQ produces 'a') prefer ev.key
  assert.equal(eventToMpvKey(mkEv({ key: 'a', code: 'KeyQ' })), 'a');
  assert.equal(eventToMpvKey(mkEv({ key: 'A', code: 'KeyQ', shiftKey: true })), 'Shift+a');
  assert.equal(eventToMpvKey(mkEv({ key: 'z', code: 'KeyW', ctrlKey: true })), 'Ctrl+z');

  // Special & function keys
  assert.equal(eventToMpvKey(mkEv({ key: ' ', code: 'Space' })), 'SPACE');
  assert.equal(eventToMpvKey(mkEv({ key: 'ArrowRight', code: 'ArrowRight', ctrlKey: true })), 'Ctrl+RIGHT');
  assert.equal(eventToMpvKey(mkEv({ key: 'F10', code: 'F10' })), 'F10');
});

test('RichTextView enforces https: image guard, renders link.text, and toggles MaskedSpan under globalReveal', async () => {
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

  // Only https: image renders as <img>; http: and javascript: degrade to fallback text
  const imgs = findElements(root, (el) => el.localName === 'img');
  assert.equal(imgs.length, 1);
  assert.equal(imgs[0].getAttribute('src'), 'https://cdn.example.com/safe.png');
  assert.ok(root.textContent.includes('Insecure HTTP'));
  assert.ok(root.textContent.includes('XSS Img'));

  // Safe link renders node.text; unsafe link renders text without <a>
  const links = findElements(root, (el) => el.localName === 'a');
  assert.equal(links.length, 1);
  assert.equal(links[0].getAttribute('href'), 'https://example.com/ep1');
  assert.equal(links[0].textContent, 'Episode 1');
  assert.ok(root.textContent.includes('No Link Here'));

  // MaskedSpan starts hidden when globalReveal === false, exposes button ARIA + toggles on click & Enter/Space
  let spoilers = findElements(root, (el) => el.className.includes('spoiler'));
  assert.equal(spoilers.length, 1);
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('role'), 'button');
  assert.equal(spoilers[0].getAttribute('tabindex'), '0');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  // Toggle via Enter key
  let enterPrevented = false;
  spoilers[0].dispatchEvent({
    type: 'keydown',
    key: 'Enter',
    preventDefault() { enterPrevented = true; },
    stopPropagation() {},
    target: spoilers[0],
    currentTarget: spoilers[0],
  });
  await flushEffects();
  assert.equal(enterPrevented, true);
  assert.equal(spoilers[0].className, 'spoiler revealed');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'true');

  // Toggle back via Space key (preventing page scroll)
  let spacePrevented = false;
  spoilers[0].dispatchEvent({
    type: 'keydown',
    key: ' ',
    preventDefault() { spacePrevented = true; },
    stopPropagation() {},
    target: spoilers[0],
    currentTarget: spoilers[0],
  });
  await flushEffects();
  assert.equal(spacePrevented, true);
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  // Click toggle still works identically
  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler revealed');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'true');
  spoilers[0].click();
  await flushEffects();
  assert.equal(spoilers[0].className, 'spoiler');
  assert.equal(spoilers[0].getAttribute('aria-pressed'), 'false');

  // Switch globalReveal === true -> reveals MaskedSpan, AND clicking it still hides it individually!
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

test('ModalDialog sets WCAG dialog ARIA attributes, moves focus, and handles Escape cleanly', async () => {
  const { h, render, ModalDialog } = mod;
  const root = document.createElement('div');
  let closed = 0;

  render(
    h(
      ModalDialog,
      { labelledBy: 'dlg-title', onClose: () => { closed += 1; } },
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
    preventDefault() { escPrevented = true; },
    stopPropagation() {},
  });
  assert.equal(escPrevented, true);
  assert.equal(closed, 1);

  render(null, root);
});

test('adminPost and compPost auto-recover once on 403 invalid_csrf_token', async () => {
  const { adminPost, setAdminCsrf, getAdminCsrf, compPost, clearCompanionCsrf } = mod;
  const origFetch = globalThis.fetch;

  try {
    // Admin happy-path recovery
    setAdminCsrf('stale-admin-csrf');
    const calls = [];
    globalThis.fetch = async (url, init = {}) => {
      calls.push({ url, method: init.method || 'GET', csrf: init.headers?.['X-CSRF-Token'] });
      if (url === '/api/auth/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'fresh-admin-csrf' }) };
      }
      if (init.headers?.['X-CSRF-Token'] === 'stale-admin-csrf') {
        return { ok: false, status: 403, statusText: 'Forbidden', json: async () => ({ error: 'invalid_csrf_token' }) };
      }
      return { ok: true, status: 200, json: async () => ({ ok: true }) };
    };
    const res = await adminPost('/api/admin/test', { a: 1 });
    assert.deepEqual(res, { ok: true });
    assert.equal(getAdminCsrf(), 'fresh-admin-csrf');
    assert.equal(calls.length, 3);
    assert.equal(calls[1].url, '/api/auth/session');
    assert.equal(calls[2].csrf, 'fresh-admin-csrf');

    // Companion happy-path recovery + single-retry cap
    clearCompanionCsrf();
    let compAttempts = 0;
    globalThis.fetch = async (url, init = {}) => {
      if (url === '/api/companion/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'fresh-comp-csrf' }) };
      }
      compAttempts += 1;
      if (init.headers?.['X-CSRF-Token'] !== 'fresh-comp-csrf') {
        return { ok: false, status: 403, statusText: 'Forbidden', json: async () => ({ error: 'invalid_csrf_token' }) };
      }
      return { ok: true, status: 200, json: async () => ({ paused: true }) };
    };
    const compRes = await compPost('/api/companion/instances/w1/playback', { action: 'toggle_pause' });
    assert.deepEqual(compRes, { paused: true });
    assert.equal(compAttempts, 2);

    // Ensure retry happens at most once if server keeps returning 403
    let stuckAttempts = 0;
    globalThis.fetch = async (url) => {
      if (url === '/api/companion/session') {
        return { ok: true, status: 200, json: async () => ({ csrfToken: 'still-bad' }) };
      }
      stuckAttempts += 1;
      return { ok: false, status: 403, statusText: 'Forbidden', json: async () => ({ error: 'invalid_csrf_token' }) };
    };
    await assert.rejects(() => compPost('/api/companion/instances/w1/playback', {}), /invalid_csrf_token/);
    assert.equal(stuckAttempts, 2);
  } finally {
    globalThis.fetch = origFetch;
  }
});

test('EN/ZH i18n dictionaries maintain 100% key and placeholder parity with zero overlap', () => {
  const { en, zhCN, adminEn, adminZhCN } = mod;

  const extractPlaceholders = (s) => [...String(s).matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map((m) => m[1]).sort();

  const checkPair = (name, a, b) => {
    const keysA = Object.keys(a).sort();
    const keysB = Object.keys(b).sort();
    assert.deepEqual(keysA, keysB, `${name} key mismatch`);
    for (const k of keysA) {
      assert.ok(typeof a[k] === 'string' && a[k].length > 0, `${name} EN empty value for ${k}`);
      assert.ok(typeof b[k] === 'string' && b[k].length > 0, `${name} ZH empty value for ${k}`);
      assert.deepEqual(
        extractPlaceholders(a[k]),
        extractPlaceholders(b[k]),
        `${name} placeholder mismatch on key ${k}`,
      );
    }
  };

  checkPair('shared', en, zhCN);
  checkPair('admin', adminEn, adminZhCN);

  const sharedSet = new Set(Object.keys(en));
  for (const k of Object.keys(adminEn)) {
    assert.equal(sharedSet.has(k), false, `Duplicate i18n key across shared and admin catalogs: ${k}`);
  }

  // Verify zero unused i18n keys (accounting for known dynamic prefix `doctor.rule.*`) and zero `写只保护` typo
  const walkSrc = (dir) => {
    const out = [];
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) out.push(...walkSrc(full));
      else if (/\.(ts|tsx)$/.test(ent.name)) out.push(full);
    }
    return out;
  };
  const localeDir = path.join(webuiDir, 'src', 'i18n', 'locales');
  for (const f of fs.readdirSync(localeDir)) {
    const txt = fs.readFileSync(path.join(localeDir, f), 'utf8');
    assert.equal(txt.includes('写只保护'), false, `Typo '写只保护' found in ${f}`);
  }
  assert.ok(zhCN['ext.secretNewPlaceholder'].includes('只写保护'), 'Expected corrected 只写保护 in zh-CN');

  const nonLocaleSources = walkSrc(path.join(webuiDir, 'src'))
    .filter((f) => !f.startsWith(localeDir))
    .map((f) => fs.readFileSync(f, 'utf8'));

  const knownDynamicPrefixes = ['doctor.rule.'];
  const allKeys = [...Object.keys(en), ...Object.keys(adminEn)];
  const unusedKeys = [];
  for (const k of allKeys) {
    if (knownDynamicPrefixes.some((p) => k.startsWith(p))) continue;
    if (!nonLocaleSources.some((src) => src.includes(`'${k}'`) || src.includes(`"${k}"`))) {
      unusedKeys.push(k);
    }
  }
  assert.deepEqual(unusedKeys, [], `Unused i18n keys detected: ${unusedKeys.join(', ')}`);
});

test('Static guards: zero class="seg", zero dangerouslySetInnerHTML, and WCAG 2.1 AA contrast >= 4.5:1', () => {
  const walk = (dir) => {
    const files = [];
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) files.push(...walk(full));
      else if (/\.(ts|tsx|css)$/.test(ent.name)) files.push(full);
    }
    return files;
  };

  const srcFiles = walk(path.join(webuiDir, 'src'));
  assert.ok(srcFiles.length > 0);
  for (const f of srcFiles) {
    const txt = fs.readFileSync(f, 'utf8');
    assert.equal(txt.includes('dangerouslySetInnerHTML'), false, `Forbidden dangerouslySetInnerHTML in ${f}`);
    assert.equal(txt.includes('写只保护'), false, `Typo 写只保护 in ${f}`);
    if (/\.(ts|tsx)$/.test(f)) {
      assert.equal(/class\s*=\s*["']seg(?:\s|["'])/.test(txt), false, `Forbidden undefined class="seg" in ${f}`);
      for (const m of txt.matchAll(/<button\b([^>]*)>/g)) {
        assert.match(m[1], /\btype\s*=/, `Missing explicit type attribute on <button> in ${f}`);
      }
    }
  }

  // Companion HTML ships with a clean neutral default title
  const compHtml = fs.readFileSync(path.join(webuiDir, 'companion.html'), 'utf8');
  assert.match(compHtml, /<title>mpvhub Companion<\/title>/);

  // Verify WCAG 2.1 AA >= 4.5:1 across light and dark palette tokens in styles.css
  const css = fs.readFileSync(path.join(webuiDir, 'src', 'shared', 'styles.css'), 'utf8');
  assert.match(css, /button\.primary\s+\.muted\s*\{\s*color\s*:\s*var\(--accent-text\)\s*;\s*\}/, 'Expected button.primary .muted rule using var(--accent-text)');
  assert.match(css, /\.modal-footer-sticky\s*\{[\s\S]*?position\s*:\s*sticky;[\s\S]*?bottom\s*:\s*0;/, 'Expected sticky modal footer rule');
  const parseBlock = (re) => {
    const m = css.match(re);
    assert.ok(m, `Missing CSS block for ${re}`);
    const vars = {};
    for (const vm of m[1].matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
      vars[vm[1]] = vm[2].trim();
    }
    return vars;
  };

  const light = parseBlock(/:root,\s*:root\[data-theme="light"\]\s*\{([\s\S]*?)\}/);
  const dark = parseBlock(/:root\[data-theme="dark"\]\s*\{([\s\S]*?)\}/);

  const parseColor = (raw) => {
    if (raw.startsWith('#')) {
      const h = raw.slice(1);
      const full = h.length === 3 ? h.split('').map((c) => c + c).join('') : h;
      return { rgb: [parseInt(full.slice(0, 2), 16), parseInt(full.slice(2, 4), 16), parseInt(full.slice(4, 6), 16)], a: 1 };
    }
    const m = raw.match(/rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)/i);
    assert.ok(m, `Unsupported CSS color: ${raw}`);
    return { rgb: [Number(m[1]), Number(m[2]), Number(m[3])], a: m[4] === undefined ? 1 : Number(m[4]) };
  };
  const blend = (fg, bg) => fg.rgb.map((c, i) => c * fg.a + bg.rgb[i] * (1 - fg.a));
  const lum = ([r, g, b]) => {
    const f = (c) => {
      const n = c / 255;
      return n <= 0.04045 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4;
    };
    return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b);
  };
  const ratio = (rgb1, rgb2) => {
    const l1 = lum(rgb1);
    const l2 = lum(rgb2);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  };

  // Locked light palette tokens
  assert.equal(light['--accent'].toLowerCase(), '#b84d27');
  assert.equal(light['--accent-hover'].toLowerCase(), '#9e3f1d');
  assert.equal(light['--accent-soft'].toLowerCase(), '#9e3f1d');

  for (const [themeName, vars] of [['light', light], ['dark', dark]]) {
    const panel = parseColor(vars['--panel']);
    const bg = parseColor(vars['--bg']);
    const aside = parseColor(vars['--aside-bg']);
    const inset = parseColor(vars['--panel-inset']);
    const diffBg = parseColor(vars['--diff-bg']);

    const pairs = [
      ['primary btn', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent']).rgb],
      ['primary btn .muted', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent']).rgb],
      ['primary hover', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent-hover']).rgb],
      ['primary hover .muted', parseColor(vars['--accent-text']).rgb, parseColor(vars['--accent-hover']).rgb],
      ['accent on panel', parseColor(vars['--accent']).rgb, panel.rgb],
      ['accent-soft on panel', parseColor(vars['--accent-soft']).rgb, panel.rgb],
      ['accent-soft on inset', parseColor(vars['--accent-soft']).rgb, inset.rgb],
      ['active nav item', parseColor(vars['--accent-soft']).rgb, blend(parseColor(vars['--accent-bg']), aside)],
      ['accent badge on panel', parseColor(vars['--accent-soft']).rgb, blend(parseColor(vars['--accent-bg']), panel)],
      ['text on panel', parseColor(vars['--text']).rgb, panel.rgb],
      ['text on bg', parseColor(vars['--text']).rgb, bg.rgb],
      ['muted on panel', parseColor(vars['--muted']).rgb, panel.rgb],
      ['muted on aside', parseColor(vars['--muted']).rgb, aside.rgb],
      ['ok banner on panel', parseColor(vars['--ok-text']).rgb, blend(parseColor(vars['--ok-bg']), panel)],
      ['warn banner on panel', parseColor(vars['--warn-text']).rgb, blend(parseColor(vars['--warn-bg']), panel)],
      ['err banner on panel', parseColor(vars['--err-text']).rgb, blend(parseColor(vars['--err-bg']), panel)],
      ['diff add', parseColor(vars['--diff-add-fg']).rgb, blend(parseColor(vars['--diff-add-bg']), diffBg)],
      ['diff del', parseColor(vars['--diff-del-fg']).rgb, blend(parseColor(vars['--diff-del-bg']), diffBg)],
    ];
    for (const [label, c1, c2] of pairs) {
      const r = ratio(c1, c2);
      assert.ok(r >= 4.5, `${themeName} ${label} contrast ${r.toFixed(2)}:1 < 4.5:1 WCAG AA`);
    }
  }
});

test('shouldShowKeyDisplayHint and hasConfigurableOptions classify shortcuts and pure assets accurately', () => {
  const { shouldShowKeyDisplayHint, hasConfigurableOptions } = mod;

  // Redundant casing differences stay hidden; meaningful expansions/reorders stay visible
  assert.equal(shouldShowKeyDisplayHint(''), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+c'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+Shift+c'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+Shift+C'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+C'), true);
  assert.equal(shouldShowKeyDisplayHint('D'), true);
  assert.equal(shouldShowKeyDisplayHint('Shift+Ctrl+a'), true);

  // Pure GLSL shader & font packages hide empty L1/L2 options button
  assert.equal(
    hasConfigurableOptions(
      { files: [{ kind: 'shader' }] },
      { category: 'shader' },
    ),
    false,
  );
  assert.equal(
    hasConfigurableOptions(
      { files: [{ kind: 'shader' }, { kind: 'doc' }] },
      undefined,
    ),
    false,
  );
  assert.equal(
    hasConfigurableOptions(
      { files: [{ kind: 'font' }] },
      { category: 'font' },
    ),
    false,
  );

  // Extensions, scriptOptsName, optionsSchema, inputBindings, and Lua scripts remain configurable
  assert.equal(hasConfigurableOptions({ extension: { protocol: 'ext-v1' }, files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ scriptOptsName: 'my_script', files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ optionsSchema: [{ key: 'k' }], files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ inputBindings: [{ key: 'a' }], files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ files: [{ kind: 'script' }] }, { category: 'script' }), true);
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

    // Mounting with a stale historical extEvent MUST NOT trigger a redundant silent reload
    const staleEvent = { kind: 'schema', windowId: 'win-1', pluginId: 'sample/ext', seq: 42 };
    render(h(ExtPanel, { instanceId: 'win-1', ext, mode: 'live', extEvent: staleEvent }), root);
    await flushEffects();
    assert.equal(schemaCalls, 1, 'Stale historical extEvent on mount must not trigger a second schema fetch');

    // Now simulate a NEW SSE ext.schema event arriving while mount fetch #1 is still in flight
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

    // Resolve superseded mount fetch #1 first, then silent reload #2
    pendingResolvers[0]({ ok: true, status: 200, json: async () => schemaPayload });
    await flushEffects();
    pendingResolvers[1]({ ok: true, status: 200, json: async () => schemaPayload });
    await flushEffects();

    assert.ok(root.textContent.includes('Sample Ext'), 'Expected loaded schema heading to render');
    assert.equal(root.textContent.includes('ext.loading'), false, 'ExtPanel must not remain deadlocked in loading state');
    assert.equal(root.textContent.includes('Loading Sample Ext'), false, 'ExtPanel must not remain deadlocked in loading state');
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});
