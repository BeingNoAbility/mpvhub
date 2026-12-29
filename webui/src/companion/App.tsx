import { useCallback, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import type { EmptyState } from '../shared/types';
import { CompanionHeader } from './CompanionHeader';
import {
  type CompanionManifest,
  type ExtState,
  type FeedEntry,
  KNOWN_PRIMITIVES,
  type ManifestTab,
} from './companionTypes';
import { ExtControlsBrowserView } from './ExtControlsBrowserView';
import { ExtFeedView } from './ExtFeedView';
import { MiniRemoteBar } from './MiniRemoteBar';
import { PairingView } from './PairingView';
import {
  createCompanionTabControls,
  useCompanionDocumentTitle,
  useCompanionExtManifest,
  useCompanionLocaleRefresh,
} from './useCompanionEffects';
import { useCompanionSession } from './useCompanionSession';
import { useExtData } from './useExtData';

function CompanionActiveView({
  session,
  extData,
  manifest,
  activeTab,
  activeTabId,
  extState,
  selectedEntry,
  actionErr,
  actionMsg,
  seekResetTick,
  detailReqSeqRef,
  browseReqSeqRef,
  draggingUntilRef,
  onSelectWindow,
  onSelectExt,
  onSwitchTab,
  onSwitchToTabId,
  onSelectEntry,
  onExitDetail,
  onSetActionErr,
  onSetActionMsg,
  onEmptyAction,
  onApplyRevisionedState,
}: {
  session: ReturnType<typeof useCompanionSession>;
  extData: ReturnType<typeof useExtData>;
  manifest: CompanionManifest | null;
  activeTab: ManifestTab | null;
  activeTabId: string;
  extState: ExtState;
  selectedEntry: FeedEntry | null;
  actionErr: string;
  actionMsg: string;
  seekResetTick: number;
  detailReqSeqRef: { current: number };
  browseReqSeqRef: { current: number };
  draggingUntilRef: { current: number };
  onSelectWindow: (instanceId: string) => void;
  onSelectExt: (pluginId: string) => void;
  onSwitchTab: (tab: ManifestTab) => void;
  onSwitchToTabId: (tabId: string) => void;
  onSelectEntry: (entry: FeedEntry) => void;
  onExitDetail: () => void;
  onSetActionErr: (msg: string) => void;
  onSetActionMsg: (msg: string) => void;
  onEmptyAction: (es?: EmptyState) => void;
  onApplyRevisionedState: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void;
}) {
  const { t } = useI18n();
  return (
    <div
      style={{
        maxWidth: '720px',
        margin: '0 auto',
        padding: '12px 12px calc(156px + env(safe-area-inset-bottom))',
      }}
      class="stack"
    >
      <CompanionHeader
        instances={session.instances}
        selectedId={session.selectedId}
        offlineReading={session.offlineReading}
        hasSelectedEntry={Boolean(selectedEntry)}
        instanceExts={session.instanceExts}
        activeExt={session.activeExt}
        manifest={manifest}
        activeTabId={activeTabId}
        sseErr={session.sseErr}
        actionErr={actionErr}
        actionMsg={actionMsg}
        onSelectWindow={onSelectWindow}
        onSelectExt={onSelectExt}
        onSwitchTab={onSwitchTab}
        onReconnectSse={session.connectSSE}
        onSetActionErr={onSetActionErr}
        onSetActionMsg={onSetActionMsg}
        onSwitchActiveOffline={() => {
          session.setOfflineReading(false);
          onExitDetail();
          if (session.instances[0]) session.setSelectedId(session.instances[0].instanceId);
        }}
      />

      {session.instances.length === 0 && !selectedEntry && !session.offlineReading && (
        <div class="card small muted">{t('comp.noWindowsHint')}</div>
      )}

      {session.activeInstance && session.instanceExts.length === 0 && !selectedEntry && (
        <div class="card small muted">{t('comp.noExtHint')}</div>
      )}

      <ExtFeedView
        extBase={session.extBase}
        activeTab={activeTab}
        selectedEntry={selectedEntry}
        feedData={extData.feedData}
        sortMode={extData.sortMode}
        loadingPolls={extData.loadingPolls}
        detailReqSeqRef={detailReqSeqRef}
        onSetSortMode={extData.setSortMode}
        onSetLoadingPolls={extData.setLoadingPolls}
        onLoadFeed={extData.loadFeed}
        onSelectEntry={onSelectEntry}
        onExitDetail={onExitDetail}
        onActionErr={onSetActionErr}
        onEmptyAction={onEmptyAction}
        onExtAction={extData.sendExtAction}
      />

      {!selectedEntry &&
        activeTab &&
        (activeTab.primitive === 'controls' || activeTab.primitive === 'browser') && (
          <ExtControlsBrowserView
            extBase={session.extBase}
            activeTab={activeTab}
            extState={extState}
            browseSpec={extData.browseSpec}
            browseQuery={extData.browseQuery}
            breadcrumbs={extData.breadcrumbs}
            browseData={extData.browseData}
            loadingPolls={extData.loadingPolls}
            busyActionKey={extData.busyActionKey}
            onQueueTune={extData.queueExtTune}
            onExtAction={extData.sendExtAction}
            onSelectBrowseTarget={(targetId) => {
              browseReqSeqRef.current += 1;
              extData.setBrowseTarget(targetId);
              extData.setBrowseQuery('');
              extData.setBreadcrumbs([]);
              extData.setBrowseData(null);
            }}
            onSetBrowseQuery={extData.setBrowseQuery}
            onSetBreadcrumbs={extData.setBreadcrumbs}
            onClearBrowseData={() => extData.setBrowseData(null)}
            onLoadBrowse={extData.loadBrowse}
            onRefreshCurrentTab={extData.refreshCurrentTab}
            onApplyRevisionedState={onApplyRevisionedState}
            onActionErr={onSetActionErr}
            onActionMsg={onSetActionMsg}
            onEmptyAction={onEmptyAction}
            onSwitchToTabId={onSwitchToTabId}
          />
        )}

      {!selectedEntry && activeTab && !KNOWN_PRIMITIVES.has(activeTab.primitive) && (
        <div class="card small muted">
          {t('comp.unsupportedPrimitive', { primitive: activeTab.primitive })}
        </div>
      )}

      {session.mpvState && !session.offlineReading && (
        <MiniRemoteBar
          selectedId={session.selectedId}
          extBase={session.extBase}
          seekResetTick={seekResetTick}
          mpvState={session.mpvState}
          manifest={manifest}
          extState={extState}
          draggingUntilRef={draggingUntilRef}
          onMpvState={session.setMpvState}
          onActionErr={onSetActionErr}
          onExtAction={extData.sendExtAction}
        />
      )}
    </div>
  );
}

export function App() {
  const { locale, t } = useI18n();
  const [actionErr, setActionErr] = useState('');
  const [actionMsg, setActionMsg] = useState('');
  const [selectedExtId, setSelectedExtId] = useState('');
  const [seekResetTick, setSeekResetTick] = useState(0);
  const [extState, setExtState] = useState<ExtState>({});
  const [manifest, setManifest] = useState<CompanionManifest | null>(null);
  const [activeTabId, setActiveTabId] = useState('');
  const [selectedEntry, setSelectedEntry] = useState<FeedEntry | null>(null);

  const selectedEntryRef = useRef<FeedEntry | null>(null);
  selectedEntryRef.current = selectedEntry;
  const activeTabIdRef = useRef('');
  activeTabIdRef.current = activeTabId;
  const lastStateRevRef = useRef(-1);
  const draggingUntilRef = useRef(0);
  const refreshTabRef = useRef<() => void>(() => {});
  const localeRefreshRef = useRef<() => void>(() => {});
  const feedReqSeqRef = useRef(0);
  const browseReqSeqRef = useRef(0);
  const detailReqSeqRef = useRef(0);

  const applyRevisionedState = useCallback(
    (revision: number | undefined, nextState: ExtState, isPatch = false) => {
      if (typeof revision === 'number') {
        if (revision < lastStateRevRef.current) return;
        lastStateRevRef.current = revision;
      }
      if (isPatch) setExtState((prev) => ({ ...prev, ...nextState }));
      else setExtState(nextState || {});
    },
    [],
  );

  const session = useCompanionSession({
    selectedExtId,
    setSelectedExtId,
    selectedEntryRef,
    activeTabIdRef,
    draggingUntilRef,
    refreshTabRef,
    onApplyRevisionedState: applyRevisionedState,
    onUnauthorizedReset: () => {
      setExtState({});
      setManifest(null);
      setSelectedEntry(null);
    },
  });

  useCompanionDocumentTitle(
    locale,
    session.auth,
    session.offlineReading,
    session.mpvState?.mediaTitle,
    session.mpvState?.displayName,
    session.activeInstance?.displayName,
  );

  const manifestReady = Boolean(
    manifest && session.activeExt && manifest.pluginId === session.activeExt.pluginId,
  );
  const activeTab = manifestReady ? manifest?.tabs.find((tb) => tb.id === activeTabId) || null : null;

  const extData = useExtData({
    extBase: session.extBase,
    offlineReading: session.offlineReading,
    manifestReady,
    activeTab,
    feedReqSeqRef,
    browseReqSeqRef,
    draggingUntilRef,
    applyRevisionedState,
    setExtState,
    setActionErr,
    setActionMsg,
  });

  refreshTabRef.current = () => {
    void extData.refreshCurrentTab();
  };
  localeRefreshRef.current = () => {
    extData.refreshForLocale();
  };

  useCompanionExtManifest({
    extBase: session.extBase,
    hasManifest: session.activeExt?.companionManifest,
    lastStateRevRef,
    feedReqSeqRef,
    browseReqSeqRef,
    detailReqSeqRef,
    resetForExtSwitch: extData.resetForExtSwitch,
    setSortMode: extData.setSortMode,
    setBrowseTarget: extData.setBrowseTarget,
    setManifest,
    setExtState,
    setActiveTabId,
    setSelectedEntry,
    setActionMsg,
    setActionErr,
  });

  useCompanionLocaleRefresh(
    locale,
    session,
    draggingUntilRef,
    localeRefreshRef,
    applyRevisionedState,
    setActionMsg,
    setManifest,
    setActiveTabId,
  );

  const { switchTab, handleEmptyAction, exitDetailView, handleSelectWindow } = createCompanionTabControls({
    manifest,
    activeTabId,
    session,
    extData,
    feedReqSeqRef,
    browseReqSeqRef,
    detailReqSeqRef,
    setActiveTabId,
    setSelectedEntry,
    setManifest,
    setExtState,
    setSeekResetTick,
  });

  if (session.auth === 'loading')
    return (
      <div style={{ padding: '40px', textAlign: 'center' }} class="muted">
        {t('comp.connecting')}
      </div>
    );
  if (session.auth === 'pair')
    return (
      <PairingView
        pairErr={session.pairErr}
        onSetPairErr={session.setPairErr}
        onPaired={session.handlePaired}
      />
    );

  return (
    <CompanionActiveView
      session={session}
      extData={extData}
      manifest={manifest}
      activeTab={activeTab}
      activeTabId={activeTabId}
      extState={extState}
      selectedEntry={selectedEntry}
      actionErr={actionErr}
      actionMsg={actionMsg}
      seekResetTick={seekResetTick}
      detailReqSeqRef={detailReqSeqRef}
      browseReqSeqRef={browseReqSeqRef}
      draggingUntilRef={draggingUntilRef}
      onSelectWindow={handleSelectWindow}
      onSelectExt={setSelectedExtId}
      onSwitchTab={(tab) => switchTab(tab)}
      onSwitchToTabId={(tabId) => {
        const targetTab = manifest?.tabs.find((tb) => tb.id === tabId);
        if (targetTab) switchTab(targetTab);
        else setActiveTabId(tabId);
      }}
      onSelectEntry={setSelectedEntry}
      onExitDetail={exitDetailView}
      onSetActionErr={setActionErr}
      onSetActionMsg={setActionMsg}
      onEmptyAction={handleEmptyAction}
      onApplyRevisionedState={applyRevisionedState}
    />
  );
}
