import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import type { ExtensionDecl, PublicInstance } from '../shared/types';
import {
  AdminAuthGate,
  type AdminStatus,
  type AuthState,
  type BridgeStatus,
  bindAdminSessionLifecycle,
  createAdminEventSource,
  type ExtEventState,
  ExtOfflineFallback,
  LazyPanelFallback,
  type LazyPanelKey,
  type NavKey,
  PanelErrorBoundary,
  useLazyAdminPanels,
} from './AdminAuthGate';
import { AdminSidebar } from './AdminSidebar';
import { adminPost } from './api';
import { CompanionPanel } from './CompanionPanel';
import { ActiveWindowsBar, HomeDashboard } from './HomeDashboard';
import type { PreviewStatus } from './MpvConfPanel';
import type { EnvInfo } from './SettingsPanel';
import type { StoreProgress } from './StorePanel';

function mergeCapabilitiesPatch(
  prev: AdminStatus['capabilities'],
  mpvFound: boolean,
  ver?: string,
  optCount?: number,
  clearCapsOnMissing = false,
): AdminStatus['capabilities'] {
  if (clearCapsOnMissing && !mpvFound) return null;
  if (!ver && !optCount) return prev;
  return {
    ...(prev || {}),
    ...(ver ? { version: ver } : {}),
    ...(optCount ? { optionCount: optCount } : {}),
  };
}

function mergeEnvStatusPatch(
  prev: AdminStatus | null,
  nextEnv: EnvInfo,
  ver?: string,
  nextBridge?: unknown,
  optCount?: number,
  clearCapsOnMissing = false,
): AdminStatus | null {
  if (!prev) return prev;
  return {
    ...prev,
    env: nextEnv,
    mpvConfigDir: nextEnv.configDir || prev.mpvConfigDir,
    bridge: (nextBridge as BridgeStatus | undefined) ?? prev.bridge,
    capabilities: mergeCapabilitiesPatch(
      prev.capabilities,
      nextEnv.mpvFound,
      ver,
      optCount,
      clearCapsOnMissing,
    ),
  };
}

function AdminPanelRouter(p: {
  activeNav: NavKey;
  status: AdminStatus | null;
  instances: PublicInstance[];
  activeInstance: PublicInstance | null;
  selectedExt: ExtensionDecl | null;
  selectedExtId: string;
  telemetry: PreviewStatus | null;
  storeProgress: StoreProgress | null;
  storeVersion: number;
  inputConfVersion: number;
  lastExtEvent: ExtEventState | null;
  pendingFix: { options: Record<string, string>; reason: string } | null;
  pendingStorePkg: { pkgId: string; tab?: 'ext' | 'settings' | 'shortcuts'; seq: number } | null;
  panels: ReturnType<typeof useLazyAdminPanels>;
  onCompanionStatus: (next: AdminStatus['companion']) => void;
  onProposeFix: (options: Record<string, string>, reason: string) => void;
  onClearPendingFix: () => void;
  onClearPendingStorePkg: () => void;
  onOpenStorePkg: (pkgId: string, tab: 'ext' | 'settings' | 'shortcuts') => void;
  onNavigate: (nav: NavKey) => void;
  onQuit: () => void;
  onSettingsSaved: (nextEnv: EnvInfo, ver?: string, nextBridge?: unknown, optCount?: number) => void;
  onRetryPanel: (key: LazyPanelKey) => void;
}) {
  const { activeNav, panels } = p;
  if (activeNav === 'companion') {
    return <CompanionPanel status={p.status?.companion || null} onStatusChange={p.onCompanionStatus} />;
  }
  if (activeNav === 'doctor') {
    return panels.DoctorPanelComp ? (
      <panels.DoctorPanelComp onProposeFix={p.onProposeFix} />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.doctor}
        loadingKey="admin.loadingDoctor"
        onRetry={() => p.onRetryPanel('doctor')}
      />
    );
  }
  if (activeNav === 'mpvconf') {
    return panels.MpvConfPanelComp ? (
      <panels.MpvConfPanelComp
        instances={p.instances}
        activeInstance={p.activeInstance}
        telemetry={p.telemetry}
        pendingFix={p.pendingFix}
        onClearPendingFix={p.onClearPendingFix}
        onOpenStore={() => p.onNavigate('store')}
        onOpenDoctor={() => p.onNavigate('doctor')}
      />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.mpvconf}
        loadingKey="admin.loadingMpvConf"
        onRetry={() => p.onRetryPanel('mpvconf')}
      />
    );
  }
  if (activeNav === 'shortcuts') {
    return panels.InputConfPanelComp ? (
      <panels.InputConfPanelComp
        instances={p.instances}
        activeInstance={p.activeInstance}
        inputConfVersion={p.inputConfVersion}
        onOpenStorePkg={p.onOpenStorePkg}
        onOpenSettings={() => p.onNavigate('settings')}
      />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.shortcuts}
        loadingKey="admin.loadingInputConf"
        onRetry={() => p.onRetryPanel('shortcuts')}
      />
    );
  }
  if (activeNav === 'store') {
    return panels.StorePanelComp ? (
      <panels.StorePanelComp
        storeProgress={p.storeProgress}
        storeVersion={p.storeVersion}
        mpvVersion={p.status?.capabilities?.version}
        instances={p.instances}
        activeInstance={p.activeInstance}
        lastExtEvent={p.lastExtEvent}
        initialConfigPkg={p.pendingStorePkg}
        onClearInitialConfigPkg={p.onClearPendingStorePkg}
        onOpenSettings={() => p.onNavigate('settings')}
        onApplyOptions={p.onProposeFix}
      />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.store}
        loadingKey="admin.loadingStore"
        onRetry={() => p.onRetryPanel('store')}
      />
    );
  }
  if (activeNav === 'settings') {
    return panels.SettingsPanelComp ? (
      <panels.SettingsPanelComp onQuitStudio={p.onQuit} onSettingsSaved={p.onSettingsSaved} />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.settings}
        loadingKey="admin.loadingSettings"
        onRetry={() => p.onRetryPanel('settings')}
      />
    );
  }
  if (activeNav.startsWith('ext:')) {
    if (!p.activeInstance || !p.selectedExt) {
      return (
        <ExtOfflineFallback
          selectedExtId={p.selectedExtId}
          onOpenOffline={(pkgId) => p.onOpenStorePkg(pkgId, 'ext')}
          onBackOverview={() => p.onNavigate('overview')}
        />
      );
    }
    const ext = p.selectedExt;
    return panels.ExtPanelComp ? (
      <panels.ExtPanelComp
        instanceId={p.activeInstance.instanceId}
        ext={ext}
        mode="live"
        hasRunningWindows={p.instances.length > 0}
        extEvent={p.lastExtEvent}
        onOpenBridgeSettings={() => p.onOpenStorePkg(ext.pluginId, 'settings')}
      />
    ) : (
      <LazyPanelFallback
        error={panels.panelLoadErrors.ext}
        loadingKey="admin.loadingExt"
        onRetry={() => p.onRetryPanel('ext')}
      />
    );
  }
  return null;
}

