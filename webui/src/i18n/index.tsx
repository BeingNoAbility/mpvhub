import { useEffect, useState } from 'preact/hooks';
import en from './locales/en';
import zhCN from './locales/zh-CN';
import type { OptionChoice } from '../shared/types';
import type {
  AdminMessageCatalog,
  AdminMessageKey,
  LocaleMeta,
  MessageCatalog,
  MessageKey,
  PartialMessageCatalog,
  SharedMessageCatalog,
  SharedMessageKey,
  TemplateVars,
} from './types';

export type {
  AdminMessageCatalog,
  AdminMessageKey,
  LocaleMeta,
  MessageCatalog,
  MessageKey,
  PartialMessageCatalog,
  SharedMessageCatalog,
  SharedMessageKey,
  TemplateVars,
};

const STORAGE_KEY = 'mpvhub_locale';

/**
 * Modular locale registry.
 * Adding a new language (e.g. Japanese, Korean, German) only requires:
 *   1. Creating `webui/src/i18n/locales/<bcp47>.ts` typed as `MessageCatalog`
 *   2. Appending one entry here (supports lazy `() => import('./locales/ja').then(m => m.default)`!)
 */
export const LOCALES: LocaleMeta[] = [
  { code: 'zh-CN', nativeLabel: '简体中文', load: () => zhCN },
  { code: 'en', nativeLabel: 'English', load: () => en },
];

const loadedCatalogs: Record<string, PartialMessageCatalog> = {
  en: { ...en },
  'zh-CN': { ...zhCN },
};

const extraCatalogs: Record<string, PartialMessageCatalog> = {};

export function isZhLocale(locale: string | null | undefined): boolean {
  if (!locale) return false;
  return locale.trim().toLowerCase().startsWith('zh');
}

export function matchSupportedLocale(raw: string | null | undefined): string | null {
  if (!raw) return null;
  const norm = raw.trim().toLowerCase().replace(/_/g, '-');
  const exact = LOCALES.find((l) => l.code.toLowerCase() === norm);
  if (exact) return exact.code;
  const base = norm.split('-')[0];
  const prefix = LOCALES.find((l) => l.code.toLowerCase().split('-')[0] === base);
  if (prefix) return prefix.code;
  if (norm.startsWith('zh')) return 'zh-CN';
  return null;
}

function detectInitialLocale(): string {
  try {
    const saved = matchSupportedLocale(window.localStorage.getItem(STORAGE_KEY));
    if (saved) return saved;
  } catch { /* ignore storage restrictions */ }
  if (typeof navigator !== 'undefined') {
    const langs = Array.isArray(navigator.languages) && navigator.languages.length > 0
      ? navigator.languages
      : (navigator.language ? [navigator.language] : []);
    for (const lang of langs) {
      const matched = matchSupportedLocale(lang);
      if (matched) return matched;
    }
  }
  return 'en';
}

function syncDocLang(code: string) {
  if (typeof document !== 'undefined' && document.documentElement) {
    document.documentElement.lang = code;
  }
}

let currentLocale = detectInitialLocale();
syncDocLang(currentLocale);
const listeners = new Set<() => void>();
const localeChangeHooks = new Set<(code: string) => void>();

export function onLocaleChange(cb: (code: string) => void): () => void {
  localeChangeHooks.add(cb);
  return () => {
    localeChangeHooks.delete(cb);
  };
}

export function registerLocale(meta: LocaleMeta): void {
  if (!LOCALES.some((l) => l.code === meta.code)) {
    LOCALES.push(meta);
    listeners.forEach((fn) => fn());
  }
}

export function registerLocaleMessages(code: string, messages: PartialMessageCatalog): void {
  extraCatalogs[code] = { ...(extraCatalogs[code] || {}), ...messages };
  if (loadedCatalogs[code]) {
    loadedCatalogs[code] = { ...loadedCatalogs[code], ...messages };
  }
  listeners.forEach((fn) => fn());
}

export function hasStoredLocale(): boolean {
  try {
    return matchSupportedLocale(window.localStorage.getItem(STORAGE_KEY)) !== null;
  } catch {
    return false;
  }
}

export async function setLocale(code: string, opts?: { silent?: boolean; persistLocalStorage?: boolean }): Promise<void> {
  const matched = matchSupportedLocale(code) || 'en';
  if (!loadedCatalogs[matched]) {
    const meta = LOCALES.find((l) => l.code === matched);
    if (meta) {
      const base = await meta.load();
      loadedCatalogs[matched] = { ...base, ...(extraCatalogs[matched] || {}) };
    }
  }
  currentLocale = matched;
  syncDocLang(matched);
  if (opts?.persistLocalStorage !== false) {
    try {
      window.localStorage.setItem(STORAGE_KEY, matched);
    } catch { /* ignore */ }
  }
  listeners.forEach((fn) => fn());
  if (!opts?.silent) {
    localeChangeHooks.forEach((fn) => fn(matched));
  }
}

