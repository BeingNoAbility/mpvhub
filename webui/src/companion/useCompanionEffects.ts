import { useEffect, useRef } from 'preact/hooks';
import { translate } from '../i18n';
import type { EmptyState } from '../shared/types';
import { compGet } from './api';
import type {
  CompanionManifest,
  CompanionStateEnvelope,
  ExtState,
  FeedEntry,
  ManifestTab,
} from './companionTypes';
import type { useCompanionSession } from './useCompanionSession';
import type { useExtData } from './useExtData';

export function resolveNextBrowseTarget(
  tab: ManifestTab,
  curTarget: string,
  preferredTargetId?: string,
): string {
  if (tab.primitive !== 'browser') return curTarget;
  const targets = tab.targets || [];
  if (targets.length === 0) return '';
  if (preferredTargetId && targets.some((tg) => tg.id === preferredTargetId)) return preferredTargetId;
  if (targets.some((tg) => tg.id === curTarget)) return curTarget;
  return targets[0]?.id ?? '';
}

export function useCompanionDocumentTitle(
  locale: string,
  auth: string,
  offlineReading: boolean,
  mediaTitle?: string,
  mpvDisplayName?: string,
  instDisplayName?: string,
) {
  useEffect(() => {
    if (typeof document === 'undefined') return;
    if (document.documentElement) {
      document.documentElement.lang = locale;
    }
    const baseTitle = translate('comp.pageTitle', undefined, locale);
    const activeTitle =
      auth === 'ready' && !offlineReading
        ? (mediaTitle || mpvDisplayName || instDisplayName || '').trim()
        : '';
    document.title = activeTitle ? `${activeTitle} · ${baseTitle}` : baseTitle;
  }, [locale, auth, offlineReading, mediaTitle, mpvDisplayName, instDisplayName]);
}

export function useCompanionLocaleRefresh(
  locale: string,
  session: ReturnType<typeof useCompanionSession>,
  draggingUntilRef: { current: number },
  localeRefreshRef: { current: () => void },
  applyRevisionedState: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void,
  setActionMsg: (msg: string) => void,
  setManifest: (m: CompanionManifest | null) => void,
  setActiveTabId: (updater: string | ((cur: string) => string)) => void,
) {
  const prevLocaleRef = useRef(locale);
  const localeSessionRef = useRef(session);
  localeSessionRef.current = session;
  useEffect(() => {
    if (prevLocaleRef.current === locale) return;
    prevLocaleRef.current = locale;
    setActionMsg('');
    const cur = localeSessionRef.current;
    if (cur.auth !== 'ready' || cur.offlineReading || !cur.extBase) return;
    let alive = true;
    if (cur.activeExt?.companionManifest) {
      void compGet<CompanionManifest>(`${cur.extBase}/ext/v1/companion/manifest`)
        .then((m) => {
          if (!alive) return;
          setManifest(m);
          setActiveTabId((id) => (m.tabs.some((tb) => tb.id === id) ? id : m.tabs[0]?.id || ''));
        })
        .catch(() => {
          /* keep existing manifest during transient locale refresh failure */
        });
    }
    if (cur.activeExt?.companionState && Date.now() >= draggingUntilRef.current) {
      void compGet<CompanionStateEnvelope>(`${cur.extBase}/ext/v1/companion/state`)
        .then((env) => {
          if (alive && Date.now() >= draggingUntilRef.current && env && typeof env.state === 'object') {
            applyRevisionedState(env.revision, env.state, false);
          }
        })
        .catch(() => {
          /* keep existing state during transient locale refresh failure */
        });
    }
    localeRefreshRef.current();
    return () => {
      alive = false;
    };
  }, [
    locale,
    applyRevisionedState,
    draggingUntilRef,
    localeRefreshRef,
    setActionMsg,
    setManifest,
    setActiveTabId,
  ]);
}

