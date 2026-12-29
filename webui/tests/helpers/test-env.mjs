import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import * as esbuild from 'esbuild';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
export const webuiDir = path.resolve(__dirname, '..', '..');

// Minimal synchronous DOM implementation for mounting real Preact components without extra npm deps.
export class MockNode {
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
    return idx >= 0 && idx + 1 < this.parentNode.childNodes.length
      ? this.parentNode.childNodes[idx + 1]
      : null;
  }
}

export class MockText extends MockNode {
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

export class MockElement extends MockNode {
  constructor(tagName) {
    super(1);
    this.tagName = String(tagName).toUpperCase();
    this.localName = String(tagName).toLowerCase();
    this.attributes = Object.create(null);
    this.dataset = Object.create(null);
    this.style = Object.create(null);
    this.onclick = null;
    this.onkeydown = null;
    this.oninput = null;
    this.onchange = null;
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
    findElements(
      this,
      (el) => wantButtons && el.localName === 'button' && el.getAttribute('disabled') === null,
      out,
    );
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
    return Object.hasOwn(this.attributes, key) ? this.attributes[key] : null;
  }
  removeAttribute(name) {
    delete this.attributes[String(name).toLowerCase()];
  }
  appendChild(child) {
    return this.insertBefore(child, null);
  }
  insertBefore(child, before) {
    if (child.parentNode) child.parentNode.removeChild(child);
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
    this.dispatchEvent({
      type: 'click',
      stopPropagation() {},
      preventDefault() {},
      target: this,
      currentTarget: this,
    });
  }
  get textContent() {
    return this.childNodes.map((c) => c.textContent).join('');
  }
  set textContent(v) {
    this.childNodes = [];
    if (v !== '' && v != null) this.appendChild(new MockText(v));
  }
}

export function findElements(root, pred, out = []) {
  for (const child of root.childNodes || []) {
    if (child.nodeType === 1) {
      if (pred(child)) out.push(child);
      findElements(child, pred, out);
    }
  }
  return out;
}

export function walkFiles(dir, extRe) {
  const out = [];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) out.push(...walkFiles(full, extRe));
    else if (extRe.test(ent.name)) out.push(full);
  }
  return out;
}

