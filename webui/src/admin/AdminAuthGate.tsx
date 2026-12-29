import { Component, type ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import {
  getLocale,
  hasStoredLocale,
  LocaleSwitcher,
  type MessageKey,
  onLocaleChange,
  setLocale,
  translate,
  useI18n,
} from '../i18n';
import { setThemePersistHandler, setThemePref } from '../shared/theme';
import type { PublicInstance } from '../shared/types';
import {
  type AdminUiPrefs,
  adminGet,
  adminPost,
  bootstrapAdminSession,
  getAdminCsrf,
  saveAdminUiPrefs,
  setAdminUnauthorizedHandler,
} from './api';
import type { CompanionStatus } from './CompanionPanel';
import type { PreviewStatus } from './MpvConfPanel';
import type { EnvInfo } from './SettingsPanel';
import type { StoreProgress } from './StorePanel';
import { setOnboardingDone, setUiMode, setUiPrefsPersistHandler } from './uiMode';

export type ExtPanelModule = typeof import('./ExtPanel');
export type DoctorPanelModule = typeof import('./DoctorPanel');
export type MpvConfPanelModule = typeof import('./MpvConfPanel');
export type InputConfPanelModule = typeof import('./InputConfPanel');
export type StorePanelModule = typeof import('./StorePanel');
export type SettingsPanelModule = typeof import('./SettingsPanel');

export interface BridgeStatus {
  installed: boolean;
  upToDate: boolean;
  scriptPath?: string;
  confPath?: string;
  mpvhubBin?: string;
  openKey?: string;
}

export interface AdminStatus {
  mpvConfigDir: string;
  appVersion?: string;
  locale?: string;
  uiPrefs?: AdminUiPrefs;
  embeddedWebUI: boolean;
  env?: EnvInfo;
  capabilities?: { version?: string; optionCount?: number } | null;
  bridge?: BridgeStatus;
  instances: PublicInstance[];
  companion: CompanionStatus;
}

export interface ExtEventState {
  kind: 'state' | 'schema';
  windowId: string;
  pluginId: string;
  revision?: number;
  patch?: Record<string, unknown>;
  seq: number;
}

export type NavKey =
  'overview' | 'doctor' | 'mpvconf' | 'shortcuts' | 'companion' | 'store' | 'settings' | `ext:${string}`;
export type LazyPanelKey = 'ext' | 'doctor' | 'mpvconf' | 'shortcuts' | 'store' | 'settings';
export type AuthState = 'loading' | 'ready' | 'unauth';

export interface PanelErrorBoundaryProps {
  resetKey: string;
  retryLabel: string;
  formatError: (msg: string) => string;
  children: ComponentChildren;
}

export class PanelErrorBoundary extends Component<
  PanelErrorBoundaryProps,
  { error: string | null; retryCount: number }
> {
  state: { error: string | null; retryCount: number } = { error: null, retryCount: 0 };

  static getDerivedStateFromError(err: unknown) {
    return { error: err instanceof Error ? err.message : String(err || 'render_error') };
  }

  componentDidUpdate(prevProps: PanelErrorBoundaryProps) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error !== null) {
      this.setState({ error: null });
    }
  }

  render() {
    if (this.state.error) {
      return (
        <div class="card banner err row between" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
          <span>{this.props.formatError(this.state.error)}</span>
          <button
            type="button"
            onClick={() => this.setState((s) => ({ error: null, retryCount: s.retryCount + 1 }))}
          >
            {this.props.retryLabel}
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}

export function AdminAuthGate({ shutdownDone, authState }: { shutdownDone: boolean; authState: AuthState }) {
  const { t } = useI18n();

  if (shutdownDone) {
    return (
      <div style={{ maxWidth: '520px', margin: '90px auto', padding: '0 16px' }}>
        <div class="card stack">
          <div class="row between">
            <h2 style={{ margin: 0 }}>{t('admin.stoppedTitle')}</h2>
            <LocaleSwitcher compact />
          </div>
          <p class="muted" style={{ margin: 0 }}>
            {t('admin.stoppedBody')}
          </p>
        </div>
      </div>
    );
  }

  if (authState === 'loading') {
    return (
      <div style={{ padding: '40px', textAlign: 'center' }} class="muted">
        {t('admin.connecting')}
      </div>
    );
  }

  const parts = t('admin.unauthBody', { cmd: '\u0000' }).split('\u0000');
  return (
    <div style={{ maxWidth: '520px', margin: '80px auto', padding: '0 16px' }}>
      <div class="card stack">
        <div class="row between">
          <h2 style={{ margin: 0 }}>{t('admin.unauthTitle')}</h2>
          <LocaleSwitcher compact />
        </div>
        <p class="muted" style={{ margin: 0 }}>
          {parts[0]}
          <code>mpvhub studio</code>
          {parts.slice(1).join('')}
        </p>
      </div>
    </div>
  );
}

export function LazyPanelFallback({
  error,
  loadingKey,
  onRetry,
}: {
  error?: string;
  loadingKey: MessageKey;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  if (error) {
    return (
      <div class="card banner err row between" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <span>{t('admin.panelLoadErr', { msg: error })}</span>
        <button type="button" onClick={onRetry}>
          {t('common.retry')}
        </button>
      </div>
    );
  }
  return (
    <div class="card muted" role="status" aria-live="polite">
      {t(loadingKey)}
    </div>
  );
}

export function ExtOfflineFallback({
  selectedExtId,
  onOpenOffline,
  onBackOverview,
}: {
  selectedExtId: string;
  onOpenOffline: (pkgId: string) => void;
  onBackOverview: () => void;
}) {
  const { t } = useI18n();
  return (
    <div class="card stack">
      <strong>{t('admin.extOfflineTitle')}</strong>
      <div class="small muted">{t('admin.extOfflineDesc')}</div>
      <div class="row">
        {selectedExtId && (
          <button type="button" class="primary" onClick={() => onOpenOffline(selectedExtId)}>
            {t('ext.modeOfflineBadge')}
          </button>
        )}
        <button type="button" onClick={onBackOverview}>
          {t('admin.backOverview')}
        </button>
      </div>
    </div>
  );
}

export function useLazyAdminPanels(activeNav: NavKey) {
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(null);
  const [DoctorPanelComp, setDoctorPanelComp] = useState<DoctorPanelModule['default'] | null>(null);
  const [MpvConfPanelComp, setMpvConfPanelComp] = useState<MpvConfPanelModule['default'] | null>(null);
  const [InputConfPanelComp, setInputConfPanelComp] = useState<InputConfPanelModule['default'] | null>(null);
  const [StorePanelComp, setStorePanelComp] = useState<StorePanelModule['default'] | null>(null);
  const [SettingsPanelComp, setSettingsPanelComp] = useState<SettingsPanelModule['default'] | null>(null);
  const [panelLoadErrors, setPanelLoadErrors] = useState<Partial<Record<LazyPanelKey, string>>>({});
  const [panelRetryNonce, setPanelRetryNonce] = useState<Partial<Record<LazyPanelKey, number>>>({});
  const inflightPanelsRef = useRef<Set<LazyPanelKey>>(new Set());
  const handledRetryRef = useRef<Partial<Record<LazyPanelKey, number>>>({});

  const retryLazyPanel = (key: LazyPanelKey) => {
    inflightPanelsRef.current.delete(key);
    setPanelLoadErrors((prev) => {
      if (!prev[key]) return prev;
      const next = { ...prev };
      delete next[key];
      return next;
    });
    setPanelRetryNonce((prev) => ({ ...prev, [key]: (prev[key] || 0) + 1 }));
  };

  useEffect(() => {
    const targetKey: LazyPanelKey | null = activeNav.startsWith('ext:')
      ? 'ext'
      : activeNav === 'doctor' ||
          activeNav === 'mpvconf' ||
          activeNav === 'shortcuts' ||
          activeNav === 'store' ||
          activeNav === 'settings'
        ? activeNav
        : null;
    if (!targetKey) return;
    handledRetryRef.current[targetKey] = panelRetryNonce[targetKey] ?? 0;
    const loadedMap: Record<LazyPanelKey, boolean> = {
      ext: Boolean(ExtPanelComp),
      doctor: Boolean(DoctorPanelComp),
      mpvconf: Boolean(MpvConfPanelComp),
      shortcuts: Boolean(InputConfPanelComp),
      store: Boolean(StorePanelComp),
      settings: Boolean(SettingsPanelComp),
    };
    if (loadedMap[targetKey] || panelLoadErrors[targetKey] || inflightPanelsRef.current.has(targetKey))
      return;

    inflightPanelsRef.current.add(targetKey);
    const loaders: Record<LazyPanelKey, () => Promise<void>> = {
      ext: () => import('./ExtPanel').then((mod) => setExtPanelComp(() => mod.default)),
      doctor: () => import('./DoctorPanel').then((mod) => setDoctorPanelComp(() => mod.default)),
      mpvconf: () => import('./MpvConfPanel').then((mod) => setMpvConfPanelComp(() => mod.default)),
      shortcuts: () => import('./InputConfPanel').then((mod) => setInputConfPanelComp(() => mod.default)),
      store: () => import('./StorePanel').then((mod) => setStorePanelComp(() => mod.default)),
      settings: () => import('./SettingsPanel').then((mod) => setSettingsPanelComp(() => mod.default)),
    };

    void loaders[targetKey]()
      .then(() => {
        inflightPanelsRef.current.delete(targetKey);
        setPanelLoadErrors((prev) => {
          if (!prev[targetKey]) return prev;
          const next = { ...prev };
          delete next[targetKey];
          return next;
        });
      })
      .catch((err) => {
        inflightPanelsRef.current.delete(targetKey);
        setPanelLoadErrors((prev) => ({
          ...prev,
          [targetKey]: err instanceof Error ? err.message : String(err || 'load_failed'),
        }));
      });
  }, [
    activeNav,
    ExtPanelComp,
    DoctorPanelComp,
    MpvConfPanelComp,
    InputConfPanelComp,
    StorePanelComp,
    SettingsPanelComp,
    panelLoadErrors,
    panelRetryNonce,
  ]);

  return {
    ExtPanelComp,
    DoctorPanelComp,
    MpvConfPanelComp,
    InputConfPanelComp,
    StorePanelComp,
    SettingsPanelComp,
    panelLoadErrors,
    retryLazyPanel,
  };
}

export function bindAdminSessionLifecycle(opts: {
  onCloseSSE: () => void;
  onConnectSSE: () => void;
  onAuthState: (state: AuthState) => void;
  onStatus: (status: AdminStatus) => void;
}): () => void {
  const touched = { uiMode: false, theme: false, onboardingDone: false };
  let pendingPrefs: Partial<AdminUiPrefs> = {};
  let prefsFlushQueued = false;

  const queueUiPrefsSave = (patch: Partial<AdminUiPrefs>) => {
    if (!getAdminCsrf()) return;
    pendingPrefs = { ...pendingPrefs, ...patch };
    if (prefsFlushQueued) return;
    prefsFlushQueued = true;
    queueMicrotask(() => {
      prefsFlushQueued = false;
      const body = pendingPrefs;
      pendingPrefs = {};
      if (Object.keys(body).length === 0 || !getAdminCsrf()) return;
      void saveAdminUiPrefs(body).catch(() => {
        /* ignore */
      });
    });
  };

  const hydratePrefs = (prefs?: AdminUiPrefs | null) => {
    if (!prefs || typeof prefs !== 'object') return;
    if (!touched.uiMode && (prefs.uiMode === 'simple' || prefs.uiMode === 'pro'))
      setUiMode(prefs.uiMode, { silent: true });
    if (!touched.theme && (prefs.theme === 'auto' || prefs.theme === 'light' || prefs.theme === 'dark'))
      setThemePref(prefs.theme, { silent: true });
    if (!touched.onboardingDone && prefs.onboardingDone === true) setOnboardingDone(true, { silent: true });
  };

  setThemePersistHandler((theme) => {
    touched.theme = true;
    queueUiPrefsSave({ theme });
  });
  setUiPrefsPersistHandler((patch) => {
    if (patch.uiMode !== undefined) touched.uiMode = true;
    if (patch.onboardingDone !== undefined) touched.onboardingDone = true;
    queueUiPrefsSave(patch);
  });

  window.addEventListener('pagehide', opts.onCloseSSE);
  setAdminUnauthorizedHandler(() => {
    opts.onCloseSSE();
    opts.onAuthState('unauth');
  });

  void (async () => {
    const res = await bootstrapAdminSession();
    if (!res.ok) {
      opts.onAuthState('unauth');
      return;
    }
    hydratePrefs(res.uiPrefs);
    opts.onAuthState('ready');
    try {
      const st = await adminGet<AdminStatus>('/api/admin/status');
      opts.onStatus(st);
      hydratePrefs(st.uiPrefs);
      const curLoc = getLocale();
      if (st.locale && !hasStoredLocale()) void setLocale(st.locale, { silent: true });
      else if (curLoc && st.locale !== curLoc)
        void adminPost('/api/admin/locale', { locale: curLoc }).catch(() => {
          /* ignore */
        });
    } catch {
      /* SSE snapshot will hydrate */
    }
    opts.onConnectSSE();
  })();

  const unsubLocale = onLocaleChange((code) => {
    void adminPost('/api/admin/locale', { locale: code }).catch(() => {
      /* ignore */
    });
  });

  return () => {
    unsubLocale();
    setThemePersistHandler(null);
    setUiPrefsPersistHandler(null);
    setAdminUnauthorizedHandler(null);
    window.removeEventListener('pagehide', opts.onCloseSSE);
    opts.onCloseSSE();
  };
}

export interface AdminSSEHandlers {
  isShutdown: () => boolean;
  onSnapshot: (status: AdminStatus) => void;
  onInstancesChanged: (instances: PublicInstance[]) => void;
  onCompanionStatus: (companion: CompanionStatus) => void;
  onTelemetry: (telemetry: PreviewStatus) => void;
  onStoreProgress: (progress: StoreProgress) => void;
  onStoreChanged: () => void;
  onInputConfUpdated: () => void;
  onExtEvent: (ev: Omit<ExtEventState, 'seq'>) => void;
  onSettingsChanged: (patch: {
    env?: EnvInfo;
    capabilities?: { version?: string; optionCount?: number } | null;
    bridge?: BridgeStatus;
    mpvConfigDir?: string;
  }) => void;
  onServerShutdown: () => void;
  onBanner: (msg: string) => void;
}

function onJsonEvent<T>(es: EventSource, event: string, handler: (payload: T) => void) {
  es.addEventListener(event, (ev) => {
    try {
      const parsed = JSON.parse((ev as MessageEvent).data) as { payload?: T };
      if (parsed.payload !== undefined) handler(parsed.payload);
    } catch {
      /* ignore */
    }
  });
}

export function createAdminEventSource(handlers: AdminSSEHandlers): EventSource {
  let failCount = 0;
  handlers.onBanner('');
  const es = new EventSource('/api/events');

  onJsonEvent<AdminStatus>(es, 'snapshot', (payload) => {
    failCount = 0;
    handlers.onBanner('');
    handlers.onSnapshot(payload);
  });
  onJsonEvent<{ instances?: PublicInstance[] }>(es, 'instances.changed', (p) =>
    handlers.onInstancesChanged(p.instances || []),
  );
  onJsonEvent<CompanionStatus>(es, 'companion.status', handlers.onCompanionStatus);
  onJsonEvent<PreviewStatus>(es, 'telemetry', handlers.onTelemetry);
  onJsonEvent<StoreProgress>(es, 'store.progress', handlers.onStoreProgress);
  es.addEventListener('store.changed', handlers.onStoreChanged);
  es.addEventListener('inputconf.updated', handlers.onInputConfUpdated);
  onJsonEvent<{ windowId?: string; pluginId?: string; revision?: number; patch?: Record<string, unknown> }>(
    es,
    'ext.state',
    (p) => {
      if (p.windowId && p.pluginId) {
        handlers.onExtEvent({
          kind: 'state',
          windowId: p.windowId,
          pluginId: p.pluginId,
          revision: typeof p.revision === 'number' ? p.revision : undefined,
          patch: p.patch && typeof p.patch === 'object' ? p.patch : undefined,
        });
      }
    },
  );
  onJsonEvent<{ windowId?: string; pluginId?: string }>(es, 'ext.schema', (p) => {
    if (p.windowId && p.pluginId)
      handlers.onExtEvent({ kind: 'schema', windowId: p.windowId, pluginId: p.pluginId });
  });
  onJsonEvent<{
    env?: EnvInfo;
    capabilities?: { version?: string; optionCount?: number } | null;
    bridge?: BridgeStatus;
    mpvConfigDir?: string;
  }>(es, 'settings.changed', handlers.onSettingsChanged);
  es.addEventListener('server.shutdown', () => {
    es.close();
    handlers.onBanner('');
    handlers.onServerShutdown();
  });
  es.onerror = () => {
    if (handlers.isShutdown()) return;
    failCount += 1;
    if (failCount >= 3) {
      es.close();
      handlers.onBanner(translate('admin.sseDisconnected'));
    }
  };
  return es;
}