export function useCompanionExtManifest(opts: {
  extBase: string;
  hasManifest?: boolean;
  lastStateRevRef: { current: number };
  feedReqSeqRef: { current: number };
  browseReqSeqRef: { current: number };
  detailReqSeqRef: { current: number };
  resetForExtSwitch: () => void;
  setSortMode: (m: string) => void;
  setBrowseTarget: (t: string) => void;
  setManifest: (m: CompanionManifest | null) => void;
  setExtState: (s: ExtState) => void;
  setActiveTabId: (id: string) => void;
  setSelectedEntry: (e: FeedEntry | null) => void;
  setActionMsg: (msg: string) => void;
  setActionErr: (msg: string) => void;
}) {
  const {
    extBase,
    hasManifest,
    lastStateRevRef,
    feedReqSeqRef,
    browseReqSeqRef,
    detailReqSeqRef,
    resetForExtSwitch,
    setSortMode,
    setBrowseTarget,
    setManifest,
    setExtState,
    setActiveTabId,
    setSelectedEntry,
    setActionMsg,
    setActionErr,
  } = opts;
  useEffect(() => {
    resetForExtSwitch();
    lastStateRevRef.current = -1;
    feedReqSeqRef.current += 1;
    browseReqSeqRef.current += 1;
    detailReqSeqRef.current += 1;
    setManifest(null);
    setExtState({});
    setActiveTabId('');
    setSelectedEntry(null);
    setActionMsg('');

    if (!extBase || !hasManifest) return;
    let alive = true;
    (async () => {
      try {
        const m = await compGet<CompanionManifest>(`${extBase}/ext/v1/companion/manifest`);
        if (!alive) return;
        setManifest(m);
        const nextTab = m.tabs[0] || null;
        setActiveTabId(nextTab?.id || '');
        setSortMode(nextTab?.sortOptions?.[0]?.value || '');
        const bTab = m.tabs.find((tb) => tb.primitive === 'browser');
        setBrowseTarget(bTab?.targets?.[0]?.id || '');
      } catch (e) {
        if (alive) setActionErr(translate('comp.manifestErr', { msg: (e as Error).message }));
      }
    })();
    return () => {
      alive = false;
    };
  }, [
    extBase,
    hasManifest,
    resetForExtSwitch,
    setSortMode,
    setBrowseTarget,
    lastStateRevRef,
    feedReqSeqRef,
    browseReqSeqRef,
    detailReqSeqRef,
    setManifest,
    setExtState,
    setActiveTabId,
    setSelectedEntry,
    setActionMsg,
    setActionErr,
  ]);
}

export function createCompanionTabControls(opts: {
  manifest: CompanionManifest | null;
  activeTabId: string;
  session: ReturnType<typeof useCompanionSession>;
  extData: ReturnType<typeof useExtData>;
  feedReqSeqRef: { current: number };
  browseReqSeqRef: { current: number };
  detailReqSeqRef: { current: number };
  setActiveTabId: (id: string) => void;
  setSelectedEntry: (e: FeedEntry | null) => void;
  setManifest: (m: CompanionManifest | null) => void;
  setExtState: (s: ExtState) => void;
  setSeekResetTick: (updater: (n: number) => number) => void;
}) {
  const { manifest, activeTabId, session, extData } = opts;

  const switchTab = (tab: ManifestTab, preferredTargetId?: string) => {
    const nextTarget = resolveNextBrowseTarget(tab, extData.browseTarget, preferredTargetId);
    const sameTab = tab.id === activeTabId;
    if (sameTab && (tab.primitive !== 'browser' || nextTarget === extData.browseTarget)) return;
    opts.feedReqSeqRef.current += 1;
    opts.browseReqSeqRef.current += 1;
    opts.detailReqSeqRef.current += 1;
    extData.setBrowseQuery('');
    extData.setBreadcrumbs([]);
    extData.setBrowseData(null);
    if (!sameTab) {
      extData.setFeedData(null);
      extData.setSortMode(tab.primitive === 'feed' ? tab.sortOptions?.[0]?.value || '' : '');
    }
    if (tab.primitive === 'browser') extData.setBrowseTarget(nextTarget);
    if (!sameTab) opts.setActiveTabId(tab.id);
  };

  const handleEmptyAction = (es?: EmptyState) => {
    const act = es?.action;
    if (!act) return;
    if (act.switchToTabId) {
      const tab = manifest?.tabs.find((tb) => tb.id === act.switchToTabId);
      if (tab) switchTab(tab, act.targetId);
    } else if (act.actionId) {
      void extData.sendExtAction(act.actionId);
    }
  };

  const exitDetailView = () => {
    opts.detailReqSeqRef.current += 1;
    opts.setSelectedEntry(null);
    if (!session.offlineReading) return;
    session.setOfflineReading(false);
    session.setMpvState(null);
    extData.clearViewBuffers();
    const nextId = session.instances[0]?.instanceId || '';
    session.setSelectedId(nextId);
    if (!nextId) {
      opts.setManifest(null);
      opts.setExtState({});
      opts.setActiveTabId('');
    }
  };

  const handleSelectWindow = (instanceId: string) => {
    opts.detailReqSeqRef.current += 1;
    opts.setSeekResetTick((n) => n + 1);
    session.setOfflineReading(false);
    opts.setSelectedEntry(null);
    session.setSelectedId(instanceId);
  };

  return { switchTab, handleEmptyAction, exitDetailView, handleSelectWindow };
}
