import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost, bootstrapAdminSession, setAdminUnauthorizedHandler } from './api';
import { CompanionPanel, type CompanionStatus } from './CompanionPanel';
import type { PreviewStatus } from './MpvConfPanel';
import type { StoreProgress } from './StorePanel';
import type { PublicInstance } from '../shared/types';
import { LocaleSwitcher, translate, useI18n } from '../i18n';

type ExtPanelModule = typeof import('./ExtPanel');
type DoctorPanelModule = typeof import('./DoctorPanel');
type MpvConfPanelModule = typeof import('./MpvConfPanel');
type StorePanelModule = typeof import('./StorePanel');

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
  embeddedWebUI: boolean;
  bridge?: BridgeStatus;
  instances: PublicInstance[];
  companion: CompanionStatus;
}

type NavKey = 'overview' | 'doctor' | 'mpvconf' | 'companion' | 'store' | `ext:${string}`;

export function App() {
  const { t } = useI18n();
  const [authState, setAuthState] = useState<'loading' | 'ready' | 'unauth'>('loading');
  const [status, setStatus] = useState<AdminStatus | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('overview');
  const [selectedInstanceId, setSelectedInstanceId] = useState<string>('');
  const [sseBanner, setSseBanner] = useState<string>('');
  const [bridgeBindKey, setBridgeBindKey] = useState(true);
  const [bridgeBusy, setBridgeBusy] = useState(false);
  const [bridgeMsg, setBridgeMsg] = useState('');
  const [bridgeErr, setBridgeErr] = useState('');
  const [telemetry, setTelemetry] = useState<PreviewStatus | null>(null);
  const [storeProgress, setStoreProgress] = useState<StoreProgress | null>(null);
  const [storeVersion, setStoreVersion] = useState<number>(0);
  const [pendingFix, setPendingFix] = useState<{ options: Record<string, string>; reason: string } | null>(null);
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(null);
  const [DoctorPanelComp, setDoctorPanelComp] = useState<DoctorPanelModule['default'] | null>(null);
  const [MpvConfPanelComp, setMpvConfPanelComp] = useState<MpvConfPanelModule['default'] | null>(null);
  const [StorePanelComp, setStorePanelComp] = useState<StorePanelModule['default'] | null>(null);
  const esRef = useRef<EventSource | null>(null);
  const failCountRef = useRef(0);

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
        setStatus((prev) => prev ? { ...prev, companion: parsed.payload } : prev);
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
    es.onerror = () => {
      failCountRef.current += 1;
      if (failCountRef.current >= 3) {
        es.close();
        esRef.current = null;
        setSseBanner(translate('admin.sseDisconnected'));
      }
    };
  };

  useEffect(() => {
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
      setAuthState('ready');
      try {
        const st = await adminGet<AdminStatus>('/api/admin/status');
        setStatus(st);
      } catch { /* SSE snapshot will hydrate */ }
      connectSSE();
    })();

    return () => {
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

  // Dynamically load Admin feature chunks on demand so initial bundle stays minimal.
  useEffect(() => {
    if (activeNav.startsWith('ext:') && !ExtPanelComp) {
      void import('./ExtPanel').then((mod) => setExtPanelComp(() => mod.default));
    } else if (activeNav === 'doctor' && !DoctorPanelComp) {
      void import('./DoctorPanel').then((mod) => setDoctorPanelComp(() => mod.default));
    } else if (activeNav === 'mpvconf' && !MpvConfPanelComp) {
      void import('./MpvConfPanel').then((mod) => setMpvConfPanelComp(() => mod.default));
    } else if (activeNav === 'store' && !StorePanelComp) {
      void import('./StorePanel').then((mod) => setStorePanelComp(() => mod.default));
    }
  }, [activeNav, ExtPanelComp, DoctorPanelComp, MpvConfPanelComp, StorePanelComp]);

  if (authState === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">{t('admin.connecting')}</div>;
  }

  if (authState === 'unauth') {
    return (
      <div style={{ maxWidth: '520px', margin: '80px auto', padding: '0 16px' }}>
        <div class="card stack">
          <div class="row between">
            <h2 style={{ margin: 0 }}>{t('admin.unauthTitle')}</h2>
            <LocaleSwitcher compact />
          </div>
          <p class="muted" style={{ margin: 0 }}>{t('admin.unauthBody')}</p>
        </div>
      </div>
    );
  }

  const activeExtensions = (activeInstance?.extensions || []).filter((e) => e.capabilities?.adminSchema);
  const selectedExtId = activeNav.startsWith('ext:') ? activeNav.slice(4) : '';
  const selectedExt = activeExtensions.find((e) => e.pluginId === selectedExtId) || null;

  const installBridge = async () => {
    setBridgeBusy(true);
    setBridgeMsg('');
    setBridgeErr('');
    try {
      const res = await adminPost<{ ok: boolean; bridge: BridgeStatus }>('/api/admin/init', {
        bindKey: bridgeBindKey ? 'Ctrl+,' : '',
      });
      setStatus((prev) => (prev ? { ...prev, bridge: res.bridge } : prev));
      setBridgeMsg(t('overview.bridgeDone', { path: res.bridge.scriptPath || 'scripts/mpvhub.lua' }));
    } catch (e) {
      setBridgeErr((e as Error).message);
    } finally {
      setBridgeBusy(false);
    }
  };

  return (
    <div class="admin-shell">
      <aside class="admin-aside stack">
        <div class="stack" style={{ gap: '6px' }}>
          <div class="row between">
            <div style={{ fontSize: '18px', fontWeight: 700 }}>mpvhub Studio</div>
            <LocaleSwitcher compact />
          </div>
          <div class="small muted">{t('admin.subtitle')}</div>
        </div>

        <nav class="stack" style={{ gap: '6px' }}>
          <button
            class={activeNav === 'overview' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('overview')}
          >
            {t('admin.nav.overview', { count: instances.length })}
          </button>
          <button
            class={activeNav === 'doctor' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('doctor')}
          >
            {t('admin.nav.doctor')}
          </button>
          <button
            class={activeNav === 'mpvconf' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('mpvconf')}
          >
            {t('admin.nav.mpvconf')}
          </button>
          <button
            class={activeNav === 'companion' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('companion')}
          >
            {t('admin.nav.companion')} {status?.companion?.running ? '●' : ''}
          </button>
          <button
            class={activeNav === 'store' ? 'primary' : ''}
            style={{ textAlign: 'left' }}
            onClick={() => setActiveNav('store')}
          >
            {t('admin.nav.store')}
          </button>
        </nav>

        {activeExtensions.length > 0 && (
          <div class="stack" style={{ gap: '6px', marginTop: '8px', paddingTop: '12px', borderTop: '1px solid var(--border)' }}>
            <div class="small muted">{t('admin.nav.extensions')}</div>
            {activeExtensions.map((ext) => (
              <button
                key={ext.pluginId}
                class={activeNav === `ext:${ext.pluginId}` ? 'primary' : ''}
                style={{ textAlign: 'left' }}
                onClick={() => setActiveNav(`ext:${ext.pluginId}`)}
              >
                {ext.displayName}
              </button>
            ))}
          </div>
        )}
      </aside>

      <main style={{ padding: '20px', maxWidth: '1080px', width: '100%' }} class="stack">
        {sseBanner && (
          <div class="banner err row between">
            <span>{sseBanner}</span>
            <button onClick={connectSSE}>{t('common.retry')}</button>
          </div>
        )}

        {instances.length > 0 && (
          <div class="card row between">
            <div class="row">
              <span class="small muted">{t('admin.activeWindows')}</span>
              {instances.map((inst) => (
                <button
                  key={inst.instanceId}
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
            {status?.mpvConfigDir && status?.bridge && (!status.bridge.installed || !status.bridge.upToDate) && (
              <div class="card stack" style={{ borderColor: 'rgba(95, 168, 255, 0.45)' }}>
                <div class="row between">
                  <strong>{status.bridge.installed ? t('overview.bridgeUpdateTitle') : t('overview.bridgeTitle')}</strong>
                  <code class="small muted">scripts/mpvhub.lua</code>
                </div>
                <div class="small muted">{t('overview.bridgeDesc')}</div>
                <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
                  <label class="row small" style={{ cursor: 'pointer' }}>
                    <input
                      type="checkbox"
                      checked={bridgeBindKey}
                      onChange={(e) => setBridgeBindKey((e.target as HTMLInputElement).checked)}
                    />
                    <span>{t('overview.bridgeBindKey')}</span>
                  </label>
                  <button class="primary" disabled={bridgeBusy} onClick={() => void installBridge()}>
                    {status.bridge.installed ? t('overview.bridgeBtnUpdate') : t('overview.bridgeBtnInstall')}
                  </button>
                </div>
                {bridgeErr && <div class="banner err small">{bridgeErr}</div>}
                {bridgeMsg && <div class="banner small">{bridgeMsg}</div>}
              </div>
            )}

            <div class="card stack">
              <h2 style={{ margin: 0 }}>{t('overview.title')}</h2>
              <div class="row" style={{ flexWrap: 'wrap' }}>
                <span class="badge">{t('overview.configDir', { dir: status?.mpvConfigDir || t('overview.configDirOffline') })}</span>
                <span class="badge ok">{t('overview.localSafePlane')}</span>
                <span class="badge">{t('overview.activeCount', { count: instances.length })}</span>
                {status?.bridge?.installed && status.bridge.upToDate && (
                  <span class="badge ok">{t('overview.bridgeInstalled')}</span>
                )}
              </div>
              {bridgeMsg && status?.bridge?.installed && status.bridge.upToDate && (
                <div class="banner small">{bridgeMsg}</div>
              )}
              {instances.length === 0 ? (
                <div class="stack">
                  <p class="muted" style={{ margin: 0 }}>{t('overview.noInstancesHint')}</p>
                  <div class="row" style={{ flexWrap: 'wrap' }}>
                    <button class="primary" onClick={() => setActiveNav('doctor')}>{t('overview.btnDoctor')}</button>
                    <button onClick={() => setActiveNav('store')}>{t('overview.btnStore')}</button>
                    <button onClick={() => setActiveNav('mpvconf')}>{t('overview.btnMpvConf')}</button>
                  </div>
                </div>
              ) : (
                <div class="stack">
                  {instances.map((inst) => (
                    <div key={inst.instanceId} class="card row between" style={{ background: '#11151e' }}>
                      <div>
                        <strong>{inst.displayName}</strong>
                        <div class="small muted">{t('overview.instanceMeta', { pid: inst.mpvPid, id: inst.instanceId })}</div>
                      </div>
                      <div class="row">
                        {(inst.extensions || []).filter((e) => e.capabilities?.adminSchema).map((ext) => (
                          <button
                            key={ext.pluginId}
                            class="primary"
                            onClick={() => {
                              setSelectedInstanceId(inst.instanceId);
                              setActiveNav(`ext:${ext.pluginId}`);
                            }}
                          >
                            {t('overview.tuneExt', { name: ext.displayName })}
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
            : <div class="card muted">{t('admin.loadingDoctor')}</div>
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
              />
            )
            : <div class="card muted">{t('admin.loadingMpvConf')}</div>
        )}

        {activeNav === 'store' && (
          StorePanelComp
            ? <StorePanelComp storeProgress={storeProgress} storeVersion={storeVersion} />
            : <div class="card muted">{t('admin.loadingStore')}</div>
        )}

        {activeNav.startsWith('ext:') && (
          activeInstance && selectedExt
            ? (
              ExtPanelComp
                ? <ExtPanelComp instanceId={activeInstance.instanceId} ext={selectedExt} />
                : <div class="card muted">{t('admin.loadingExt')}</div>
            )
            : (
              <div class="card stack">
                <strong>{t('admin.extOfflineTitle')}</strong>
                <div class="small muted">{t('admin.extOfflineDesc')}</div>
                <div>
                  <button class="primary" onClick={() => setActiveNav('overview')}>{t('admin.backOverview')}</button>
                </div>
              </div>
            )
        )}
      </main>
    </div>
  );
}
