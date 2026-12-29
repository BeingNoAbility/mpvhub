import { Component, type ComponentChildren } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  adminGet,
  adminPost,
  bootstrapAdminSession,
  getAdminCsrf,
  saveAdminUiPrefs,
  setAdminUnauthorizedHandler,
  type AdminUiPrefs,
} from './api';
import { CompanionPanel, type CompanionStatus } from './CompanionPanel';
import type { PreviewStatus } from './MpvConfPanel';
import type { StoreProgress } from './StorePanel';
import type { EnvInfo } from './SettingsPanel';
import { pickExtDisplayName, type PublicInstance } from '../shared/types';
import {
  getLocale,
  hasStoredLocale,
  LocaleSwitcher,
  onLocaleChange,
  setLocale,
  translate,
  useI18n,
  type MessageKey,
} from '../i18n';
import { setOnboardingDone, setUiMode, setUiPrefsPersistHandler, UiModeSwitcher, useUiMode } from './uiMode';
import { setThemePersistHandler, setThemePref, ThemeSwitcher } from '../shared/theme';
import SetupWizard from './SetupWizard';
import {
  BrandMark,
  CategoryIcon,
  IconDoctor,
  IconHome,
  IconPhone,
  IconPower,
  IconPuzzle,
  IconSettings,
  IconSliders,
  IconSparkles,
  IconStore,
  IllustCinemaHome,
} from '../shared/Icons';

type ExtPanelModule = typeof import('./ExtPanel');
type DoctorPanelModule = typeof import('./DoctorPanel');
type MpvConfPanelModule = typeof import('./MpvConfPanel');
type StorePanelModule = typeof import('./StorePanel');
type SettingsPanelModule = typeof import('./SettingsPanel');

interface BridgeStatus {
  installed: boolean;
  upToDate: boolean;
  scriptPath?: string;
  confPath?: string;
  mpvhubBin?: string;
  openKey?: string;
}

