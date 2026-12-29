import { useEffect, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { IconAutoTheme, IconMoon, IconSun } from './Icons';

export type ThemePref = 'auto' | 'light' | 'dark';

const THEME_KEY = 'mpvhub_theme_v1';

function readStoredTheme(): ThemePref {
  try {
    const v = window.localStorage.getItem(THEME_KEY);
    if (v === 'auto' || v === 'light' || v === 'dark') return v;
  } catch {
    /* ignore */
  }
  return 'auto';
}

function resolveEffectiveTheme(pref: ThemePref): 'light' | 'dark' {
  if (pref === 'light' || pref === 'dark') return pref;
  if (typeof window !== 'undefined' && window.matchMedia) {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  return 'light';
}

function applyThemeToDom(pref: ThemePref) {
  if (typeof document === 'undefined' || !document.documentElement) return;
  const resolved = resolveEffectiveTheme(pref);
  document.documentElement.setAttribute('data-theme', resolved);
  document.documentElement.style.colorScheme = resolved;
}

let currentTheme: ThemePref = readStoredTheme();
applyThemeToDom(currentTheme);

const listeners = new Set<() => void>();
let persistHandler: ((pref: ThemePref) => void) | null = null;

function notify() {
  for (const fn of listeners) fn();
}

export function hasStoredThemePref(): boolean {
  try {
    const v = window.localStorage.getItem(THEME_KEY);
    return v === 'auto' || v === 'light' || v === 'dark';
  } catch {
    return false;
  }
}

export function setThemePersistHandler(fn: ((pref: ThemePref) => void) | null): void {
  persistHandler = fn;
}

if (typeof window !== 'undefined' && window.matchMedia) {
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const onMediaChange = () => {
    if (currentTheme === 'auto') {
      applyThemeToDom('auto');
      notify();
    }
  };
  if (mq.addEventListener) mq.addEventListener('change', onMediaChange);
  else if (mq.addListener) mq.addListener(onMediaChange);
}

export function setThemePref(
  pref: ThemePref,
  opts?: { silent?: boolean; persistLocalStorage?: boolean },
): void {
  currentTheme = pref;
  applyThemeToDom(pref);
  if (opts?.persistLocalStorage !== false) {
    try {
      window.localStorage.setItem(THEME_KEY, pref);
    } catch {
      /* ignore */
    }
  }
  notify();
  if (!opts?.silent && persistHandler) {
    persistHandler(pref);
  }
}

export function cycleThemePref(): void {
  const order: readonly ThemePref[] = ['auto', 'light', 'dark'];
  const idx = order.indexOf(currentTheme);
  setThemePref(order[(idx + 1) % order.length] ?? 'auto');
}

export function useTheme() {
  const [, setTick] = useState(0);
  useEffect(() => {
    const cb = () => setTick((n) => n + 1);
    listeners.add(cb);
    return () => {
      listeners.delete(cb);
    };
  }, []);
  return {
    pref: currentTheme,
    resolved: resolveEffectiveTheme(currentTheme),
    setThemePref,
    cycleThemePref,
  };
}

export function ThemeSwitcher({ compact = false }: { compact?: boolean }) {
  const { pref, setThemePref: change, cycleThemePref: cycle } = useTheme();
  const { t } = useI18n();

  if (compact) {
    const label = pref === 'light' ? t('theme.light') : pref === 'dark' ? t('theme.dark') : t('theme.auto');
    const shortLabel =
      pref === 'light'
        ? t('theme.lightShort')
        : pref === 'dark'
          ? t('theme.darkShort')
          : t('theme.autoShort');
    return (
      <button
        type="button"
        class="ghost small"
        title={t('theme.switchTip')}
        aria-label={`${shortLabel} — ${t('theme.label')}: ${label}`}
        onClick={cycle}
        style={{ padding: '5px 8px', whiteSpace: 'nowrap' }}
      >
        {pref === 'light' ? (
          <IconSun size={14} />
        ) : pref === 'dark' ? (
          <IconMoon size={14} />
        ) : (
          <IconAutoTheme size={14} />
        )}
        <span>{shortLabel}</span>
      </button>
    );
  }

  return (
    <fieldset class="seg-group full" aria-label={t('theme.label')}>
      <button
        type="button"
        aria-pressed={pref === 'auto' ? 'true' : 'false'}
        class={`seg-btn ${pref === 'auto' ? 'active' : ''}`}
        title={t('theme.auto')}
        onClick={() => change('auto')}
      >
        <IconAutoTheme size={13} />
        <span>{t('theme.autoShort')}</span>
      </button>
      <button
        type="button"
        aria-pressed={pref === 'light' ? 'true' : 'false'}
        class={`seg-btn ${pref === 'light' ? 'active' : ''}`}
        title={t('theme.light')}
        onClick={() => change('light')}
      >
        <IconSun size={13} />
        <span>{t('theme.lightShort')}</span>
      </button>
      <button
        type="button"
        aria-pressed={pref === 'dark' ? 'true' : 'false'}
        class={`seg-btn ${pref === 'dark' ? 'active' : ''}`}
        title={t('theme.dark')}
        onClick={() => change('dark')}
      >
        <IconMoon size={13} />
        <span>{t('theme.darkShort')}</span>
      </button>
    </fieldset>
  );
}