// Automatically hydrate any future lazy-loaded locale persisted across page reloads.
if (!loadedCatalogs[currentLocale]) {
  void setLocale(currentLocale);
}

export function getLocale(): string {
  return currentLocale;
}

export function translate(key: MessageKey, vars?: TemplateVars, locale = currentLocale): string {
  const matched = loadedCatalogs[locale] ? locale : (matchSupportedLocale(locale) || 'en');
  const cat = loadedCatalogs[matched] || loadedCatalogs.en;
  let tpl = cat?.[key] ?? loadedCatalogs.en?.[key] ?? key;
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      tpl = tpl.replaceAll(`{${k}}`, String(v));
    }
  }
  return tpl;
}

/**
 * Picks localized field from an mpv-pkg `l10n` map honoring the active UI locale:
 * - For English ('en' / 'en-*'), returns the canonical English root value directly.
 * - For other locales (e.g. 'zh-CN', 'zh-TW', 'zh-Hans', 'ja'), tries exact BCP-47 match,
 *   case-insensitive exact match, base language prefix, then zh-CN fallback for any zh* tag.
 */
export function pickLocalizedField<T extends object, K extends keyof T>(
  enFallback: string,
  l10nMap: Record<string, T> | undefined,
  field: K,
  locale = currentLocale,
): string {
  if (!l10nMap) return enFallback;
  const raw = (locale || '').trim();
  const norm = raw.toLowerCase().replace(/_/g, '-');
  if (!norm || norm === 'en' || norm.startsWith('en-')) return enFallback;
  const exact = l10nMap[raw]?.[field];
  if (typeof exact === 'string' && exact) return exact;
  for (const [k, entry] of Object.entries(l10nMap)) {
    if (k.trim().toLowerCase().replace(/_/g, '-') === norm) {
      const val = entry?.[field];
      if (typeof val === 'string' && val) return val;
    }
  }
  const base = norm.split('-')[0];
  if (base) {
    const byBase = l10nMap[base]?.[field];
    if (typeof byBase === 'string' && byBase) return byBase;
    for (const [k, entry] of Object.entries(l10nMap)) {
      if (k.trim().toLowerCase() === base) {
        const val = entry?.[field];
        if (typeof val === 'string' && val) return val;
      }
    }
  }
  if (isZhLocale(norm)) {
    const zhCNVal = l10nMap['zh-CN']?.[field];
    if (typeof zhCNVal === 'string' && zhCNVal) return zhCNVal;
    for (const [k, entry] of Object.entries(l10nMap)) {
      if (isZhLocale(k)) {
        const val = entry?.[field];
        if (typeof val === 'string' && val) return val;
      }
    }
  }
  if (base) {
    for (const [k, entry] of Object.entries(l10nMap)) {
      if (k.trim().toLowerCase().replace(/_/g, '-').split('-')[0] === base) {
        const val = entry?.[field];
        if (typeof val === 'string' && val) return val;
      }
    }
  }
  return enFallback;
}

export function pickOptionChoiceLabel(opt: OptionChoice, locale = currentLocale): string {
  return pickLocalizedField(opt.label || String(opt.value), opt.l10n, 'label', locale);
}

export function useI18n() {
  const [locale, setLocState] = useState(currentLocale);
  useEffect(() => {
    const cb = () => setLocState(currentLocale);
    listeners.add(cb);
    return () => {
      listeners.delete(cb);
    };
  }, []);
  return {
    locale,
    locales: LOCALES,
    setLocale,
    t: (key: MessageKey, vars?: TemplateVars) => translate(key, vars, locale),
    pickL10n: <T extends object, K extends keyof T>(
      enFallback: string,
      l10nMap: Record<string, T> | undefined,
      field: K,
    ) => pickLocalizedField(enFallback, l10nMap, field, locale),
  };
}

export function LocaleSwitcher({ compact = false }: { compact?: boolean }) {
  const { locale, locales, setLocale: change, t } = useI18n();
  return (
    <select
      aria-label={t('common.language')}
      value={locale}
      onChange={(e) => void change((e.target as HTMLSelectElement).value)}
      style={compact ? { padding: '4px 8px', fontSize: '12px', width: 'auto' } : { width: '100%' }}
    >
      {locales.map((l) => (
        <option key={l.code} value={l.code}>
          {l.nativeLabel}
        </option>
      ))}
    </select>
  );
}
