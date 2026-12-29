import { useEffect, useState } from 'preact/hooks';
import { useI18n } from '../i18n';

export type UiMode = 'simple' | 'pro';

const MODE_KEY = 'mpvhub_ui_mode';
const ONBOARD_KEY = 'mpvhub_onboarded_v1';

function readStoredMode(): UiMode {
  try {
    const v = window.localStorage.getItem(MODE_KEY);
    if (v === 'simple' || v === 'pro') return v;
  } catch {
    /* ignore */
  }
  return 'simple';
}

function readOnboardDone(): boolean {
  try {
    return window.localStorage.getItem(ONBOARD_KEY) === '1';
  } catch {
    return false;
  }
}

let currentMode: UiMode = readStoredMode();
let onboardDone: boolean = readOnboardDone();
const listeners = new Set<() => void>();
let persistHandler: ((patch: { uiMode?: UiMode; onboardingDone?: boolean }) => void) | null = null;

function notify() {
  for (const fn of listeners) fn();
}

export function setUiPrefsPersistHandler(
  fn: ((patch: { uiMode?: UiMode; onboardingDone?: boolean }) => void) | null,
): void {
  persistHandler = fn;
}

export function setUiMode(mode: UiMode, opts?: { silent?: boolean }): void {
  currentMode = mode;
  try {
    window.localStorage.setItem(MODE_KEY, mode);
  } catch {
    /* ignore */
  }
  notify();
  if (!opts?.silent && persistHandler) {
    persistHandler({ uiMode: mode });
  }
}

export function setOnboardingDone(done: boolean, opts?: { silent?: boolean }): void {
  onboardDone = done;
  try {
    if (done) window.localStorage.setItem(ONBOARD_KEY, '1');
    else window.localStorage.removeItem(ONBOARD_KEY);
  } catch {
    /* ignore */
  }
  notify();
  if (!opts?.silent && persistHandler) {
    persistHandler({ onboardingDone: done });
  }
}

export function useUiMode() {
  const [, setTick] = useState(0);
  useEffect(() => {
    const cb = () => setTick((n) => n + 1);
    listeners.add(cb);
    return () => {
      listeners.delete(cb);
    };
  }, []);
  return {
    mode: currentMode,
    isSimple: currentMode === 'simple',
    isPro: currentMode === 'pro',
    onboardingDone: onboardDone,
    setUiMode,
    setOnboardingDone,
  };
}

export function UiModeSwitcher() {
  const { mode, setUiMode: change } = useUiMode();
  const { t } = useI18n();
  return (
    <fieldset class="seg-group full" aria-label={t('mode.label')}>
      <button
        type="button"
        aria-pressed={mode === 'simple' ? 'true' : 'false'}
        class={`seg-btn ${mode === 'simple' ? 'active' : ''}`}
        onClick={() => change('simple')}
      >
        {t('mode.simple')}
      </button>
      <button
        type="button"
        aria-pressed={mode === 'pro' ? 'true' : 'false'}
        class={`seg-btn ${mode === 'pro' ? 'active' : ''}`}
        onClick={() => change('pro')}
      >
        {t('mode.pro')}
      </button>
    </fieldset>
  );
}
