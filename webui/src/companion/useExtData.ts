import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { compGet, compPost } from './api';
import {
  type Breadcrumb,
  type BrowseResp,
  type ExtState,
  type FeedResp,
  MAX_LOADING_POLLS,
  type ManifestTab,
  mergeUniqueById,
  resolveBrowseSpec,
} from './companionTypes';

export interface UseExtDataOpts {
  extBase: string;
  offlineReading: boolean;
  manifestReady: boolean;
  activeTab: ManifestTab | null;
  feedReqSeqRef: { current: number };
  browseReqSeqRef: { current: number };
  draggingUntilRef: { current: number };
  applyRevisionedState: (revision: number | undefined, nextState: ExtState, isPatch?: boolean) => void;
  setExtState: (updater: ExtState | ((prev: ExtState) => ExtState)) => void;
  setActionErr: (msg: string) => void;
  setActionMsg: (msg: string) => void;
}

function buildFeedUrl(
  extBase: string,
  endpoint: string,
  sortMode: string,
  opts: { cursor?: string; refresh?: boolean },
): string {
  const qs = new URLSearchParams();
  if (sortMode) qs.set('sort', sortMode);
  if (opts.cursor) qs.set('cursor', opts.cursor);
  if (opts.refresh) qs.set('refresh', '1');
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return `${extBase}${endpoint}${suffix}`;
}

function buildBrowseUrl(
  extBase: string,
  endpoint: string,
  defaultTargetId: string,
  opts: { targetId?: string; q?: string; parentId?: string; cursor?: string },
): string {
  const qs = new URLSearchParams();
  const tg = opts.targetId ?? defaultTargetId;
  if (tg) qs.set('target', tg);
  if (opts.q) qs.set('q', opts.q);
  if (opts.parentId) qs.set('parentId', opts.parentId);
  if (opts.cursor) qs.set('cursor', opts.cursor);
  const suffix = qs.toString() ? `?${qs.toString()}` : '';
  return `${extBase}${endpoint}${suffix}`;
}

function useExtTuneQueue({
  extBase,
  draggingUntilRef,
  applyRevisionedState,
  setExtState,
  setActionErr,
}: Pick<
  UseExtDataOpts,
  'extBase' | 'draggingUntilRef' | 'applyRevisionedState' | 'setExtState' | 'setActionErr'
>) {
  const { t } = useI18n();
  const clientSeqRef = useRef(Date.now());
  const pendingTuneRef = useRef<Record<string, unknown>>({});
  const tuneTimerRef = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (tuneTimerRef.current !== null) window.clearTimeout(tuneTimerRef.current);
    },
    [],
  );

  const flushExtTune = async () => {
    if (!extBase) return;
    const patch = { ...pendingTuneRef.current };
    if (Object.keys(patch).length === 0) return;
    pendingTuneRef.current = {};
    const seq = ++clientSeqRef.current;
    try {
      const res = await compPost<{ stale?: boolean; revision?: number; state?: ExtState }>(
        `${extBase}/ext/v1/companion/tune`,
        { ...patch, clientSeq: seq },
      );
      if (
        !res.stale &&
        res.state &&
        seq === clientSeqRef.current &&
        Object.keys(pendingTuneRef.current).length === 0
      ) {
        applyRevisionedState(res.revision, res.state, false);
      }
    } catch (e) {
      setActionErr(t('comp.tuneErr', { msg: (e as Error).message }));
    }
  };

  const queueExtTune = (patch: Record<string, unknown>, immediate = false) => {
    draggingUntilRef.current = Date.now() + 800;
    setExtState((prev) => ({ ...prev, ...patch }));
    pendingTuneRef.current = { ...pendingTuneRef.current, ...patch };
    if (immediate) {
      if (tuneTimerRef.current !== null) {
        window.clearTimeout(tuneTimerRef.current);
        tuneTimerRef.current = null;
      }
      void flushExtTune();
      return;
    }
    if (tuneTimerRef.current === null) {
      tuneTimerRef.current = window.setTimeout(() => {
        tuneTimerRef.current = null;
        void flushExtTune();
      }, 100);
    }
  };

  const resetTuneQueue = useCallback(() => {
    if (tuneTimerRef.current !== null) {
      window.clearTimeout(tuneTimerRef.current);
      tuneTimerRef.current = null;
    }
    pendingTuneRef.current = {};
    clientSeqRef.current += 1;
  }, []);

  return { queueExtTune, resetTuneQueue };
}