export function App() {
  const { t } = useI18n();
  const [authState, setAuthState] = useState<AuthState>('loading');
  const [status, setStatus] = useState<AdminStatus | null>(null);
  const [activeNav, setActiveNav] = useState<NavKey>('overview');
  const [selectedInstanceId, setSelectedInstanceId] = useState<string>('');
  const [sseBanner, setSseBanner] = useState<string>('');
  const [manualWizardOpen, setManualWizardOpen] = useState(false);
  const [shutdownDone, setShutdownDone] = useState(false);
  const [quitting, setQuitting] = useState(false);
  const [telemetry, setTelemetry] = useState<PreviewStatus | null>(null);
  const [storeProgress, setStoreProgress] = useState<StoreProgress | null>(null);
  const [storeVersion, setStoreVersion] = useState<number>(0);
  const [inputConfVersion, setInputConfVersion] = useState<number>(0);
  const [lastExtEvent, setLastExtEvent] = useState<ExtEventState | null>(null);
  const extEvSeqRef = useRef(0);
  const [pendingFix, setPendingFix] = useState<{ options: Record<string, string>; reason: string } | null>(
    null,
  );
  const [pendingStorePkg, setPendingStorePkg] = useState<{
    pkgId: string;
    tab?: 'ext' | 'settings' | 'shortcuts';
    seq: number;
  } | null>(null);
  const esRef = useRef<EventSource | null>(null);
  const shutdownRef = useRef(false);

  const panels = useLazyAdminPanels(activeNav);

  const closeSSE = useCallback(() => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
  }, []);

  const connectSSE = useCallback(() => {
    closeSSE();
    esRef.current = createAdminEventSource({
      isShutdown: () => shutdownRef.current,
      onSnapshot: (payload) => setStatus(payload),
      onInstancesChanged: (list) => setStatus((prev) => (prev ? { ...prev, instances: list } : prev)),
      onCompanionStatus: (companion) => setStatus((prev) => (prev ? { ...prev, companion } : prev)),
      onTelemetry: (payload) => setTelemetry(payload),
      onStoreProgress: (payload) => setStoreProgress(payload),
      onStoreChanged: () => setStoreVersion((v) => v + 1),
      onInputConfUpdated: () => setInputConfVersion((v) => v + 1),
      onExtEvent: (ev) => setLastExtEvent({ ...ev, seq: ++extEvSeqRef.current }),
      onSettingsChanged: (patch) =>
        setStatus((prev) =>
          prev
            ? {
                ...prev,
                env: patch.env ?? prev.env,
                capabilities: patch.capabilities ?? prev.capabilities,
                bridge: patch.bridge ?? prev.bridge,
                mpvConfigDir: patch.mpvConfigDir ?? prev.mpvConfigDir,
              }
            : prev,
        ),
      onServerShutdown: () => {
        shutdownRef.current = true;
        esRef.current = null;
        setShutdownDone(true);
      },
      onBanner: (msg) => {
        if (msg) esRef.current = null;
        setSseBanner(msg);
      },
    });
  }, [closeSSE]);

  useEffect(
    () =>
      bindAdminSessionLifecycle({
        onCloseSSE: closeSSE,
        onConnectSSE: connectSSE,
        onAuthState: setAuthState,
        onStatus: setStatus,
      }),
    [closeSSE, connectSSE],
  );

  const instances = status?.instances || [];
  const activeInstance = useMemo(() => {
    if (instances.length === 0) return null;
    return instances.find((i) => i.instanceId === selectedInstanceId) ?? instances[0] ?? null;
  }, [instances, selectedInstanceId]);

  const activeInstanceId = activeInstance?.instanceId;
  useEffect(() => {
    if (activeInstanceId && activeInstanceId !== selectedInstanceId) {
      setSelectedInstanceId(activeInstanceId);
    }
  }, [activeInstanceId, selectedInstanceId]);

  if (shutdownDone || authState !== 'ready') {
    return <AdminAuthGate shutdownDone={shutdownDone} authState={authState} />;
  }

  const activeExtensions = (activeInstance?.extensions || []).filter((e) => e.capabilities?.adminSchema);
  const selectedExtId = activeNav.startsWith('ext:') ? activeNav.slice(4) : '';
  const selectedExt = activeExtensions.find((e) => e.pluginId === selectedExtId) || null;

  const quitStudio = async () => {
    if (quitting) return;
    const confirmMsg = status?.companion?.running ? t('admin.quitConfirmCompanion') : t('admin.quitConfirm');
    if (!window.confirm(confirmMsg)) return;
    setQuitting(true);
    shutdownRef.current = true;
    try {
      await adminPost('/api/admin/shutdown', {});
    } catch {
      /* server may close immediately */
    }
    closeSSE();
    setShutdownDone(true);
  };

  const applyEnvStatusPatch = (
    nextEnv: EnvInfo,
    ver?: string,
    nextBridge?: unknown,
    optCount?: number,
    clearCapsOnMissing = false,
  ) => setStatus((prev) => mergeEnvStatusPatch(prev, nextEnv, ver, nextBridge, optCount, clearCapsOnMissing));

  const proposeMpvFix = (options: Record<string, string>, reason: string) => {
    setPendingFix({ options, reason });
    setActiveNav('mpvconf');
  };

  return (
    <div class="admin-shell">
      <AdminSidebar
        activeNav={activeNav}
        status={status}
        instancesCount={instances.length}
        activeExtensions={activeExtensions}
        quitting={quitting}
        onNavigate={setActiveNav}
        onQuit={() => void quitStudio()}
      />

      <main class="admin-main stack">
        {sseBanner && (
          <div class="banner err row between" role="alert">
            <span>{sseBanner}</span>
            <button type="button" onClick={connectSSE}>
              {t('common.retry')}
            </button>
          </div>
        )}

        <ActiveWindowsBar
          instances={instances}
          activeInstance={activeInstance}
          onSelectInstance={setSelectedInstanceId}
        />

        {activeNav === 'overview' && (
          <HomeDashboard
            status={status}
            instances={instances}
            manualWizardOpen={manualWizardOpen}
            onSetManualWizardOpen={setManualWizardOpen}
            onEnvUpdated={(nextEnv, ver, nextBridge, optCount) =>
              applyEnvStatusPatch(nextEnv, ver, nextBridge, optCount)
            }
            onBridgeUpdated={(bridge) => setStatus((prev) => (prev ? { ...prev, bridge } : prev))}
            onApplyPreset={proposeMpvFix}
            onNavigate={setActiveNav}
            onTuneExtension={(instanceId, pluginId) => {
              setSelectedInstanceId(instanceId);
              setActiveNav(`ext:${pluginId}`);
            }}
          />
        )}

        <PanelErrorBoundary
          resetKey={activeNav}
          retryLabel={t('common.retry')}
          formatError={(msg) => t('admin.panelLoadErr', { msg })}
        >
          <AdminPanelRouter
            activeNav={activeNav}
            status={status}
            instances={instances}
            activeInstance={activeInstance}
            selectedExt={selectedExt}
            selectedExtId={selectedExtId}
            telemetry={telemetry}
            storeProgress={storeProgress}
            storeVersion={storeVersion}
            inputConfVersion={inputConfVersion}
            lastExtEvent={lastExtEvent}
            pendingFix={pendingFix}
            pendingStorePkg={pendingStorePkg}
            panels={panels}
            onCompanionStatus={(next) => setStatus((prev) => (prev ? { ...prev, companion: next } : prev))}
            onProposeFix={proposeMpvFix}
            onClearPendingFix={() => setPendingFix(null)}
            onClearPendingStorePkg={() => setPendingStorePkg(null)}
            onOpenStorePkg={(pkgId, tab) => {
              setPendingStorePkg({ pkgId, tab, seq: Date.now() });
              setActiveNav('store');
            }}
            onNavigate={setActiveNav}
            onQuit={() => void quitStudio()}
            onSettingsSaved={(nextEnv, ver, nextBridge, optCount) =>
              applyEnvStatusPatch(nextEnv, ver, nextBridge, optCount, true)
            }
            onRetryPanel={panels.retryLazyPanel}
          />
        </PanelErrorBoundary>
      </main>
    </div>
  );
}
