import { useEffect, useState } from 'preact/hooks';
import { useI18n } from '../i18n';

export type UiMode = 'simple' | 'pro';

const MODE_KEY = 'mpvhub_ui_mode';
const ONBOARD_KEY = 'mpvhub_onboarded_v1';

function readStoredMode(): UiMode {
  try {
    const v = window.localStorage.getItem(MODE_KEY);
    if (v === 'simple' || v === 'pro') return v;
  } catch { /* ignore */ }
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

function notify() {
  listeners.forEach((fn) => fn());
}

export function setUiMode(mode: UiMode): void {
  currentMode = mode;
  try {
    window.localStorage.setItem(MODE_KEY, mode);
  } catch { /* ignore */ }
  notify();
}

export function setOnboardingDone(done: boolean): void {
  onboardDone = done;
  try {
    if (done) window.localStorage.setItem(ONBOARD_KEY, '1');
    else window.localStorage.removeItem(ONBOARD_KEY);
  } catch { /* ignore */ }
  notify();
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
    <div class="seg-group full" role="group" aria-label={t('mode.label')}>
      <button
        type="button"
        class={`seg-btn ${mode === 'simple' ? 'active' : ''}`}
        onClick={() => change('simple')}
      >
        {t('mode.simple')}
      </button>
      <button
        type="button"
        class={`seg-btn ${mode === 'pro' ? 'active' : ''}`}
        onClick={() => change('pro')}
      >
        {t('mode.pro')}
      </button>
    </div>
  );
}