function useExtTabLoaders(opts: {
  extBase: string;
  offlineReading: boolean;
  manifestReady: boolean;
  activeTab: ManifestTab | null;
  sortMode: string;
  browseTargetId: string;
  browseInitialLoad: boolean;
  feedData: FeedResp | null;
  browseData: BrowseResp | null;
  loadingPolls: number;
  feedReqSeqRef: { current: number };
  browseReqSeqRef: { current: number };
  breadcrumbsRef: { current: Breadcrumb[] };
  browseQueryRef: { current: string };
  setSortMode: (m: string) => void;
  setFeedData: (next: FeedResp | null | ((prev: FeedResp | null) => FeedResp | null)) => void;
  setBrowseData: (next: BrowseResp | null | ((prev: BrowseResp | null) => BrowseResp | null)) => void;
  setBreadcrumbs: (b: Breadcrumb[]) => void;
  setLoadingPolls: (next: number | ((n: number) => number)) => void;
  setActionErr: (msg: string) => void;
}) {
  const {
    extBase,
    offlineReading,
    manifestReady,
    activeTab,
    sortMode,
    browseTargetId,
    browseInitialLoad,
    feedData,
    browseData,
    loadingPolls,
    feedReqSeqRef,
    browseReqSeqRef,
    breadcrumbsRef,
    browseQueryRef,
    setSortMode,
    setFeedData,
    setBrowseData,
    setBreadcrumbs,
    setLoadingPolls,
    setActionErr,
  } = opts;
  const feedEndpoint = activeTab?.endpoint;
  const browseEndpoint = activeTab?.browseEndpoint;

  const loadFeed = useCallback(
    async (loadOpts: { cursor?: string; refresh?: boolean } = {}) => {
      if (!extBase || !feedEndpoint) return;
      const seq = ++feedReqSeqRef.current;
      setActionErr('');
      try {
        const data = await compGet<FeedResp>(buildFeedUrl(extBase, feedEndpoint, sortMode, loadOpts));
        if (seq !== feedReqSeqRef.current) return;
        if (!loadOpts.cursor) setFeedData(data);
        else
          setFeedData((prev) =>
            prev ? { ...data, items: mergeUniqueById(prev.items, data.items || []) } : data,
          );
        if (data.status !== 'loading') setLoadingPolls(0);
      } catch (e) {
        if (seq !== feedReqSeqRef.current) return;
        setFeedData({ status: 'error', error: (e as Error).message, items: [] });
      }
    },
    [extBase, feedEndpoint, sortMode, feedReqSeqRef, setActionErr, setFeedData, setLoadingPolls],
  );

  const loadBrowse = useCallback(
    async (loadOpts: { targetId?: string; q?: string; parentId?: string; cursor?: string }) => {
      if (!extBase || !browseEndpoint) return;
      const seq = ++browseReqSeqRef.current;
      setActionErr('');
      try {
        const res = await compGet<BrowseResp>(
          buildBrowseUrl(extBase, browseEndpoint, browseTargetId, loadOpts),
        );
        if (seq !== browseReqSeqRef.current) return;
        if (!loadOpts.cursor) setBrowseData(res);
        else
          setBrowseData((prev) =>
            prev ? { ...res, items: mergeUniqueById(prev.items, res.items || []) } : res,
          );
        if (res.status !== 'loading') setLoadingPolls(0);
      } catch (e) {
        if (seq !== browseReqSeqRef.current) return;
        setBrowseData({ status: 'error', error: (e as Error).message, items: [] });
      }
    },
    [extBase, browseEndpoint, browseTargetId, browseReqSeqRef, setActionErr, setBrowseData, setLoadingPolls],
  );

  useEffect(() => {
    if (!manifestReady || !activeTab || offlineReading) return;
    setLoadingPolls(0);
    if (activeTab.primitive === 'feed') {
      const firstSort = activeTab.sortOptions?.[0];
      if (firstSort && !activeTab.sortOptions?.some((s) => s.value === sortMode)) {
        setSortMode(firstSort.value);
        return;
      }
      void loadFeed({});
    } else if (activeTab.primitive === 'browser') {
      setBreadcrumbs([]);
      if (browseInitialLoad) void loadBrowse({ targetId: browseTargetId });
      else {
        browseReqSeqRef.current += 1;
        setBrowseData(null);
      }
    }
  }, [
    manifestReady,
    activeTab,
    browseTargetId,
    browseInitialLoad,
    sortMode,
    offlineReading,
    loadFeed,
    loadBrowse,
    browseReqSeqRef,
    setBreadcrumbs,
    setBrowseData,
    setLoadingPolls,
    setSortMode,
  ]);

  const activePrimitive = activeTab?.primitive;
  useEffect(() => {
    if (feedData?.status !== 'loading' && browseData?.status !== 'loading') return;
    if (loadingPolls >= MAX_LOADING_POLLS) return;
    const timer = window.setTimeout(() => {
      setLoadingPolls((n) => n + 1);
      if (activePrimitive === 'feed') void loadFeed({});
      if (activePrimitive === 'browser') {
        const curCrumbs = breadcrumbsRef.current;
        const parent = curCrumbs[curCrumbs.length - 1];
        void loadBrowse(
          parent ? { parentId: parent.id } : { targetId: browseTargetId, q: browseQueryRef.current.trim() },
        );
      }
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [
    feedData?.status,
    browseData?.status,
    activePrimitive,
    loadingPolls,
    loadFeed,
    loadBrowse,
    browseTargetId,
    breadcrumbsRef,
    browseQueryRef,
    setLoadingPolls,
  ]);

  return { loadFeed, loadBrowse };
}

export function useExtData({
  extBase,
  offlineReading,
  manifestReady,
  activeTab,
  feedReqSeqRef,
  browseReqSeqRef,
  draggingUntilRef,
  applyRevisionedState,
  setExtState,
  setActionErr,
  setActionMsg,
}: UseExtDataOpts) {
  const { t } = useI18n();
  const [busyActionKey, setBusyActionKey] = useState('');
  const [sortMode, setSortMode] = useState('');
  const [feedData, setFeedData] = useState<FeedResp | null>(null);
  const [loadingPolls, setLoadingPolls] = useState(0);
  const [browseTarget, setBrowseTarget] = useState('');
  const [browseQuery, setBrowseQuery] = useState('');
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [browseData, setBrowseData] = useState<BrowseResp | null>(null);

  const breadcrumbsRef = useRef(breadcrumbs);
  breadcrumbsRef.current = breadcrumbs;
  const browseQueryRef = useRef(browseQuery);
  browseQueryRef.current = browseQuery;

  const { queueExtTune, resetTuneQueue } = useExtTuneQueue({
    extBase,
    draggingUntilRef,
    applyRevisionedState,
    setExtState,
    setActionErr,
  });

  const browseSpec = resolveBrowseSpec(activeTab, browseTarget, t('comp.searchPlaceholder'));
  const browseTargetId = browseSpec.target?.id || '';

  const { loadFeed, loadBrowse } = useExtTabLoaders({
    extBase,
    offlineReading,
    manifestReady,
    activeTab,
    sortMode,
    browseTargetId,
    browseInitialLoad: browseSpec.initialLoad,
    feedData,
    browseData,
    loadingPolls,
    feedReqSeqRef,
    browseReqSeqRef,
    breadcrumbsRef,
    browseQueryRef,
    setSortMode,
    setFeedData,
    setBrowseData,
    setBreadcrumbs,
    setLoadingPolls,
    setActionErr,
  });

  const refreshCurrentTab = async () => {
    if (!activeTab || offlineReading) return;
    if (activeTab.primitive === 'browser') {
      const parent = breadcrumbs[breadcrumbs.length - 1];
      if (parent) await loadBrowse({ parentId: parent.id });
      else if (browseSpec.initialLoad || browseQuery.trim())
        await loadBrowse({ targetId: browseTargetId, q: browseQuery.trim() });
    } else if (activeTab.primitive === 'feed') {
      await loadFeed({ refresh: true });
    }
  };

  const refreshForLocale = () => {
    if (!activeTab || offlineReading) return;
    if (activeTab.primitive === 'feed') {
      void loadFeed({});
    } else if (activeTab.primitive === 'browser') {
      const parent = breadcrumbs[breadcrumbs.length - 1];
      if (parent) void loadBrowse({ parentId: parent.id });
      else if (browseSpec.initialLoad || browseQuery.trim() || browseData !== null) {
        void loadBrowse({ targetId: browseTargetId, q: browseQuery.trim() });
      }
    }
  };

  const sendExtAction = async (
    actionId: string,
    value?: number,
    extra?: { itemId?: string; target?: string },
  ) => {
    if (!extBase || offlineReading) return;
    const key = `${actionId}:${extra?.itemId || ''}`;
    if (busyActionKey) return;
    setBusyActionKey(key);
    setActionErr('');
    try {
      const payload: { actionId: string; value?: number; itemId?: string; target?: string } = { actionId };
      if (value !== undefined) payload.value = value;
      if (extra?.itemId) payload.itemId = extra.itemId;
      if (extra?.target) payload.target = extra.target;
      const res = await compPost<{
        ok?: boolean;
        message?: string;
        revision?: number;
        state?: ExtState;
        refreshView?: boolean;
      }>(`${extBase}/ext/v1/companion/action`, payload);
      if (res.state) applyRevisionedState(res.revision, res.state, false);
      if (res.message) setActionMsg(res.message);
      if (res.refreshView) void refreshCurrentTab();
    } catch (e) {
      setActionErr(t('comp.actionErr', { msg: (e as Error).message }));
    } finally {
      setBusyActionKey('');
    }
  };

  const resetForExtSwitch = useCallback(() => {
    resetTuneQueue();
    setSortMode('');
    setBrowseTarget('');
    setBrowseQuery('');
    setFeedData(null);
    setBrowseData(null);
    setBreadcrumbs([]);
  }, [resetTuneQueue]);

  const clearViewBuffers = () => {
    setFeedData(null);
    setBrowseData(null);
    setBreadcrumbs([]);
  };

  return {
    busyActionKey,
    sortMode,
    setSortMode,
    feedData,
    setFeedData,
    loadingPolls,
    setLoadingPolls,
    browseTarget,
    setBrowseTarget,
    browseQuery,
    setBrowseQuery,
    breadcrumbs,
    setBreadcrumbs,
    browseData,
    setBrowseData,
    browseSpec,
    loadFeed,
    loadBrowse,
    refreshCurrentTab,
    refreshForLocale,
    sendExtAction,
    queueExtTune,
    resetForExtSwitch,
    clearViewBuffers,
  };
}