export function installMockDom() {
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
  const winEvents = new Map();
  const mockWin = {
    document: mockDoc,
    location: { hash: '', pathname: '/', search: '' },
    history: { replaceState() {} },
    setTimeout: globalThis.setTimeout.bind(globalThis),
    clearTimeout: globalThis.clearTimeout.bind(globalThis),
    addEventListener(type, fn) {
      const key = String(type).toLowerCase();
      if (!winEvents.has(key)) winEvents.set(key, new Set());
      winEvents.get(key).add(fn);
    },
    removeEventListener(type, fn) {
      const key = String(type).toLowerCase();
      winEvents.get(key)?.delete(fn);
    },
    dispatchEvent(ev) {
      const key = String(ev.type).toLowerCase();
      const handlers = winEvents.get(key);
      if (handlers) {
        for (const fn of [...handlers]) fn.call(mockWin, ev);
      }
      return true;
    },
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

export function flushEffects() {
  return new Promise((resolve) => setTimeout(resolve, 15));
}

const HARNESS_ENTRY = `
  export { h, render, options } from 'preact';
  export {
    pickExtDisplayName,
    pickShaderPackageName,
    formatUnixTs,
    eventToMpvKey,
    normalizeKeyToken,
    formatMpvKeyDisplay,
    shouldShowKeyDisplayHint,
    getMpvKeyWarning,
    MPV_QUICK_PICK_KEYS,
  } from './src/shared/types.ts';
  export {
    isZhLocale,
    matchSupportedLocale,
    pickLocalizedField,
    registerLocaleMessages,
    setLocale,
  } from './src/i18n/index.tsx';
  export { setUiMode } from './src/admin/uiMode.tsx';
  export { RichTextView, hasMaskedRichText } from './src/shared/RichTextView.tsx';
  export { ModalDialog } from './src/shared/Controls.tsx';
  export { adminPost, setAdminCsrf, getAdminCsrf } from './src/admin/api.ts';
  export { compPost, clearCompanionCsrf } from './src/companion/api.ts';
  export { default as ExtPanel } from './src/admin/ExtPanel.tsx';
  export { default as DoctorPanel } from './src/admin/DoctorPanel.tsx';
  export { default as SettingsPanel } from './src/admin/SettingsPanel.tsx';
  export { default as InputConfPanel } from './src/admin/InputConfPanel.tsx';
  export { KeyRecorderControl } from './src/admin/inputconf/KeyRecorderControl.tsx';
  export {
    UserAndPluginBindings,
    formatBindingComment,
  } from './src/admin/inputconf/UserAndPluginBindings.tsx';
  export { HighRiskConfirmModal } from './src/admin/inputconf/HighRiskConfirmModal.tsx';
  export { LiveBindingsInspector } from './src/admin/inputconf/LiveBindingsInspector.tsx';
  export { ConflictSummaryDisclosure } from './src/admin/inputconf/ConflictSummaryDisclosure.tsx';
  export { InputConfModals } from './src/admin/inputconf/InputConfModals.tsx';
  export { isDefaultOnlyOverride, resolvePresetState } from './src/admin/inputconf/inputConfHelpers.ts';
  export {
    LanguagePresetCard,
    FALLBACK_LANGUAGE_PRESETS,
    formatWrappableLangList,
    matchLanguagePreset,
    normalizeLangList,
  } from './src/admin/mpvconf/LanguagePresetCard.tsx';
  export { PreviewTelemetryBar } from './src/admin/mpvconf/PreviewTelemetryBar.tsx';
  export { CompanionHeader } from './src/companion/CompanionHeader.tsx';
  export { hasConfigurableOptions } from './src/admin/StorePanel.tsx';
  export { OptionCardGrid } from './src/admin/mpvconf/OptionCardGrid.tsx';
  export { StoreCatalogTab } from './src/admin/store/StoreCatalogTab.tsx';
  export { StoreInstalledTab } from './src/admin/store/StoreInstalledTab.tsx';
  export {
    compareSemVer,
    isMpvTooOldForPackage,
    isNewerSemVer,
    hasInstallableArtifact,
    cleanBindingLabel,
    buildOptDraft,
    buildKbDraft,
    collectScriptOptsDelta,
    collectKeybindingOverrides,
    isSameExtensionConf,
  } from './src/admin/store/storeHelpers.ts';
  export {
    cleanDraftOptions,
    computeDraftDelta,
    formatChoiceLabel,
    resolveDetectedMpvVersion,
    resolveFallbackValue,
    updateDynamicDraftOption,
    collectRevertPreviewPatches,
    filterMpvCatalog,
    resolveOptionCardMeta,
  } from './src/admin/mpvconf/mpvConfHelpers.ts';
  export { default as en } from './src/i18n/locales/en.ts';
  export { default as zhCN } from './src/i18n/locales/zh-CN.ts';
  export { default as adminEn } from './src/i18n/locales/admin-en.ts';
  export { default as adminZhCN } from './src/i18n/locales/admin-zh-CN.ts';
`;

let cachedHarness = null;
let cachedTmpDir = '';

export async function loadWebuiHarness() {
  installMockDom();
  if (cachedHarness) return cachedHarness;
  cachedTmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mpvhub-webui-test-'));
  const bundlePath = path.join(cachedTmpDir, 'harness.mjs');
  await esbuild.build({
    stdin: { contents: HARNESS_ENTRY, resolveDir: webuiDir, loader: 'ts' },
    bundle: true,
    format: 'esm',
    platform: 'neutral',
    mainFields: ['module', 'main'],
    jsx: 'automatic',
    jsxImportSource: 'preact',
    outfile: bundlePath,
  });
  cachedHarness = await import(pathToFileURL(bundlePath).href);
  cachedHarness.options.debounceRendering = (fn) => fn();
  cachedHarness.options.requestAnimationFrame = (fn) => queueMicrotask(fn);
  return cachedHarness;
}

export function cleanupWebuiHarness() {
  if (cachedTmpDir) {
    fs.rmSync(cachedTmpDir, { recursive: true, force: true });
    cachedTmpDir = '';
    cachedHarness = null;
  }
}