interface AdminStatus {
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

type NavKey = 'overview' | 'doctor' | 'mpvconf' | 'companion' | 'store' | 'settings' | `ext:${string}`;
type LazyPanelKey = 'ext' | 'doctor' | 'mpvconf' | 'store' | 'settings';

interface PanelErrorBoundaryProps {
  resetKey: string;
  retryLabel: string;
  formatError: (msg: string) => string;
  children: ComponentChildren;
}

class PanelErrorBoundary extends Component<PanelErrorBoundaryProps, { error: string | null; retryCount: number }> {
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

export function App() {
  const { t, locale } = useI18n();
  const { isSimple, isPro, onboardingDone } = useUiMode();
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'unauth'>('loading');
  const [status, setStatus] = useState<AdminStatus | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('overview');
  const [selectedInstanceId, setSelectedInstanceId] = useState<string>('');
  const [sseBanner, setSseBanner] = useState<string>('');
  const [bridgeBindKey, setBridgeBindKey] = useState(true);
  const [bridgeBusy, setBridgeBusy] = useState(false);
  const [bridgeMsg, setBridgeMsg] = useState('');
  const [bridgeErr, setBridgeErr] = useState('');
  const [manualWizardOpen, setManualWizardOpen] = useState(false);
  const [shutdownDone, setShutdownDone] = useState(false);
  const [quitting, setQuitting] = useState(false);
  const [telemetry, setTelemetry] = useState<PreviewStatus | null>(null);
  const [storeProgress, setStoreProgress] = useState<StoreProgress | null>(null);
  const [storeVersion, setStoreVersion] = useState<number>(0);
  const [lastExtEvent, setLastExtEvent] = useState<{
    kind: 'state' | 'schema';
    windowId: string;
    pluginId: string;
    revision?: number;
    patch?: Record<string, unknown>;
    seq: number;
  } | null>(null);
  const extEvSeqRef = useRef(0);
  const [pendingFix, setPendingFix] = useState<{ options: Record<string, string>; reason: string } | null>(null);
  const [pendingStorePkg, setPendingStorePkg] = useState<{ pkgId: string; tab?: 'ext' | 'settings' | 'shortcuts'; seq: number } | null>(null);
  const [runningExtsExpanded, setRunningExtsExpanded] = useState(false);
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(null);
  const [DoctorPanelComp, setDoctorPanelComp] = useState<DoctorPanelModule['default'] | null>(null);
  const [MpvConfPanelComp, setMpvConfPanelComp] = useState<MpvConfPanelModule['default'] | null>(null);
  const [StorePanelComp, setStorePanelComp] = useState<StorePanelModule['default'] | null>(null);
  const [SettingsPanelComp, setSettingsPanelComp] = useState<SettingsPanelModule['default'] | null>(null);
  const [panelLoadErrors, setPanelLoadErrors] = useState<Partial<Record<LazyPanelKey, string>>>({});
  const [panelRetryNonce, setPanelRetryNonce] = useState<Partial<Record<LazyPanelKey, number>>>({});
  const inflightPanelsRef = useRef<Set<LazyPanelKey>>(new Set());
  const esRef = useRef<EventSource | null>(null);
  const failCountRef = useRef(0);
  const shutdownRef = useRef(false);
  const localPrefTouchedRef = useRef({ uiMode: false, theme: false, onboardingDone: false });

  const connectSSE = () => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
    failCountRef.current = 0;
    setSseBanner('');
    const es = new EventSource('/api/events');
    esRef.current = es;

    es.addEventListener('snapshot', (ev) => {
      failCountRef.current = 0;
      setSseBanner('');
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setStatus(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('instances.changed', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        setStatus((prev) => prev ? { ...prev, instances: parsed.payload?.instances || [] } : prev);
      } catch { /* ignore */ }
    });
    es.addEventListener('companion.status', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) {
          setStatus((prev) => prev ? { ...prev, companion: parsed.payload } : prev);
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('telemetry', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setTelemetry(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('store.progress', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) setStoreProgress(parsed.payload);
      } catch { /* ignore */ }
    });
    es.addEventListener('store.changed', () => {
      setStoreVersion((v) => v + 1);
    });
    es.addEventListener('ext.state', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        const p = parsed.payload;
        if (p?.windowId && p?.pluginId) {
          setLastExtEvent({
            kind: 'state',
            windowId: p.windowId,
            pluginId: p.pluginId,
            revision: typeof p.revision === 'number' ? p.revision : undefined,
            patch: p.patch && typeof p.patch === 'object' ? p.patch : undefined,
            seq: ++extEvSeqRef.current,
          });
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('ext.schema', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        const p = parsed.payload;
        if (p?.windowId && p?.pluginId) {
          setLastExtEvent({
            kind: 'schema',
            windowId: p.windowId,
            pluginId: p.pluginId,
            seq: ++extEvSeqRef.current,
          });
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('settings.changed', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data);
        if (parsed.payload) {
          setStatus((prev) => prev ? {
            ...prev,
            env: parsed.payload.env ?? prev.env,
            capabilities: parsed.payload.capabilities ?? prev.capabilities,
            bridge: parsed.payload.bridge ?? prev.bridge,
            mpvConfigDir: parsed.payload.mpvConfigDir ?? prev.mpvConfigDir,
          } : prev);
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('server.shutdown', () => {
      shutdownRef.current = true;
      es.close();
      esRef.current = null;
      setSseBanner('');
      setShutdownDone(true);
    });
    es.onerror = () => {
      if (shutdownRef.current) return;
      failCountRef.current += 1;
      if (failCountRef.current >= 3) {
        es.close();
        esRef.current = null;
        setSseBanner(translate('admin.sseDisconnected'));
      }
    };
  };

  useEffect(() => {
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
        void saveAdminUiPrefs(body).catch(() => { /* ignore */ });
      });
    };

    const hydrateAdminUiPrefs = (prefs?: AdminUiPrefs | null) => {
      if (!prefs || typeof prefs !== 'object') return;
      if (!localPrefTouchedRef.current.uiMode && (prefs.uiMode === 'simple' || prefs.uiMode === 'pro')) {
        setUiMode(prefs.uiMode, { silent: true });
      }
      if (!localPrefTouchedRef.current.theme && (prefs.theme === 'auto' || prefs.theme === 'light' || prefs.theme === 'dark')) {
        setThemePref(prefs.theme, { silent: true });
      }
      if (!localPrefTouchedRef.current.onboardingDone && prefs.onboardingDone === true) {
        setOnboardingDone(true, { silent: true });
      }
    };

    setThemePersistHandler((theme) => {
      localPrefTouchedRef.current.theme = true;
      queueUiPrefsSave({ theme });
    });
    setUiPrefsPersistHandler((patch) => {
      if (patch.uiMode !== undefined) localPrefTouchedRef.current.uiMode = true;
      if (patch.onboardingDone !== undefined) localPrefTouchedRef.current.onboardingDone = true;
      queueUiPrefsSave(patch);
    });

    const onPageHide = () => {
      if (esRef.current) {
        esRef.current.close();
        esRef.current = null;
      }
    };
    window.addEventListener('pagehide', onPageHide);
    setAdminUnauthorizedHandler(() => {
      onPageHide();
      setAuthState('unauth');
    });

    (async () => {
      const res = await bootstrapAdminSession();
      if (!res.ok) {
        setAuthState('unauth');
        return;
      }
      // Hydrate persisted UI prefs from /exchange or /session BEFORE flipping to ready to prevent first-frame flash.
      hydrateAdminUiPrefs(res.uiPrefs);
      setAuthState('ready');
      try {
        const st = await adminGet<AdminStatus>('/api/admin/status');
        setStatus(st);
        hydrateAdminUiPrefs(st.uiPrefs);
        const curLoc = getLocale();
        if (st.locale && !hasStoredLocale()) {
          void setLocale(st.locale, { silent: true });
        } else if (curLoc && st.locale !== curLoc) {
          void adminPost('/api/admin/locale', { locale: curLoc }).catch(() => { /* ignore */ });
        }
      } catch { /* SSE snapshot will hydrate */ }
      connectSSE();
    })();

    const unsubLocale = onLocaleChange((code) => {
      void adminPost('/api/admin/locale', { locale: code }).catch(() => { /* ignore */ });
    });

    return () => {
      unsubLocale();
      setThemePersistHandler(null);
      setUiPrefsPersistHandler(null);
      setAdminUnauthorizedHandler(null);
      window.removeEventListener('pagehide', onPageHide);
      onPageHide();
    };
  }, []);

  const instances = status?.instances || [];
  const activeInstance = useMemo(() => {
    if (instances.length === 0) return null;
    return instances.find((i) => i.instanceId === selectedInstanceId) || instances[0];
  }, [instances, selectedInstanceId]);

  useEffect(() => {
    if (activeInstance && activeInstance.instanceId !== selectedInstanceId) {
      setSelectedInstanceId(activeInstance.instanceId);
    }
  }, [activeInstance?.instanceId]);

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

  // Dynamically load Admin feature chunks on demand with explicit .catch() + Retry recovery.
  useEffect(() => {
    const targetKey: LazyPanelKey | null = activeNav.startsWith('ext:')
      ? 'ext'
      : activeNav === 'doctor' || activeNav === 'mpvconf' || activeNav === 'store' || activeNav === 'settings'
        ? activeNav
        : null;
    if (!targetKey) return;
    const loaded = (
      (targetKey === 'ext' && Boolean(ExtPanelComp))
      || (targetKey === 'doctor' && Boolean(DoctorPanelComp))
      || (targetKey === 'mpvconf' && Boolean(MpvConfPanelComp))
      || (targetKey === 'store' && Boolean(StorePanelComp))
      || (targetKey === 'settings' && Boolean(SettingsPanelComp))
    );
    if (loaded || panelLoadErrors[targetKey] || inflightPanelsRef.current.has(targetKey)) return;

    inflightPanelsRef.current.add(targetKey);
    const loadPromise = targetKey === 'ext'
      ? import('./ExtPanel').then((mod) => setExtPanelComp(() => mod.default))
      : targetKey === 'doctor'
        ? import('./DoctorPanel').then((mod) => setDoctorPanelComp(() => mod.default))
        : targetKey === 'mpvconf'
          ? import('./MpvConfPanel').then((mod) => setMpvConfPanelComp(() => mod.default))
          : targetKey === 'store'
            ? import('./StorePanel').then((mod) => setStorePanelComp(() => mod.default))
            : import('./SettingsPanel').then((mod) => setSettingsPanelComp(() => mod.default));

    void loadPromise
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
        const msg = err instanceof Error ? err.message : String(err || 'load_failed');
        setPanelLoadErrors((prev) => ({ ...prev, [targetKey]: msg }));
      });
  }, [
    activeNav,
    ExtPanelComp,
    DoctorPanelComp,
    MpvConfPanelComp,
    StorePanelComp,
    SettingsPanelComp,
    panelLoadErrors,
    panelRetryNonce,
  ]);

  const renderLazyFallback = (key: LazyPanelKey, loadingKey: MessageKey) => {
    const err = panelLoadErrors[key];
    if (err) {
      return (
        <div class="card banner err row between" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
          <span>{t('admin.panelLoadErr', { msg: err })}</span>
          <button type="button" onClick={() => retryLazyPanel(key)}>{t('common.retry')}</button>
        </div>
      );
    }
    return <div class="card muted" role="status" aria-live="polite">{t(loadingKey)}</div>;
  };

  if (shutdownDone) {
    return (
      <div style={{ maxWidth: '520px', margin: '90px auto', padding: '0 16px' }}>
        <div class="card stack">
          <div class="row between">
            <h2 style={{ margin: 0 }}>{t('admin.stoppedTitle')}</h2>
            <LocaleSwitcher compact />
          </div>
          <p class="muted" style={{ margin: 0 }}>{t('admin.stoppedBody')}</p>
        </div>
      </div>
    );
  }

  if (authState === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">{t('admin.connecting')}</div>;
  }

  if (authState === 'unauth') {
    const parts = t('admin.unauthBody', { cmd: '\u0000' }).split('\u0000');
    return (
      <div style={{ maxWidth: '520px', margin: '80px auto', padding: '0 16px' }}>
        <div class="card stack">
          <div class="row between">
            <h2 style={{ margin: 0 }}>{t('admin.unauthTitle')}</h2>
            <LocaleSwitcher compact />
          </div>
          <p class="muted" style={{ margin: 0 }}>
            {parts[0]}<code>mpvhub studio</code>{parts.slice(1).join('')}
          </p>
        </div>
      </div>
    );
  }

  const activeExtensions = (activeInstance?.extensions || []).filter((e) => e.capabilities?.adminSchema);
  const selectedExtId = activeNav.startsWith('ext:') ? activeNav.slice(4) : '';
  const selectedExt = activeExtensions.find((e) => e.pluginId === selectedExtId) || null;

  const installBridge = async (bindKeyOverride?: boolean): Promise<boolean> => {
    const useKey = bindKeyOverride !== undefined ? bindKeyOverride : bridgeBindKey;
    setBridgeBusy(true);
    setBridgeMsg('');
    setBridgeErr('');
    try {
      const res = await adminPost<{ ok: boolean; bridge: BridgeStatus }>('/api/admin/init', {
        bindKey: useKey ? 'Ctrl+,' : '',
      });
      setStatus((prev) => (prev ? { ...prev, bridge: res.bridge } : prev));
      setBridgeMsg(t('overview.bridgeDone', { path: res.bridge.scriptPath || 'scripts/mpvhub.lua' }));
      return true;
    } catch (e) {
      setBridgeErr((e as Error).message);
      return false;
    } finally {
      setBridgeBusy(false);
    }
  };

  const quitStudio = async () => {
    if (quitting) return;
    const confirmMsg = status?.companion?.running ? t('admin.quitConfirmCompanion') : t('admin.quitConfirm');
    if (!window.confirm(confirmMsg)) return;
    setQuitting(true);
    shutdownRef.current = true;
    try {
      await adminPost('/api/admin/shutdown', {});
    } catch { /* server may close immediately */ }
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
    setShutdownDone(true);
  };

  const autoShowWizard = Boolean(status && !onboardingDone && !status.bridge?.installed && instances.length === 0);
  const showWizard = manualWizardOpen || autoShowWizard;
  const showBridgeCard = Boolean(!showWizard && status?.mpvConfigDir && status?.bridge && (!status.bridge.installed || !status.bridge.upToDate));
  const showMpvMissingCard = Boolean(!showWizard && status?.env && !status.env.mpvFound);

  return (
    <div class="admin-shell">
      <aside class="admin-aside">
        <div class="stack" style={{ gap: '14px' }}>
          <div class="admin-brand">
            <BrandMark size={30} />
            <div class="stack" style={{ gap: '1px', minWidth: 0 }}>
              <div style={{ fontSize: '16.5px', fontWeight: 700, letterSpacing: '-0.015em', lineHeight: 1.2 }}>
                {isPro ? 'mpvhub Studio' : 'mpvhub'}
              </div>
              <div class="small muted" style={{ fontSize: '11.5px' }}>
                {isPro ? t('admin.subtitle') : t('admin.simpleSubtitle')}
              </div>
            </div>
          </div>

          <nav class="stack" aria-label={t('admin.navLabel')} style={{ gap: '3px' }}>
            <button
              type="button"
              aria-current={activeNav === 'overview' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'overview' ? 'active' : ''}`}
              onClick={() => setActiveNav('overview')}
            >
              <IconHome />
              <span>{isPro ? t('admin.nav.overview', { count: instances.length }) : t('admin.nav.simpleOverview')}</span>
              {!isPro && instances.length > 0 && <span class="live-dot" title={t('overview.playingCount', { count: instances.length })} />}
            </button>
            <button
              type="button"
              aria-current={activeNav === 'doctor' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'doctor' ? 'active' : ''}`}
              onClick={() => setActiveNav('doctor')}
            >
              <IconDoctor />
              <span>{isPro ? t('admin.nav.doctor') : t('admin.nav.simpleDoctor')}</span>
            </button>
            <button
              type="button"
              aria-current={activeNav === 'mpvconf' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'mpvconf' ? 'active' : ''}`}
              onClick={() => setActiveNav('mpvconf')}
            >
              <IconSliders />
              <span>{isPro ? t('admin.nav.mpvconf') : t('admin.nav.simpleMpvconf')}</span>
            </button>
            <button
              type="button"
              aria-current={activeNav === 'store' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'store' ? 'active' : ''}`}
              onClick={() => setActiveNav('store')}
            >
              <IconStore />
              <span>{isPro ? t('admin.nav.store') : t('admin.nav.simpleStore')}</span>
            </button>
            <button
              type="button"
              aria-current={activeNav === 'companion' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'companion' ? 'active' : ''}`}
              onClick={() => setActiveNav('companion')}
            >
              <IconPhone />
              <span style={{ whiteSpace: 'nowrap' }}>{isPro ? t('admin.nav.companion') : t('admin.nav.simpleCompanion')}</span>
              {status?.companion?.running && <span class="badge ok" style={{ marginLeft: 'auto', padding: '1px 6px', flexShrink: 0 }}>ON</span>}
            </button>
            <button
              type="button"
              aria-current={activeNav === 'settings' ? 'page' : undefined}
              class={`nav-item ${activeNav === 'settings' ? 'active' : ''}`}
              onClick={() => setActiveNav('settings')}
            >
              <IconSettings />
              <span>{isPro ? t('admin.nav.settings') : t('admin.nav.simpleSettings')}</span>
              {status?.env && !status.env.mpvFound && <span class="badge warn" style={{ marginLeft: 'auto', padding: '1px 6px' }}>!</span>}
            </button>
          </nav>

          {activeExtensions.length > 0 && (
            <div class="stack" style={{ gap: '4px', paddingTop: '10px', borderTop: '1px solid var(--border)' }}>
              {activeExtensions.length <= 3 ? (
                <>
                  <div class="small muted" style={{ padding: '0 8px' }}>{t('admin.nav.extensions')}</div>
                  {activeExtensions.map((ext) => (
                    <button
                      key={ext.pluginId}
                      type="button"
                      aria-current={activeNav === `ext:${ext.pluginId}` ? 'page' : undefined}
                      class={`nav-item ${activeNav === `ext:${ext.pluginId}` ? 'active' : ''}`}
                      onClick={() => setActiveNav(`ext:${ext.pluginId}`)}
                    >
                      <IconPuzzle />
                      <span>{pickExtDisplayName(ext, locale)}</span>
                      <span class="live-dot" style={{ marginLeft: 'auto' }} />
                    </button>
                  ))}
                </>
              ) : (
                <>
                  <button
                    type="button"
                    aria-expanded={runningExtsExpanded ? 'true' : 'false'}
                    class="nav-item"
                    onClick={() => setRunningExtsExpanded((v) => !v)}
                  >
                    <IconPuzzle />
                    <span>{t('admin.nav.runningExtsCollapsed', { count: activeExtensions.length })}</span>
                    <span class="small muted" style={{ marginLeft: 'auto' }} aria-hidden="true">{runningExtsExpanded ? '▾' : '▸'}</span>
                  </button>
                  {runningExtsExpanded && activeExtensions.map((ext) => (
                    <button
                      key={ext.pluginId}
                      type="button"
                      aria-current={activeNav === `ext:${ext.pluginId}` ? 'page' : undefined}
                      class={`nav-item ${activeNav === `ext:${ext.pluginId}` ? 'active' : ''}`}
                      style={{ paddingLeft: '24px' }}
                      onClick={() => setActiveNav(`ext:${ext.pluginId}`)}
                    >
                      <span>{pickExtDisplayName(ext, locale)}</span>
                      <span class="live-dot" style={{ marginLeft: 'auto' }} />
                    </button>
                  ))}
                </>
              )}
            </div>
          )}
        </div>

        <div class="aside-footer">
          <ThemeSwitcher />
          <UiModeSwitcher />
          <LocaleSwitcher />
          <button
            type="button"
            class="ghost small"
            style={{ width: '100%', justifyContent: 'center', color: 'var(--muted)' }}
            disabled={quitting}
            onClick={() => void quitStudio()}
          >
            <IconPower size={13} />
            <span>{isPro ? t('admin.quitBtn') : t('admin.simpleQuitBtn')}</span>
          </button>
        </div>
      </aside>

      <main class="admin-main stack">
        {sseBanner && (
          <div class="banner err row between" role="alert">
            <span>{sseBanner}</span>
            <button type="button" onClick={connectSSE}>{t('common.retry')}</button>
          </div>
        )}

        {instances.length > 0 && (
          <div class="card row between">
            <div class="row" role="group" aria-label={t('admin.activeWindows')}>
              <span class="small muted">{t('admin.activeWindows')}</span>
              {instances.map((inst) => (
                <button
                  key={inst.instanceId}
                  type="button"
                  aria-pressed={activeInstance?.instanceId === inst.instanceId ? 'true' : 'false'}
                  class={activeInstance?.instanceId === inst.instanceId ? 'primary' : ''}
                  onClick={() => setSelectedInstanceId(inst.instanceId)}
                >
                  {inst.displayName}
                </button>
              ))}
            </div>
            <span class="badge ok">{t('admin.connectedWindows', { count: instances.length })}</span>
          </div>
        )}

        {activeNav === 'overview' && (
          <div class="stack">
            {showWizard && (
              <SetupWizard
                env={status?.env}
                mpvVersion={status?.capabilities?.version}
                optionCount={status?.capabilities?.optionCount}
                hasConfigDir={Boolean(status?.mpvConfigDir)}
                bridgeInstalled={Boolean(status?.bridge?.installed)}
                onEnvUpdated={(nextEnv, ver, nextBridge, optCount) => setStatus((prev) => prev ? {
                  ...prev,
                  env: nextEnv,
                  mpvConfigDir: nextEnv.configDir || prev.mpvConfigDir,
                  bridge: (nextBridge as BridgeStatus | undefined) ?? prev.bridge,
                  capabilities: (ver || optCount)
                    ? {
                      ...(prev.capabilities || {}),
                      ...(ver ? { version: ver } : {}),
                      ...(optCount ? { optionCount: optCount } : {}),
                    }
                    : prev.capabilities,
                } : prev)}
                onInstallBridge={(bk) => installBridge(bk)}
                onApplyPreset={(opts, reason) => {
                  setPendingFix({ options: opts, reason });
                  setActiveNav('mpvconf');
                }}
                onClose={() => setManualWizardOpen(false)}
              />
            )}

            {showMpvMissingCard && (
              <div class="banner row between" role="status" aria-live="polite" style={{ flexWrap: 'wrap', gap: '8px' }}>
                <div class="stack" style={{ gap: '2px' }}>
                  <strong>{t('overview.mpvMissingTitle')}</strong>
                  <span class="small">{t('overview.mpvMissingDesc')}</span>
                </div>
                <button type="button" class="primary small" onClick={() => setActiveNav('settings')}>
                  {t('overview.mpvMissingBtn')}
                </button>
              </div>
            )}

            {showBridgeCard && (
              <div class="wizard-card stack">
                <div class="row between">
                  <strong>
                    {status!.bridge!.installed
                      ? t('overview.bridgeUpdateTitle')
                      : (isPro ? t('overview.bridgeTitle') : t('overview.simpleBridgeTitle'))}
                  </strong>
                  {isPro && <code class="small muted">scripts/mpvhub.lua</code>}
                </div>
                <div class="small muted">{isPro ? t('overview.bridgeDesc') : t('overview.simpleBridgeDesc')}</div>
                <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
                  <label class="row small" style={{ cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={bridgeBindKey}
                      onChange={(e) => setBridgeBindKey((e.target as HTMLInputElement).checked)}
                    />
                    <span>{t('overview.bridgeBindKey')}</span>
                  </label>
                  <button type="button" class="primary" disabled={bridgeBusy} onClick={() => void installBridge()}>
                    {status!.bridge!.installed
                      ? t('overview.bridgeBtnUpdate')
                      : (isPro ? t('overview.bridgeBtnInstall') : t('overview.simpleBridgeBtnInstall'))}
                  </button>
                </div>
                {bridgeErr && <div class="banner err small" role="alert">{bridgeErr}</div>}
                {bridgeMsg && <div class="banner ok small" role="status" aria-live="polite">{bridgeMsg}</div>}
              </div>
            )}

            <div class="card stack">
              <div class="row between">
                <h2 style={{ margin: 0 }}>{isPro ? t('overview.title') : t('overview.simpleTitle')}</h2>
                {!showWizard && (
                  <button type="button" class="ghost small" onClick={() => setManualWizardOpen(true)}>
                    <IconSparkles size={13} />
                    <span>{t('wizard.reopenBtn')}</span>
                  </button>
                )}
              </div>

              {(isPro || instances.length > 0 || (status?.bridge?.installed && status.bridge.upToDate)) && (
                <div class="row" style={{ flexWrap: 'wrap' }}>
                  {isPro && (
                    <>
                      <span class="badge">{t('overview.configDir', { dir: status?.mpvConfigDir || t('overview.configDirOffline') })}</span>
                      <span class="badge ok">{t('overview.localSafePlane')}</span>
                      <span class="badge">{t('overview.activeCount', { count: instances.length })}</span>
                    </>
                  )}
                  {!isPro && instances.length > 0 && (
                    <span class="badge ok">{t('overview.playingCount', { count: instances.length })}</span>
                  )}
                  {status?.bridge?.installed && status.bridge.upToDate && (
                    <span class="badge ok">{isPro ? t('overview.bridgeInstalled') : t('overview.readyBadge')}</span>
                  )}
                </div>
              )}

              {bridgeErr && !showBridgeCard && <div class="banner err small" role="alert">{bridgeErr}</div>}
              {bridgeMsg && status?.bridge?.installed && status.bridge.upToDate && (
                <div class="banner ok small" role="status" aria-live="polite">{bridgeMsg}</div>
              )}

              {instances.length === 0 ? (
                <div class="stack" style={{ gap: '16px' }}>
                  {isSimple ? (
                    <div class="welcome-hero">
                      <IllustCinemaHome />
                      <div class="stack" style={{ gap: '8px', flex: 1 }}>
                        <div style={{ fontWeight: 600, fontSize: '15px' }}>{t('overview.welcomeLead')}</div>
                        <div class="stack small muted" style={{ gap: '5px' }}>
                          <div class="row" style={{ gap: '8px' }}>
                            <span class="step-dot">1</span>
                            <span>{t('overview.step1')}</span>
                          </div>
                          <div class="row" style={{ gap: '8px' }}>
                            <span class="step-dot">2</span>
                            <span>{t('overview.step2')}</span>
                          </div>
                        </div>
                      </div>
                    </div>
                  ) : (
                    <p class="small muted" style={{ margin: 0 }}>{t('overview.noInstancesHint')}</p>
                  )}
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))', gap: '12px' }}>
                    <button type="button" class="task-card" onClick={() => setActiveNav('store')}>
                      <div class="row">
                        <CategoryIcon category="ui" size={16} />
                        <strong style={{ color: 'var(--text)' }}>{t('overview.taskStoreTitle')}</strong>
                      </div>
                      <span class="small muted">{t('overview.taskStoreDesc')}</span>
                    </button>
                    <button type="button" class="task-card" onClick={() => setActiveNav('mpvconf')}>
                      <div class="row">
                        <span class="cat-icon cat-ui"><IconSliders size={16} /></span>
                        <strong style={{ color: 'var(--text)' }}>{t('overview.taskConfigTitle')}</strong>
                      </div>
                      <span class="small muted">{t('overview.taskConfigDesc')}</span>
                    </button>
                    <button type="button" class="task-card" onClick={() => setActiveNav('doctor')}>
                      <div class="row">
                        <CategoryIcon category="script" size={16} />
                        <strong style={{ color: 'var(--text)' }}>{t('overview.taskDoctorTitle')}</strong>
                      </div>
                      <span class="small muted">{t('overview.taskDoctorDesc')}</span>
                    </button>
                    <button type="button" class="task-card" onClick={() => setActiveNav('companion')}>
                      <div class="row">
                        <CategoryIcon category="extension" size={16} />
                        <strong style={{ color: 'var(--text)' }}>{t('overview.taskPhoneTitle')}</strong>
                      </div>
                      <span class="small muted">{t('overview.taskPhoneDesc')}</span>
                    </button>
                  </div>
                </div>
              ) : (
                <div class="stack">
                  {instances.map((inst) => (
                    <div key={inst.instanceId} class="card inset row between">
                      <div>
                        <strong>{inst.displayName}</strong>
                        {isPro && (
                          <div class="small muted">{t('overview.instanceMeta', { pid: inst.mpvPid, id: inst.instanceId })}</div>
                        )}
                      </div>
                      <div class="row">
                        {(inst.extensions || []).filter((e) => e.capabilities?.adminSchema).map((ext) => (
                          <button
                            key={ext.pluginId}
                            type="button"
                            class="primary"
                            onClick={() => {
                              setSelectedInstanceId(inst.instanceId);
                              setActiveNav(`ext:${ext.pluginId}`);
                            }}
                          >
                            {t('overview.tuneExt', { name: pickExtDisplayName(ext, locale) })}
                          </button>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        <PanelErrorBoundary
          resetKey={activeNav}
          retryLabel={t('common.retry')}
          formatError={(msg) => t('admin.panelLoadErr', { msg })}
        >
          {activeNav === 'companion' && (
            <CompanionPanel
              status={status?.companion || null}
              onStatusChange={(next) => setStatus((prev) => prev ? { ...prev, companion: next } : prev)}
            />
          )}

          {activeNav === 'doctor' && (
            DoctorPanelComp
              ? (
                <DoctorPanelComp
                  onProposeFix={(opts, reason) => {
                    setPendingFix({ options: opts, reason });
                    setActiveNav('mpvconf');
                  }}
                />
              )
              : renderLazyFallback('doctor', 'admin.loadingDoctor')
          )}

          {activeNav === 'mpvconf' && (
            MpvConfPanelComp
              ? (
                <MpvConfPanelComp
                  instances={instances}
                  activeInstance={activeInstance}
                  telemetry={telemetry}
                  pendingFix={pendingFix}
                  onClearPendingFix={() => setPendingFix(null)}
                  onOpenStore={() => setActiveNav('store')}
                  onOpenDoctor={() => setActiveNav('doctor')}
                />
              )
              : renderLazyFallback('mpvconf', 'admin.loadingMpvConf')
          )}

          {activeNav === 'store' && (
            StorePanelComp
              ? (
                <StorePanelComp
                  storeProgress={storeProgress}
                  storeVersion={storeVersion}
                  instances={instances}
                  activeInstance={activeInstance}
                  lastExtEvent={lastExtEvent}
                  initialConfigPkg={pendingStorePkg}
                  onClearInitialConfigPkg={() => setPendingStorePkg(null)}
                  onOpenSettings={() => setActiveNav('settings')}
                  onApplyOptions={(opts, reason) => {
                    setPendingFix({ options: opts, reason });
                    setActiveNav('mpvconf');
                  }}
                />
              )
              : renderLazyFallback('store', 'admin.loadingStore')
          )}

          {activeNav === 'settings' && (
            SettingsPanelComp
              ? (
                <SettingsPanelComp
                  onQuitStudio={() => void quitStudio()}
                  onSettingsSaved={(nextEnv, ver, nextBridge, optCount) => setStatus((prev) => prev ? {
                    ...prev,
                    env: nextEnv,
                    mpvConfigDir: nextEnv.configDir || prev.mpvConfigDir,
                    bridge: (nextBridge as BridgeStatus | undefined) ?? prev.bridge,
                    capabilities: !nextEnv.mpvFound
                      ? null
                      : (ver || optCount)
                        ? {
                          ...(prev.capabilities || {}),
                          ...(ver ? { version: ver } : {}),
                          ...(optCount ? { optionCount: optCount } : {}),
                        }
                        : prev.capabilities,
                  } : prev)}
                />
              )
              : renderLazyFallback('settings', 'admin.loadingSettings')
          )}

          {activeNav.startsWith('ext:') && (
            activeInstance && selectedExt
              ? (
                ExtPanelComp
                  ? (
                    <ExtPanelComp
                      instanceId={activeInstance.instanceId}
                      ext={selectedExt}
                      mode="live"
                      hasRunningWindows={instances.length > 0}
                      extEvent={lastExtEvent}
                      onOpenBridgeSettings={() => {
                        setPendingStorePkg({ pkgId: selectedExt.pluginId, tab: 'settings', seq: Date.now() });
                        setActiveNav('store');
                      }}
                    />
                  )
                  : renderLazyFallback('ext', 'admin.loadingExt')
              )
              : (
                <div class="card stack">
                  <strong>{t('admin.extOfflineTitle')}</strong>
                  <div class="small muted">{t('admin.extOfflineDesc')}</div>
                  <div class="row">
                    {selectedExtId && (
                      <button
                        type="button"
                        class="primary"
                        onClick={() => {
                          setPendingStorePkg({ pkgId: selectedExtId, tab: 'ext', seq: Date.now() });
                          setActiveNav('store');
                        }}
                      >
                        {t('ext.modeOfflineBadge')}
                      </button>
                    )}
                    <button type="button" onClick={() => setActiveNav('overview')}>{t('admin.backOverview')}</button>
                  </div>
                </div>
              )
          )}
        </PanelErrorBoundary>
      </main>
    </div>
  );
}
