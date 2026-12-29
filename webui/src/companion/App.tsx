import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  applyCompanionServerDefaults,
  bootstrapCompanionSession,
  clearCompanionCsrf,
  compGet,
  compPost,
  pairWithCode,
  setCompanionUnauthorizedHandler,
  writeCompanionPrefsCookie,
  type CompanionShaderPackage,
} from './api';
import { hasMaskedRichText, RichTextView } from '../shared/RichTextView';
import { isZhLocale, LocaleSwitcher, onLocaleChange, pickLocalizedField, translate, useI18n } from '../i18n';
import { setThemePersistHandler, ThemeSwitcher } from '../shared/theme';
import {
  formatTime,
  formatUnixTs,
  handleTabListKeyDown,
  normalizeOptionChoice,
  pickExtDisplayName,
  pickShaderPackageName,
  type CompanionPublicInstance,
  type EmptyState,
  type OptionChoice,
  type RichText,
} from '../shared/types';

// Window playback state owned directly by Studio via mpvSocket (never mixed with plugin state).
interface MpvWindowState {
  windowId: string;
  displayName: string;
  mediaTitle: string;
  paused: boolean;
  timePos: number;
  duration: number;
  volume: number;
  speed: number;
}

// Extension-private live state served by GET /ext/v1/companion/state ({ revision, state }).
type ExtState = Record<string, unknown>;

interface CompanionStateEnvelope {
  revision: number;
  state: ExtState;
}

interface BrowseTargetSpec {
  id: string;
  label: string;
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
}

interface ControlMetricSpec {
  key: string;
  label: string;
  unit?: string;
}

interface ControlToggleSpec {
  key: string;
  label?: string;
  onLabel: string;
  offLabel: string;
}

interface ControlSliderSpec {
  key: string;
  label: string;
  min: number;
  max: number;
  step: number;
  format?: 'percent' | 'number';
  unit?: string;
}

interface ControlSelectSpec {
  key: string;
  label: string;
  options: (string | OptionChoice)[];
}

interface ControlStepperSpec {
  key: string;
  label: string;
  actionId: string;
  step: number;
  unit?: string;
}

interface ControlActionSpec {
  actionId: string;
  label: string;
  value?: number;
  variant?: 'default' | 'primary' | 'danger';
}

interface QuickActionSpec {
  actionId: string;
  key?: string;
  value?: number;
  onLabel: string;
  offLabel?: string;
}

interface SortOptionSpec {
  value: string;
  label: string;
}

interface EntryAction {
  actionId: string;
  label: string;
  variant?: 'default' | 'primary' | 'danger';
  confirmText?: string;
}

interface ManifestTab {
  id: string;
  label: string;
  primitive: string; // 'controls' | 'browser' | 'feed' (unknown future primitive downgrades gracefully)
  title?: string;
  // feed fields
  endpoint?: string;
  detailEndpoint?: string;
  sortOptions?: SortOptionSpec[];
  maskedToggle?: boolean;
  // browser fields
  browseEndpoint?: string;
  selectEndpoint?: string;
  targets?: BrowseTargetSpec[];
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
  // controls fields
  metrics?: ControlMetricSpec[];
  toggles?: ControlToggleSpec[];
  sliders?: ControlSliderSpec[];
  selects?: ControlSelectSpec[];
  steppers?: ControlStepperSpec[];
  actions?: ControlActionSpec[];
}

interface CompanionManifest {
  protocolVersion?: string;
  schemaVersion?: number;
  pluginId: string;
  displayName: string;
  statusMetric?: { key: string; label: string; unit?: string };
  quickActions?: QuickActionSpec[];
  tabs: ManifestTab[];
}

interface FeedChildEntry {
  id: string;
  subtitle?: string;
  timestamp?: number;
  badge?: string;
  body: RichText;
}

interface FeedEntry {
  id: string;
  title?: string;
  subtitle?: string;
  timestamp?: number;
  badge?: string;
  metrics?: string[];
  summary?: string;
  body?: RichText;
  hasDetail?: boolean;
  children?: FeedChildEntry[];
  actions?: EntryAction[];
}

interface FeedResp {
  status: 'loading' | 'ready' | 'empty' | 'error';
  header?: string;
  sortMode?: string;
  total?: number;
  nextCursor?: string;
  emptyState?: EmptyState;
  error?: string;
  items: FeedEntry[];
}

interface FeedDetailResp {
  status: 'ready' | 'error';
  entry?: FeedEntry;
  error?: string;
}

interface BrowseNode {
  id: string;
  title: string;
  subtitle?: string;
  badge?: string;
  expandable?: boolean;
  active?: boolean;
  actions?: EntryAction[];
}

interface BrowseResp {
  status?: 'loading' | 'ready' | 'empty' | 'error';
  header?: string;
  nextCursor?: string;
  emptyState?: EmptyState;
  error?: string;
  items: BrowseNode[];
}

interface Breadcrumb {
  id: string;
  title: string;
}

const MAX_LOADING_POLLS = 8;
const KNOWN_PRIMITIVES = new Set(['controls', 'browser', 'feed']);

export function App() {
  const { locale, t } = useI18n();
  const [auth, setAuth] = useState<'loading' | 'ready' | 'pair'>('loading');
  const [pairCode, setPairCode] = useState('');
  const [pairBusy, setPairBusy] = useState(false);
  const [pairErr, setPairErr] = useState('');
  const [sseErr, setSseErr] = useState('');
  const [actionErr, setActionErr] = useState('');
  const [actionMsg, setActionMsg] = useState('');
  const [busyActionKey, setBusyActionKey] = useState('');

  const [instances, setInstances] = useState<CompanionPublicInstance[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [selectedExtId, setSelectedExtId] = useState('');
  const [offlineReading, setOfflineReading] = useState(false);

  const [mpvState, setMpvState] = useState<MpvWindowState | null>(null);
  const [seekDraft, setSeekDraft] = useState<number | null>(null);
  const [shaderPkgs, setShaderPkgs] = useState<CompanionShaderPackage[]>([]);
  const [shadersOpen, setShadersOpen] = useState(false);

  const [extState, setExtState] = useState<ExtState>({});
  const [manifest, setManifest] = useState<CompanionManifest | null>(null);
  const [activeTabId, setActiveTabId] = useState('');

  // Unified feed primitive state (master-detail drawer preserved in offline reading mode!)
  const [sortMode, setSortMode] = useState<string>('');
  const [revealMasked, setRevealMasked] = useState(false);
  const [feedData, setFeedData] = useState<FeedResp | null>(null);
  const [selectedEntry, setSelectedEntry] = useState<FeedEntry | null>(null);
  const [loadingPolls, setLoadingPolls] = useState(0);

  // Generic N-level browser primitive state
  const [browseTarget, setBrowseTarget] = useState('');
  const [browseQuery, setBrowseQuery] = useState('');
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [browseData, setBrowseData] = useState<BrowseResp | null>(null);

  const selectedEntryRef = useRef<FeedEntry | null>(null);
  selectedEntryRef.current = selectedEntry;
  const selectedIdRef = useRef<string>('');
  selectedIdRef.current = selectedId;
  const activeExtIdRef = useRef<string>('');
  const activeTabIdRef = useRef<string>('');
  activeTabIdRef.current = activeTabId;

  const authRef = useRef<'loading' | 'ready' | 'pair'>(auth);
  authRef.current = auth;
  const esRef = useRef<EventSource | null>(null);
  const sseFailCountRef = useRef(0);
  const serverShutdownRef = useRef(false);
  const hiddenAtRef = useRef(0);
  const lastConnectAttemptRef = useRef(0);
  const clientSeqRef = useRef(Date.now());
  const lastStateRevRef = useRef(-1);
  const pendingTuneRef = useRef<Record<string, unknown>>({});
  const tuneTimerRef = useRef<number | null>(null);
  const draggingUntilRef = useRef<number>(0);
  const refreshTabRef = useRef<() => void>(() => {});
  const localeRefreshRef = useRef<() => void>(() => {});
  const feedReqSeqRef = useRef(0);
  const browseReqSeqRef = useRef(0);
  const detailReqSeqRef = useRef(0);

  const activeInstance = useMemo(
    () => instances.find((i) => i.instanceId === selectedId) || null,
    [instances, selectedId],
  );
  const instanceExts = activeInstance?.extensions || [];
  const activeExt = useMemo(
    () => instanceExts.find((e) => e.pluginId === selectedExtId) || instanceExts[0] || null,
    [instanceExts, selectedExtId],
  );
  activeExtIdRef.current = activeExt?.pluginId || '';

  const extBase = activeInstance && activeExt
    ? `/api/companion/instances/${encodeURIComponent(activeInstance.instanceId)}/ext/${activeExt.pluginId}`
    : '';

  const applyRevisionedState = (revision: number | undefined, nextState: ExtState, isPatch = false) => {
    if (typeof revision === 'number') {
      if (revision < lastStateRevRef.current) return;
      lastStateRevRef.current = revision;
    }
    if (isPatch) {
      setExtState((prev) => ({ ...prev, ...nextState }));
    } else {
      setExtState(nextState || {});
    }
  };

  const closeSSE = () => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
  };

  const connectSSE = () => {
    closeSSE();
    sseFailCountRef.current = 0;
    serverShutdownRef.current = false;
    lastConnectAttemptRef.current = Date.now();
    setSseErr('');
    const es = new EventSource('/api/companion/events');
    esRef.current = es;

    const handleInstances = (list: CompanionPublicInstance[]) => {
      sseFailCountRef.current = 0;
      setSseErr('');
      setInstances(list);
      const curId = selectedIdRef.current;
      if (curId && list.some((i) => i.instanceId === curId)) {
        setOfflineReading(false);
        return;
      }
      if (curId && selectedEntryRef.current) {
        setOfflineReading(true);
        return;
      }
      setOfflineReading(false);
      setSelectedId(list[0]?.instanceId || '');
    };

    es.addEventListener('snapshot', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data);
        handleInstances(d.payload?.instances || []);
      } catch { /* ignore */ }
    });
    es.addEventListener('instances.changed', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data);
        handleInstances(d.payload?.instances || []);
      } catch { /* ignore */ }
    });
    es.addEventListener('ext.state', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data);
        const p = d.payload;
        if (!p || p.windowId !== selectedIdRef.current || p.pluginId !== activeExtIdRef.current) return;
        if (Date.now() < draggingUntilRef.current) return;
        if (p.patch && typeof p.patch === 'object') {
          applyRevisionedState(typeof p.revision === 'number' ? p.revision : undefined, p.patch, true);
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('ext.invalidate', (ev) => {
      try {
        const d = JSON.parse((ev as MessageEvent).data);
        const p = d.payload;
        if (!p || p.windowId !== selectedIdRef.current || p.pluginId !== activeExtIdRef.current) return;
        const viewIds: string[] = Array.isArray(p.viewIds) ? p.viewIds : [];
        if (viewIds.length === 0 || viewIds.includes(activeTabIdRef.current)) {
          refreshTabRef.current();
        }
      } catch { /* ignore */ }
    });
    es.addEventListener('server.shutdown', () => {
      serverShutdownRef.current = true;
      closeSSE();
      setSseErr(translate('comp.serverShutdown'));
    });
    es.onerror = () => {
      sseFailCountRef.current += 1;
      if (sseFailCountRef.current >= 3) {
        closeSSE();
        void compGet('/api/companion/session')
          .then(() => setSseErr(translate('comp.sseLost')))
          .catch(() => setSseErr(translate('comp.sseLost')));
      }
    };
  };

  const formatPairError = (error?: string, attemptsRemaining?: number, status?: number): string => {
    if (error === 'pairing_invalidated' || error === 'locked_out') {
      return translate('comp.pairInvalidated');
    }
    if (error === 'pairing_expired' || error === 'expired') {
      return translate('comp.pairExpired');
    }
    if (error === 'missing_credentials') {
      return translate('comp.pairNeedSixDigits');
    }
    if (error === 'invalid_pairing_code' || error === 'invalid_code') {
      if (typeof attemptsRemaining === 'number') {
        return translate('comp.pairWrong', { remain: attemptsRemaining });
      }
      return translate('comp.pairFail', { msg: error });
    }
    if (error === 'network_unreachable') {
      return translate('comp.pairNetErr', { msg: error });
    }
    return translate('comp.pairFail', { msg: error || String(status || 'error') });
  };

  useEffect(() => {
    setThemePersistHandler((theme) => {
      writeCompanionPrefsCookie({ theme });
    });
    const unsubLocale = onLocaleChange((code) => {
      if (isZhLocale(code)) {
        writeCompanionPrefsCookie({ locale: 'zh-CN' });
      } else {
        const norm = code.trim().toLowerCase().replace(/_/g, '-');
        if (norm === 'en' || norm.startsWith('en-')) {
          writeCompanionPrefsCookie({ locale: 'en' });
        }
      }
    });

    const resumeSSEIfNeeded = (force = false) => {
      if (authRef.current !== 'ready' || serverShutdownRef.current) return;
      const es = esRef.current;
      if (
        !force
        && es
        && es.readyState === EventSource.CONNECTING
        && Date.now() - lastConnectAttemptRef.current < 2000
      ) {
        return;
      }
      if (force || !es || es.readyState !== EventSource.OPEN) {
        connectSSE();
      }
    };

    const onPageHide = () => closeSSE();
    const onPageShow = (ev: PageTransitionEvent) => {
      resumeSSEIfNeeded(Boolean(ev.persisted));
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === 'hidden') {
        hiddenAtRef.current = Date.now();
        return;
      }
      if (document.visibilityState === 'visible') {
        const sleptLong = hiddenAtRef.current > 0 && (Date.now() - hiddenAtRef.current) > 15000;
        hiddenAtRef.current = 0;
        resumeSSEIfNeeded(sleptLong);
      }
    };

    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('pageshow', onPageShow);
    document.addEventListener('visibilitychange', onVisibilityChange);
    setCompanionUnauthorizedHandler(() => {
      closeSSE();
      clearCompanionCsrf();
      setMpvState(null);
      setShaderPkgs([]);
      setExtState({});
      setManifest(null);
      setSelectedEntry(null);
      setOfflineReading(false);
      setPairErr(translate('comp.sessionRevoked'));
      setAuth('pair');
    });

    (async () => {
      const r = await bootstrapCompanionSession();
      if (!r.ok) {
        if (r.error) setPairErr(formatPairError(r.error));
        setAuth('pair');
        return;
      }
      applyCompanionServerDefaults(r);
      setAuth('ready');
      try {
        const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
        setInstances(res.instances || []);
        if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      } catch { /* wait for SSE */ }
      connectSSE();
    })();
    return () => {
      unsubLocale();
      setThemePersistHandler(null);
      setCompanionUnauthorizedHandler(null);
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('pageshow', onPageShow);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      if (tuneTimerRef.current !== null) window.clearTimeout(tuneTimerRef.current);
      onPageHide();
    };
  }, []);

  useEffect(() => {
    if (activeExt && activeExt.pluginId !== selectedExtId) {
      setSelectedExtId(activeExt.pluginId);
    }
  }, [activeExt?.pluginId]);

  // Sync document.title and <html lang> dynamically on locale or active playback title changes
  useEffect(() => {
    if (typeof document === 'undefined') return;
    if (document.documentElement) {
      document.documentElement.lang = locale;
    }
    const baseTitle = t('comp.pageTitle');
    const activeTitle = auth === 'ready' && !offlineReading
      ? (mpvState?.mediaTitle || mpvState?.displayName || activeInstance?.displayName || '').trim()
      : '';
    document.title = activeTitle ? `${activeTitle} · ${baseTitle}` : baseTitle;
  }, [locale, auth, offlineReading, mpvState?.mediaTitle, mpvState?.displayName, activeInstance?.displayName]);

  // Load installed shader packs for native Picture Shader Preset hot-switching on this window
  useEffect(() => {
    if (auth !== 'ready' || !selectedId || offlineReading) {
      setShaderPkgs([]);
      return;
    }
    let alive = true;
    void compGet<{ packages: CompanionShaderPackage[] }>(
      `/api/companion/instances/${encodeURIComponent(selectedId)}/shaders`,
    )
      .then((res) => { if (alive) setShaderPkgs(res.packages || []); })
      .catch(() => { if (alive) setShaderPkgs([]); });
    return () => { alive = false; };
  }, [auth, selectedId, offlineReading]);

  const switchPictureShader = async (packageId: string, presetId: string) => {
    if (!selectedId || offlineReading) return;
    setActionErr('');
    try {
      const res = await compPost<{ ok: boolean; packages: CompanionShaderPackage[] }>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/shaders`,
        { packageId, presetId },
      );
      setShaderPkgs(res.packages || []);
      setActionMsg(t('comp.pictureShaderUpdated'));
    } catch (e) {
      setActionErr((e as Error).message);
    }
  };

  // Poll window mpv playback state (always directly from mpvSocket) + extension { revision, state }
  useEffect(() => {
    if (auth !== 'ready' || !selectedId || offlineReading) return;
    let alive = true;
    const refreshStates = async () => {
      try {
        const st = await compGet<MpvWindowState>(`/api/companion/instances/${encodeURIComponent(selectedId)}/state`);
        if (alive) setMpvState(st);
      } catch { /* handled by 401 handler / SSE */ }

      if (extBase && activeExt?.companionState && Date.now() >= draggingUntilRef.current) {
        try {
          const env = await compGet<CompanionStateEnvelope>(`${extBase}/ext/v1/companion/state`);
          if (alive && Date.now() >= draggingUntilRef.current && env && typeof env.state === 'object') {
            applyRevisionedState(env.revision, env.state, false);
          }
        } catch { /* extension may not be ready */ }
      }
    };
    void refreshStates();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refreshStates();
    }, 2500);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [auth, selectedId, extBase, activeExt?.companionState, offlineReading]);

  // Reset state & load extension Companion manifest when switching extension
  useEffect(() => {
    if (tuneTimerRef.current !== null) {
      window.clearTimeout(tuneTimerRef.current);
      tuneTimerRef.current = null;
    }
    pendingTuneRef.current = {};
    clientSeqRef.current += 1;
    lastStateRevRef.current = -1;
    feedReqSeqRef.current += 1;
    browseReqSeqRef.current += 1;
    detailReqSeqRef.current += 1;
    setSeekDraft(null);
    setManifest(null);
    setExtState({});
    setActiveTabId('');
    setSortMode('');
    setBrowseTarget('');
    setBrowseQuery('');
    setFeedData(null);
    setBrowseData(null);
    setBreadcrumbs([]);
    setSelectedEntry(null);
    setActionMsg('');

    if (!extBase || !activeExt?.companionManifest) {
      return;
    }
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
    return () => { alive = false; };
  }, [extBase, activeExt?.companionManifest]);

  // Refetch localized manifest, extension state, and active feed/browse tab on live locale switch
  // WITHOUT wiping extState, losing the current tab, or forcing upstream refresh=1
  const prevLocaleRef = useRef(locale);
  useEffect(() => {
    if (prevLocaleRef.current === locale) return;
    prevLocaleRef.current = locale;
    setActionMsg('');
    if (auth !== 'ready' || offlineReading || !extBase) return;
    let alive = true;
    if (activeExt?.companionManifest) {
      void compGet<CompanionManifest>(`${extBase}/ext/v1/companion/manifest`)
        .then((m) => {
          if (!alive) return;
          setManifest(m);
          setActiveTabId((cur) => (m.tabs.some((tb) => tb.id === cur) ? cur : (m.tabs[0]?.id || '')));
        })
        .catch(() => {
          // Keep existing manifest if transient error occurs during locale refresh
        });
    }
    if (activeExt?.companionState && Date.now() >= draggingUntilRef.current) {
      void compGet<CompanionStateEnvelope>(`${extBase}/ext/v1/companion/state`)
        .then((env) => {
          if (alive && Date.now() >= draggingUntilRef.current && env && typeof env.state === 'object') {
            applyRevisionedState(env.revision, env.state, false);
          }
        })
        .catch(() => {
          // Keep existing state if transient error occurs during locale refresh
        });
    }
    localeRefreshRef.current();
    return () => { alive = false; };
  }, [locale]);

  const manifestReady = Boolean(manifest && activeExt && manifest.pluginId === activeExt.pluginId);
  const activeTab = manifestReady ? (manifest!.tabs.find((tb) => tb.id === activeTabId) || null) : null;
  const activeBrowseTarget = activeTab?.targets?.find((tg) => tg.id === browseTarget) || activeTab?.targets?.[0] || null;
  const browseSearchable = activeBrowseTarget ? (activeBrowseTarget.searchable ?? true) : (activeTab?.searchable ?? true);
  const browseInitialLoad = activeBrowseTarget ? Boolean(activeBrowseTarget.initialLoad) : Boolean(activeTab?.initialLoad);
  const browsePlaceholder = activeBrowseTarget?.placeholder || activeTab?.placeholder || t('comp.searchPlaceholder');
  const browseSwitchToTabId = activeBrowseTarget?.switchToTabId || activeTab?.switchToTabId;

  const loadFeed = async (opts: { cursor?: string; refresh?: boolean } = {}) => {
    if (!extBase || !activeTab?.endpoint) return;
    const seq = ++feedReqSeqRef.current;
    setActionErr('');
    try {
      const qs = new URLSearchParams();
      if (sortMode) qs.set('sort', sortMode);
      if (opts.cursor) qs.set('cursor', opts.cursor);
      if (opts.refresh) qs.set('refresh', '1');
      const suffix = qs.toString() ? `?${qs.toString()}` : '';
      const data = await compGet<FeedResp>(`${extBase}${activeTab.endpoint}${suffix}`);
      if (seq !== feedReqSeqRef.current) return;
      if (!opts.cursor) {
        setFeedData(data);
      } else {
        setFeedData((prev) => {
          if (!prev) return data;
          const seen = new Set(prev.items.map((it) => it.id));
          const merged = [...prev.items];
          for (const it of data.items || []) {
            if (!seen.has(it.id)) {
              seen.add(it.id);
              merged.push(it);
            }
          }
          return { ...data, items: merged };
        });
      }
      if (data.status !== 'loading') setLoadingPolls(0);
    } catch (e) {
      if (seq !== feedReqSeqRef.current) return;
      setFeedData({ status: 'error', error: (e as Error).message, items: [] });
    }
  };

  const loadBrowse = async (opts: { targetId?: string; q?: string; parentId?: string; cursor?: string }) => {
    if (!extBase || !activeTab?.browseEndpoint) return;
    const seq = ++browseReqSeqRef.current;
    setActionErr('');
    try {
      const qs = new URLSearchParams();
      const tg = opts.targetId ?? activeBrowseTarget?.id ?? '';
      if (tg) qs.set('target', tg);
      if (opts.q) qs.set('q', opts.q);
      if (opts.parentId) qs.set('parentId', opts.parentId);
      if (opts.cursor) qs.set('cursor', opts.cursor);
      const suffix = qs.toString() ? `?${qs.toString()}` : '';
      const res = await compGet<BrowseResp>(`${extBase}${activeTab.browseEndpoint}${suffix}`);
      if (seq !== browseReqSeqRef.current) return;
      if (!opts.cursor) {
        setBrowseData(res);
      } else {
        setBrowseData((prev) => {
          if (!prev) return res;
          const seen = new Set(prev.items.map((it) => it.id));
          const merged = [...prev.items];
          for (const it of res.items || []) {
            if (!seen.has(it.id)) {
              seen.add(it.id);
              merged.push(it);
            }
          }
          return { ...res, items: merged };
        });
      }
      if (res.status !== 'loading') setLoadingPolls(0);
    } catch (e) {
      if (seq !== browseReqSeqRef.current) return;
      setBrowseData({ status: 'error', error: (e as Error).message, items: [] });
    }
  };

  useEffect(() => {
    if (!manifestReady || !activeTab || offlineReading) return;
    setLoadingPolls(0);
    if (activeTab.primitive === 'feed') {
      if (activeTab.sortOptions?.length && !activeTab.sortOptions.some((s) => s.value === sortMode)) {
        setSortMode(activeTab.sortOptions[0].value);
        return;
      }
      void loadFeed({});
    } else if (activeTab.primitive === 'browser') {
      setBreadcrumbs([]);
      if (browseInitialLoad) {
        void loadBrowse({ targetId: activeBrowseTarget?.id || '' });
      } else {
        browseReqSeqRef.current += 1;
        setBrowseData(null);
      }
    }
  }, [manifestReady, activeTab?.id, activeTab?.primitive, activeBrowseTarget?.id, browseInitialLoad, sortMode, selectedId, activeExt?.pluginId, offlineReading]);

  // Bounded auto-recheck while extension lazy-loads remote metadata
  useEffect(() => {
    if (feedData?.status !== 'loading' && browseData?.status !== 'loading') return;
    if (loadingPolls >= MAX_LOADING_POLLS) return;
    const timer = window.setTimeout(() => {
      setLoadingPolls((n) => n + 1);
      if (activeTab?.primitive === 'feed') void loadFeed({});
      if (activeTab?.primitive === 'browser') {
        const parent = breadcrumbs[breadcrumbs.length - 1];
        void loadBrowse(parent ? { parentId: parent.id } : { targetId: activeBrowseTarget?.id || '', q: browseQuery.trim() });
      }
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [feedData?.status, browseData?.status, activeTab?.primitive, loadingPolls]);

  const sendPlayback = async (action: string, value?: number) => {
    if (!selectedId || offlineReading) return;
    setActionErr('');
    try {
      const next = await compPost<MpvWindowState>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/playback`,
        { action, value },
      );
      setMpvState(next);
    } catch (e) {
      setActionErr(t('comp.playbackErr', { msg: (e as Error).message }));
    }
  };

  const refreshCurrentTab = async () => {
    if (!activeTab || offlineReading) return;
    if (activeTab.primitive === 'browser') {
      const parent = breadcrumbs[breadcrumbs.length - 1];
      if (parent) {
        await loadBrowse({ parentId: parent.id });
      } else if (browseInitialLoad || browseQuery.trim()) {
        await loadBrowse({ targetId: activeBrowseTarget?.id || '', q: browseQuery.trim() });
      }
    } else if (activeTab.primitive === 'feed') {
      await loadFeed({ refresh: true });
    }
  };
  refreshTabRef.current = () => { void refreshCurrentTab(); };

  localeRefreshRef.current = () => {
    if (!activeTab || offlineReading) return;
    if (activeTab.primitive === 'feed') {
      void loadFeed({});
    } else if (activeTab.primitive === 'browser') {
      const parent = breadcrumbs[breadcrumbs.length - 1];
      if (parent) {
        void loadBrowse({ parentId: parent.id });
      } else if (browseInitialLoad || browseQuery.trim() || browseData !== null) {
        void loadBrowse({ targetId: activeBrowseTarget?.id || '', q: browseQuery.trim() });
      }
    }
  };

  const sendExtAction = async (actionId: string, value?: number, extra?: { itemId?: string; target?: string }) => {
    if (!extBase || offlineReading) return;
    const key = `${actionId}:${extra?.itemId || ''}`;
    if (busyActionKey) return;
    setBusyActionKey(key);
    setActionErr('');
    try {
      const payload: Record<string, unknown> = { actionId };
      if (value !== undefined) payload.value = value;
      if (extra?.itemId) payload.itemId = extra.itemId;
      if (extra?.target) payload.target = extra.target;
      const res = await compPost<{ ok?: boolean; message?: string; revision?: number; state?: ExtState; refreshView?: boolean }>(
        `${extBase}/ext/v1/companion/action`,
        payload,
      );
      if (res.state) applyRevisionedState(res.revision, res.state, false);
      if (res.message) setActionMsg(res.message);
      if (res.refreshView) void refreshCurrentTab();
    } catch (e) {
      setActionErr(t('comp.actionErr', { msg: (e as Error).message }));
    } finally {
      setBusyActionKey('');
    }
  };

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
      if (!res.stale && res.state && seq === clientSeqRef.current && Object.keys(pendingTuneRef.current).length === 0) {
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

  const switchTab = (tab: ManifestTab, preferredTargetId?: string) => {
    let nextTarget = browseTarget;
    if (tab.primitive === 'browser') {
      const targets = tab.targets || [];
      if (targets.length === 0) {
        nextTarget = '';
      } else if (preferredTargetId && targets.some((tg) => tg.id === preferredTargetId)) {
        nextTarget = preferredTargetId;
      } else if (!targets.some((tg) => tg.id === browseTarget)) {
        nextTarget = targets[0].id;
      }
    }
    const sameTab = tab.id === activeTabId;
    const sameTarget = tab.primitive !== 'browser' || nextTarget === browseTarget;
    if (sameTab && sameTarget) return;

    feedReqSeqRef.current += 1;
    browseReqSeqRef.current += 1;
    detailReqSeqRef.current += 1;
    setBrowseQuery('');
    setBreadcrumbs([]);
    setBrowseData(null);
    if (!sameTab) {
      setFeedData(null);
      setSortMode(tab.primitive === 'feed' ? (tab.sortOptions?.[0]?.value || '') : '');
    }
    if (tab.primitive === 'browser') {
      setBrowseTarget(nextTarget);
    }
    if (!sameTab) {
      setActiveTabId(tab.id);
    }
  };

  const handleEmptyAction = (es?: EmptyState) => {
    const act = es?.action;
    if (!act) return;
    if (act.switchToTabId) {
      const tab = manifest?.tabs.find((tb) => tb.id === act.switchToTabId);
      if (tab) {
        switchTab(tab, act.targetId);
      }
      return;
    }
    if (act.actionId) {
      void sendExtAction(act.actionId);
    }
  };

  const renderEmptyState = (es?: EmptyState, fallbackText?: string) => (
    <div class="card stack" style={{ gap: '8px' }}>
      {es?.title && <strong>{es.title}</strong>}
      <div class="small muted">{es?.message || fallbackText || t('comp.emptyFeed')}</div>
      {es?.action && (
        <div>
          <button type="button" class="primary" onClick={() => handleEmptyAction(es)}>
            {es.action.label}
          </button>
        </div>
      )}
    </div>
  );

  const exitDetailView = () => {
    detailReqSeqRef.current += 1;
    setSelectedEntry(null);
    if (offlineReading) {
      setOfflineReading(false);
      setMpvState(null);
      setFeedData(null);
      setBrowseData(null);
      setBreadcrumbs([]);
      const nextId = instances[0]?.instanceId || '';
      setSelectedId(nextId);
      if (!nextId) {
        setManifest(null);
        setExtState({});
        setActiveTabId('');
      }
    }
  };

  const handlePairSubmit = async (e: Event) => {
    e.preventDefault();
    if (pairBusy) return;
    const cleaned = pairCode.trim();
    if (!/^\d{6}$/.test(cleaned)) {
      setPairErr(t('comp.pairNeedSixDigits'));
      return;
    }
    setPairBusy(true);
    setPairErr('');
    try {
      const r = await pairWithCode(cleaned);
      if (!r.ok) {
        setPairErr(formatPairError(r.error, r.attemptsRemaining, r.status));
        return;
      }
      applyCompanionServerDefaults(r);
      setPairCode('');
      serverShutdownRef.current = false;
      setAuth('ready');
      const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
      setInstances(res.instances || []);
      if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      connectSSE();
    } catch (err) {
      setPairErr(t('comp.pairNetErr', { msg: (err as Error).message }));
    } finally {
      setPairBusy(false);
    }
  };

  if (auth === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">{t('comp.connecting')}</div>;
  }

  if (auth === 'pair') {
    return (
      <div style={{ maxWidth: '420px', margin: '64px auto', padding: '0 16px' }}>
        <form class="card stack" onSubmit={handlePairSubmit}>
          <div class="row between">
            <h2 style={{ margin: 0 }}>{t('comp.pairTitle')}</h2>
            <div class="row" style={{ gap: '6px', flexWrap: 'nowrap' }}>
              <ThemeSwitcher compact />
              <LocaleSwitcher compact />
            </div>
          </div>
          <div class="small muted">{t('comp.pairDesc')}</div>
          {pairErr && <div class="banner err small" role="alert">{pairErr}</div>}
          <input
            type="text"
            aria-label={t('comp.pairPlaceholder')}
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9]{6}"
            placeholder={t('comp.pairPlaceholder')}
            maxLength={6}
            disabled={pairBusy}
            value={pairCode}
            onInput={(e) => {
              const digits = (e.target as HTMLInputElement).value.replace(/\D/g, '').slice(0, 6);
              setPairCode(digits);
              if (pairErr) setPairErr('');
            }}
            style={{
              fontSize: pairCode ? '20px' : '15px',
              letterSpacing: pairCode ? '6px' : 'normal',
              minHeight: '48px',
              textAlign: 'center',
            }}
          />
          <button type="submit" class="primary" disabled={pairBusy}>
            {pairBusy ? t('common.working') : t('comp.pairSubmit')}
          </button>
        </form>
      </div>
    );
  }

  const metricVal = manifest?.statusMetric ? extState[manifest.statusMetric.key] : undefined;

  return (
    <div style={{ maxWidth: '720px', margin: '0 auto', padding: '12px 12px calc(156px + env(safe-area-inset-bottom))' }} class="stack">
      {/* Compact 2-row header: Row 1 status/count + controls; Row 2 wrapped window pills */}
      <div class="stack" style={{ gap: '8px' }}>
        <div class="row between" style={{ gap: '6px' }}>
          <div class="row" style={{ gap: '6px', minWidth: 0 }}>
            {instances.length === 0 ? (
              <span class="badge">{t('comp.noWindows')}</span>
            ) : (
              <span class="badge ok">
                <span class="live-dot" style={{ marginLeft: 0 }} aria-hidden="true" />
                <span>
                  {instances.length > 1
                    ? t('comp.windowCount', { count: instances.length })
                    : t('comp.windowConnected')}
                </span>
              </span>
            )}
          </div>
          <div class="row" style={{ gap: '6px', flexWrap: 'nowrap', marginLeft: 'auto' }}>
            {shaderPkgs.length > 0 && !selectedEntry && !offlineReading && (
              <button
                type="button"
                aria-expanded={shadersOpen ? 'true' : 'false'}
                aria-controls="comp-shaders-panel"
                class={shadersOpen ? 'primary' : ''}
                style={{ padding: '4px 8px', fontSize: '12px', whiteSpace: 'nowrap' }}
                onClick={() => setShadersOpen((v) => !v)}
              >
                {t('comp.pictureShaders')}
              </button>
            )}
            <ThemeSwitcher compact />
            <LocaleSwitcher compact />
          </div>
        </div>

        {instances.length > 0 && (
          <div
            role="group"
            aria-label={t('comp.windowsLabel')}
            style={{ display: 'flex', flexWrap: 'wrap', gap: '6px', width: '100%' }}
          >
            {instances.map((inst) => (
              <button
                key={inst.instanceId}
                type="button"
                aria-pressed={selectedId === inst.instanceId && !offlineReading ? 'true' : 'false'}
                class={selectedId === inst.instanceId && !offlineReading ? 'primary' : ''}
                title={inst.displayName}
                style={{
                  minWidth: 0,
                  maxWidth: '100%',
                  flex: instances.length === 1 ? '1 1 100%' : '0 1 auto',
                  justifyContent: instances.length === 1 ? 'flex-start' : 'center',
                }}
                onClick={() => {
                  detailReqSeqRef.current += 1;
                  setSeekDraft(null);
                  setOfflineReading(false);
                  setSelectedEntry(null);
                  setSelectedId(inst.instanceId);
                }}
              >
                <span style={{ minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                  {inst.displayName}
                </span>
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Host-owned Native Picture Shaders live preset hot-switch card */}
      {shadersOpen && shaderPkgs.length > 0 && !selectedEntry && !offlineReading && (
        <div id="comp-shaders-panel" role="region" aria-label={t('comp.pictureShaders')} class="card stack" style={{ gap: '8px' }}>
          <div class="row between">
            <strong class="small">{t('comp.pictureShaders')}</strong>
            <button type="button" class="small" onClick={() => setShadersOpen(false)}>{t('common.close')}</button>
          </div>
          {shaderPkgs.map((sp) => {
            const pkgLabel = pickShaderPackageName(sp, locale);
            const choices: Array<{ id: string; label: string }> = [
              { id: 'off', label: t('store.shaderOff') },
              ...(sp.hasPresets && sp.presets?.length
                ? sp.presets.map((p) => ({ id: p.id, label: pickLocalizedField(p.label, p.l10n, 'label', locale) }))
                : [{ id: 'default', label: t('store.shaderDefault') }]),
            ];
            return (
              <div key={sp.packageId} class="stack" style={{ gap: '6px', paddingTop: '6px', borderTop: '1px solid var(--border)' }}>
                <div class="row between small">
                  <strong>{pkgLabel}</strong>
                  {sp.hasWhen && <span class="badge">{t('store.shaderAutoRes')}</span>}
                </div>
                {choices.length <= 4 ? (
                  <div class="seg-group full" role="group" aria-label={pkgLabel}>
                    {choices.map((c) => (
                      <button
                        key={c.id}
                        type="button"
                        aria-pressed={sp.activePreset === c.id ? 'true' : 'false'}
                        class={`seg-btn ${sp.activePreset === c.id ? 'active' : ''}`}
                        style={{ flex: 1, fontSize: '12px', padding: '5px 6px' }}
                        onClick={() => void switchPictureShader(sp.packageId, c.id)}
                      >
                        {c.label}
                      </button>
                    ))}
                  </div>
                ) : (
                  <select
                    aria-label={pkgLabel}
                    value={sp.activePreset}
                    onChange={(e) => void switchPictureShader(sp.packageId, (e.target as HTMLSelectElement).value)}
                  >
                    {choices.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
                  </select>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* Multi-extension selector */}
      {instanceExts.length > 1 && !selectedEntry && (
        <div class="row small" role="group" aria-label={t('comp.extLabel')} style={{ gap: '6px', overflowX: 'auto' }}>
          <span class="muted">{t('comp.extLabel')}</span>
          {instanceExts.map((ext) => (
            <button
              key={ext.pluginId}
              type="button"
              aria-pressed={activeExt?.pluginId === ext.pluginId ? 'true' : 'false'}
              class={activeExt?.pluginId === ext.pluginId ? 'primary' : ''}
              onClick={() => setSelectedExtId(ext.pluginId)}
            >
              {pickExtDisplayName(ext, locale)}
            </button>
          ))}
        </div>
      )}

      {sseErr && (
        <div class="banner err row between small" role="alert">
          <span>{sseErr}</span>
          <button type="button" onClick={connectSSE}>{t('comp.retryConnect')}</button>
        </div>
      )}
      {actionErr && (
        <div class="banner err row between small" role="alert">
          <span>{actionErr}</span>
          <button type="button" onClick={() => setActionErr('')}>{t('common.close')}</button>
        </div>
      )}
      {actionMsg && (
        <div class="banner ok row between small" role="status" aria-live="polite">
          <span>{actionMsg}</span>
          <button type="button" onClick={() => setActionMsg('')}>{t('common.close')}</button>
        </div>
      )}
      {offlineReading && (
        <div class="banner row between small" role="status" aria-live="polite">
          <span>{t('comp.offlineBanner')}</span>
          {instances[0] && (
            <button type="button" onClick={() => { setOfflineReading(false); setSelectedEntry(null); setSelectedId(instances[0].instanceId); }}>
              {t('comp.switchActive')}
            </button>
          )}
        </div>
      )}

      {/* Extension-declared tabs */}
      {manifest && manifest.tabs.length > 0 && !selectedEntry && (
        <div class="row" role="tablist" aria-label={t('comp.tabsLabel')} style={{ gap: '6px', flexWrap: 'wrap' }}>
          {manifest.tabs.map((tab) => (
            <button
              key={tab.id}
              type="button"
              role="tab"
              aria-selected={activeTabId === tab.id ? 'true' : 'false'}
              class={activeTabId === tab.id ? 'primary' : ''}
              onClick={() => switchTab(tab)}
              onKeyDown={(e) => handleTabListKeyDown(
                e,
                manifest.tabs.map((tb) => tb.id),
                activeTabId,
                (nextId) => {
                  const nextTab = manifest.tabs.find((tb) => tb.id === nextId);
                  if (nextTab) switchTab(nextTab);
                },
              )}
            >
              {tab.label}
            </button>
          ))}
        </div>
      )}

      {/* Clean empty state when no active mpv windows exist */}
      {instances.length === 0 && !selectedEntry && !offlineReading && (
        <div class="card small muted">{t('comp.noWindowsHint')}</div>
      )}

      {/* Plain mpv window without extensions */}
      {activeInstance && instanceExts.length === 0 && !selectedEntry && (
        <div class="card small muted">{t('comp.noExtHint')}</div>
      )}

      {/* Feed Master-Detail Reader Drawer (preserved in offline reading mode!) */}
      {selectedEntry && (
        <div class="card stack">
          <div class="row between">
            <button type="button" onClick={exitDetailView}>{t('comp.backToList')}</button>
            {(hasMaskedRichText(selectedEntry.body) || selectedEntry.children?.some((c) => hasMaskedRichText(c.body)) || activeTab?.maskedToggle) && (
              <button type="button" onClick={() => setRevealMasked((v) => !v)}>
                {revealMasked ? t('comp.hideMasked') : t('comp.showMasked')}
              </button>
            )}
          </div>
          {selectedEntry.title && <h2 style={{ margin: '4px 0' }}>{selectedEntry.title}</h2>}
          {(selectedEntry.subtitle || selectedEntry.timestamp || selectedEntry.badge) && (
            <div class="row between small muted">
              <span>{selectedEntry.subtitle || ''}</span>
              <div class="row" style={{ gap: '6px' }}>
                {selectedEntry.badge && <span class="badge">{selectedEntry.badge}</span>}
                {selectedEntry.timestamp ? <span>{formatUnixTs(selectedEntry.timestamp)}</span> : null}
              </div>
            </div>
          )}
          <RichTextView value={selectedEntry.body} revealMasked={revealMasked} />
          {selectedEntry.children && selectedEntry.children.length > 0 && (
            <div class="stack" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
              <strong>{t('comp.detailCount', { count: selectedEntry.children.length })}</strong>
              {selectedEntry.children.map((c) => (
                <div key={c.id} class="card inset" style={{ padding: '10px' }}>
                  {(c.subtitle || c.timestamp || c.badge) && (
                    <div class="row between small muted">
                      <span>{c.subtitle || ''}</span>
                      <div class="row" style={{ gap: '6px' }}>
                        {c.badge && <span class="badge">{c.badge}</span>}
                        {c.timestamp ? <span>{formatUnixTs(c.timestamp)}</span> : null}
                      </div>
                    </div>
                  )}
                  <RichTextView value={c.body} revealMasked={revealMasked} />
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive 1: controls */}
      {!selectedEntry && activeTab?.primitive === 'controls' && (
        <div class="card stack" role="tabpanel">
          <div class="row between">
            <strong>{activeTab.title || activeTab.label}</strong>
            <div class="row" style={{ gap: '6px' }}>
              {(activeTab.toggles || []).map((tg) => {
                const cur = Boolean(extState[tg.key]);
                return (
                  <button
                    key={tg.key}
                    type="button"
                    class={cur ? 'primary' : ''}
                    onClick={() => queueExtTune({ [tg.key]: !cur }, true)}
                  >
                    {tg.label ? `${tg.label}: ` : ''}{cur ? tg.onLabel : tg.offLabel}
                  </button>
                );
              })}
            </div>
          </div>

          {activeTab.metrics && activeTab.metrics.length > 0 && (
            <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
              {activeTab.metrics.map((m) => (
                <span key={m.key} class="badge">
                  {m.label}: {String(extState[m.key] ?? '-')}{m.unit || ''}
                </span>
              ))}
            </div>
          )}

          {(activeTab.sliders || []).map((sl) => {
            const parsed = Number(extState[sl.key]);
            const fallbackMin = Number.isFinite(sl.min) ? sl.min : 0;
            const raw = Number.isFinite(parsed) ? parsed : fallbackMin;
            const display = sl.format === 'percent' ? `${Math.round(raw * 100)}%` : `${raw}${sl.unit || ''}`;
            const sliderId = `comp-sl-${sl.key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
            return (
              <div key={sl.key} class="stack" style={{ gap: '4px' }}>
                <div class="row between small">
                  <label htmlFor={sliderId}>{sl.label}</label>
                  <span>{display}</span>
                </div>
                <input
                  id={sliderId}
                  type="range"
                  min={sl.min}
                  max={sl.max}
                  step={sl.step}
                  value={raw}
                  onInput={(e) => queueExtTune({ [sl.key]: Number((e.target as HTMLInputElement).value) })}
                />
              </div>
            );
          })}

          {(activeTab.selects || []).map((sel) => {
            const opts = (sel.options || []).map(normalizeOptionChoice);
            const cur = String(extState[sel.key] ?? '');
            const selectId = `comp-sel-${sel.key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
            return (
              <div key={sel.key} class="row between">
                <label class="small" htmlFor={selectId}>{sel.label}</label>
                <select
                  id={selectId}
                  style={{ width: 'auto', minWidth: '140px' }}
                  value={cur}
                  onChange={(e) => {
                    const raw = (e.target as HTMLSelectElement).value;
                    const matched = opts.find((o) => String(o.value) === raw);
                    queueExtTune({ [sel.key]: matched ? matched.value : raw }, true);
                  }}
                >
                  {opts.map((o) => <option key={String(o.value)} value={String(o.value)}>{o.label}</option>)}
                </select>
              </div>
            );
          })}

          {(activeTab.steppers || []).map((st) => {
            const parsed = Number(extState[st.key]);
            const cur = Number.isFinite(parsed) ? parsed : 0;
            const u = st.unit || '';
            return (
              <div key={st.key} class="row between">
                <span class="small">{st.label}: {cur >= 0 ? '+' : ''}{cur.toFixed(1)}{u}</span>
                <div class="row">
                  <button type="button" onClick={() => void sendExtAction(st.actionId, -st.step)}>-{st.step}{u}</button>
                  <button type="button" onClick={() => void sendExtAction(st.actionId, st.step)}>+{st.step}{u}</button>
                </div>
              </div>
            );
          })}

          {activeTab.actions && activeTab.actions.length > 0 && (
            <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
              {activeTab.actions.map((act) => (
                <button
                  key={act.actionId}
                  type="button"
                  class={act.variant === 'primary' ? 'primary' : act.variant === 'danger' ? 'danger' : ''}
                  onClick={() => void sendExtAction(act.actionId, act.value)}
                >
                  {act.label}
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive 2: browser */}
      {!selectedEntry && activeTab?.primitive === 'browser' && (
        <div class="card stack" role="tabpanel">
          <div class="row between" style={{ gap: '6px', flexWrap: 'wrap' }}>
            {activeTab.targets && activeTab.targets.length > 0 ? (
              <div class="row" role="tablist" aria-label={activeTab.title || activeTab.label} style={{ gap: '6px', flexWrap: 'wrap' }}>
                {activeTab.targets.map((tg) => (
                  <button
                    key={tg.id}
                    type="button"
                    role="tab"
                    aria-selected={activeBrowseTarget?.id === tg.id ? 'true' : 'false'}
                    class={activeBrowseTarget?.id === tg.id ? 'primary' : ''}
                    onClick={() => {
                      browseReqSeqRef.current += 1;
                      setBrowseTarget(tg.id);
                      setBrowseQuery('');
                      setBreadcrumbs([]);
                      setBrowseData(null);
                    }}
                    onKeyDown={(e) => handleTabListKeyDown(
                      e,
                      activeTab.targets!.map((x) => x.id),
                      activeBrowseTarget?.id || '',
                      (nextId) => {
                        browseReqSeqRef.current += 1;
                        setBrowseTarget(nextId);
                        setBrowseQuery('');
                        setBreadcrumbs([]);
                        setBrowseData(null);
                      },
                    )}
                  >
                    {tg.label}
                  </button>
                ))}
              </div>
            ) : (
              <strong class="small muted">{activeTab.title || activeTab.label}</strong>
            )}
            <button type="button" onClick={() => void refreshCurrentTab()}>{t('common.refresh')}</button>
          </div>

          {browseSearchable && (
            <form
              class="row"
              onSubmit={(e) => {
                e.preventDefault();
                setBreadcrumbs([]);
                void loadBrowse({ q: browseQuery.trim() });
              }}
            >
              <input
                type="search"
                aria-label={browsePlaceholder}
                placeholder={browsePlaceholder}
                value={browseQuery}
                onInput={(e) => setBrowseQuery((e.target as HTMLInputElement).value)}
                style={{ flex: 1 }}
              />
              <button type="submit" class="primary">{t('comp.searchBtn')}</button>
            </form>
          )}

          {breadcrumbs.length > 0 && (
            <div class="row small" style={{ gap: '6px', flexWrap: 'wrap' }}>
              <button
                type="button"
                onClick={() => {
                  setBreadcrumbs([]);
                  if (browseInitialLoad || browseQuery.trim()) {
                    void loadBrowse({ q: browseQuery.trim() });
                  } else {
                    setBrowseData(null);
                  }
                }}
              >
                {t('comp.rootDir')}
              </button>
              {breadcrumbs.map((bc, idx) => (
                <button
                  key={bc.id}
                  type="button"
                  class={idx === breadcrumbs.length - 1 ? 'primary' : ''}
                  onClick={() => {
                    const next = breadcrumbs.slice(0, idx + 1);
                    setBreadcrumbs(next);
                    void loadBrowse({ parentId: bc.id });
                  }}
                >
                  / {bc.title}
                </button>
              ))}
            </div>
          )}

          {browseData?.status === 'loading' && (
            <div class="small muted" role="status" aria-live="polite">{loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingContent')}</div>
          )}
          {browseData?.status === 'error' && <div class="banner err small" role="alert">{browseData.error}</div>}
          {browseData?.header && <div class="small muted">{browseData.header}</div>}
          {browseData && (browseData.status === 'empty' || (browseData.status === 'ready' && (browseData.items || []).length === 0)) && (
            renderEmptyState(browseData.emptyState, t('comp.emptyBrowse'))
          )}

          <div class="stack">
            {(browseData?.items || []).map((node) => {
              const rowActions = (node.actions || []).slice(0, 2);
              return (
                <div key={node.id} class="row" style={{ gap: '6px', alignItems: 'stretch', flexWrap: 'nowrap' }}>
                  <button
                    type="button"
                    class={node.active ? 'primary' : ''}
                    style={{
                      display: 'flex',
                      flexDirection: 'column',
                      alignItems: 'stretch',
                      justifyContent: 'center',
                      textAlign: 'left',
                      flex: 1,
                      minWidth: 0,
                      overflow: 'hidden',
                      gap: '4px',
                    }}
                    onClick={async () => {
                      if (!extBase) return;
                      if (node.expandable) {
                        setBreadcrumbs((prev) => [...prev, { id: node.id, title: node.title }]);
                        void loadBrowse({ parentId: node.id });
                        return;
                      }
                      if (!activeTab.selectEndpoint) return;
                      setActionErr('');
                      try {
                        const parent = breadcrumbs[breadcrumbs.length - 1];
                        const res = await compPost<{ ok?: boolean; message?: string; revision?: number; state?: ExtState; refreshView?: boolean }>(
                          `${extBase}${activeTab.selectEndpoint}`,
                          {
                            target: activeBrowseTarget?.id || '',
                            id: node.id,
                            parentId: parent?.id || '',
                            parentTitle: parent?.title || '',
                            title: node.title,
                            badge: node.badge || '',
                          },
                        );
                        if (res.state) applyRevisionedState(res.revision, res.state, false);
                        setActionMsg(res.message || t('comp.selectedFallback', { title: node.title }));
                        if (res.refreshView) void refreshCurrentTab();
                        if (browseSwitchToTabId) {
                          const targetTab = manifest?.tabs.find((tb) => tb.id === browseSwitchToTabId);
                          if (targetTab) switchTab(targetTab);
                          else setActiveTabId(browseSwitchToTabId);
                        }
                      } catch (err) {
                        setActionErr(t('comp.selectErr', { msg: (err as Error).message }));
                      }
                    }}
                  >
                    <div class="row between" style={{ gap: '8px', width: '100%', minWidth: 0, flexWrap: 'nowrap' }}>
                      <div class="row" style={{ gap: '6px', minWidth: 0, flex: 1, flexWrap: 'nowrap' }}>
                        {node.badge && <span class="badge" style={{ flexShrink: 0 }}>{node.badge}</span>}
                        <strong style={{ minWidth: 0, overflowWrap: 'anywhere', wordBreak: 'break-word' }}>{node.title}</strong>
                      </div>
                      {node.expandable && <span class="small muted" style={{ flexShrink: 0 }} aria-hidden="true">→</span>}
                    </div>
                    {node.subtitle && (
                      <div class="small muted" style={{ minWidth: 0, overflowWrap: 'anywhere' }}>
                        {node.subtitle}
                      </div>
                    )}
                  </button>
                  {rowActions.length > 0 && (
                    <div class="row" style={{ gap: '4px', flexShrink: 0 }}>
                      {rowActions.map((act) => {
                        const key = `${act.actionId}:${node.id}`;
                        return (
                          <button
                            key={act.actionId}
                            type="button"
                            class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
                            disabled={Boolean(busyActionKey)}
                            onClick={(e) => {
                              e.stopPropagation();
                              if (act.confirmText && !window.confirm(act.confirmText)) return;
                              void sendExtAction(act.actionId, undefined, {
                                itemId: node.id,
                                target: activeBrowseTarget?.id || '',
                              });
                            }}
                          >
                            {busyActionKey === key ? '…' : act.label}
                          </button>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })}
            {browseData?.nextCursor && (
              <button
                type="button"
                onClick={() => {
                  const parent = breadcrumbs[breadcrumbs.length - 1];
                  void loadBrowse({
                    targetId: activeBrowseTarget?.id || '',
                    q: browseQuery.trim(),
                    parentId: parent?.id,
                    cursor: browseData.nextCursor,
                  });
                }}
              >
                {t('comp.loadMore')}
              </button>
            )}
          </div>
        </div>
      )}

      {/* Primitive 3: feed (rich-text feed + optional master-detail reader) */}
      {!selectedEntry && activeTab?.primitive === 'feed' && (
        <div class="stack" role="tabpanel">
          <div class="row between">
            <div class="row" style={{ gap: '6px' }}>
              {(activeTab.sortOptions || []).map((opt) => (
                <button
                  key={opt.value}
                  type="button"
                  aria-pressed={sortMode === opt.value ? 'true' : 'false'}
                  class={sortMode === opt.value ? 'primary' : ''}
                  onClick={() => setSortMode(opt.value)}
                >
                  {opt.label}
                </button>
              ))}
            </div>
            <div class="row" style={{ gap: '6px' }}>
              {activeTab.maskedToggle && (
                <button type="button" onClick={() => setRevealMasked((v) => !v)}>
                  {revealMasked ? t('comp.hideMaskedShort') : t('comp.showMaskedShort')}
                </button>
              )}
              <button type="button" onClick={() => { setLoadingPolls(0); void loadFeed({ refresh: true }); }}>{t('common.refresh')}</button>
            </div>
          </div>

          {feedData?.status === 'loading' && (
            <div class="card row between muted" role="status" aria-live="polite">
              <span>{loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingContent')}</span>
              {loadingPolls >= MAX_LOADING_POLLS && (
                <button type="button" onClick={() => { setLoadingPolls(0); void loadFeed({ refresh: true }); }}>{t('common.retry')}</button>
              )}
            </div>
          )}
          {feedData?.status === 'error' && <div class="banner err" role="alert">{feedData.error}</div>}
          {feedData?.status === 'empty' && renderEmptyState(feedData.emptyState, t('comp.emptyFeed'))}
          {feedData?.status === 'ready' && (
            <div class="stack">
              {(feedData.header || feedData.total !== undefined) && (
                <div class="small muted">
                  {feedData.header || ''}{feedData.total !== undefined ? t('comp.totalItems', { count: feedData.total }) : ''}
                </div>
              )}
              {(feedData.items || []).length === 0 ? (
                renderEmptyState(feedData.emptyState, t('comp.emptyFeed'))
              ) : (
                (feedData.items || []).map((entry) => {
                  const canOpenDetail = Boolean(activeTab.detailEndpoint && entry.hasDetail !== false);
                  const openEntryDetail = async () => {
                    if (!canOpenDetail || !extBase || !activeTab.detailEndpoint) return;
                    const seq = ++detailReqSeqRef.current;
                    setActionErr('');
                    try {
                      const d = await compGet<FeedDetailResp>(
                        `${extBase}${activeTab.detailEndpoint}?id=${encodeURIComponent(entry.id)}`,
                      );
                      if (seq !== detailReqSeqRef.current) return;
                      if (d.status === 'ready' && d.entry) {
                        setSelectedEntry(d.entry);
                      } else {
                        setActionErr(t('comp.detailLoadErr', { msg: d.error || 'empty' }));
                      }
                    } catch (e) {
                      if (seq !== detailReqSeqRef.current) return;
                      setActionErr(t('comp.detailLoadErr', { msg: (e as Error).message }));
                    }
                  };
                  return (
                    <div
                      key={entry.id}
                      role={canOpenDetail ? 'button' : undefined}
                      tabIndex={canOpenDetail ? 0 : undefined}
                      class="card stack"
                      style={{ gap: '8px', cursor: canOpenDetail ? 'pointer' : 'default' }}
                      onClick={() => void openEntryDetail()}
                      onKeyDown={canOpenDetail ? (e) => {
                        if (e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ')) {
                          e.preventDefault();
                          void openEntryDetail();
                        }
                      } : undefined}
                    >
                      {(entry.title || entry.badge) && (
                        <div class="row between" style={{ gap: '6px' }}>
                          {entry.title ? <strong>{entry.title}</strong> : <span />}
                          {entry.badge && <span class="badge">{entry.badge}</span>}
                        </div>
                      )}
                      {(entry.subtitle || entry.timestamp || (entry.metrics && entry.metrics.length > 0)) && (
                        <div class="row between small muted" style={{ gap: '6px', flexWrap: 'wrap' }}>
                          <span>{entry.subtitle || ''}</span>
                          <div class="row" style={{ gap: '8px' }}>
                            {(entry.metrics || []).map((m, i) => <span key={i}>{m}</span>)}
                            {entry.timestamp ? <span>{formatUnixTs(entry.timestamp)}</span> : null}
                          </div>
                        </div>
                      )}
                      {entry.summary && !entry.body && <div class="small">{entry.summary}</div>}
                      {entry.body && <RichTextView value={entry.body} revealMasked={revealMasked} />}
                      {entry.children && entry.children.length > 0 && (
                        <div class="stack" style={{ paddingLeft: '10px', borderLeft: '2px solid var(--border)', gap: '6px' }}>
                          {entry.children.map((ch) => (
                            <div key={ch.id} class="small">
                              {(ch.subtitle || ch.badge) && (
                                <span class="muted">
                                  {ch.badge ? `[${ch.badge}] ` : ''}{ch.subtitle ? `${ch.subtitle}: ` : ''}
                                </span>
                              )}
                              <RichTextView value={ch.body} revealMasked={revealMasked} />
                            </div>
                          ))}
                        </div>
                      )}
                      {entry.actions && entry.actions.length > 0 && (
                        <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                          {entry.actions.slice(0, 2).map((act) => (
                            <button
                              key={act.actionId}
                              type="button"
                              class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
                              onClick={(e) => {
                                e.stopPropagation();
                                if (act.confirmText && !window.confirm(act.confirmText)) return;
                                void sendExtAction(act.actionId, undefined, { itemId: entry.id });
                              }}
                            >
                              {act.label}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  );
                })
              )}
              {feedData.nextCursor && (
                <button type="button" onClick={() => void loadFeed({ cursor: feedData.nextCursor })}>{t('comp.loadMore')}</button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Unknown future primitive graceful downgrade */}
      {!selectedEntry && activeTab && !KNOWN_PRIMITIVES.has(activeTab.primitive) && (
        <div class="card small muted">
          {t('comp.unsupportedPrimitive', { primitive: activeTab.primitive })}
        </div>
      )}

      {/* Sticky neutral bottom mini-remote with seek bar & volume controls */}
      {mpvState && !offlineReading && (() => {
        const safeDuration = Number.isFinite(mpvState.duration) && mpvState.duration > 0 ? mpvState.duration : 0;
        const safeTimePos = Number.isFinite(mpvState.timePos) && mpvState.timePos >= 0 ? mpvState.timePos : 0;
        const displayedTimePos = seekDraft !== null
          ? seekDraft
          : (safeDuration > 0 ? Math.min(safeTimePos, safeDuration) : safeTimePos);
        const safeVol = Number.isFinite(mpvState.volume) ? Math.round(mpvState.volume) : 0;
        return (
          <div
            style={{
              position: 'fixed',
              left: 0,
              right: 0,
              bottom: 0,
              background: 'var(--panel)',
              borderTop: '1px solid var(--border)',
              boxShadow: '0 -4px 16px rgba(0, 0, 0, 0.08)',
              padding: '8px 14px',
              paddingBottom: 'calc(10px + env(safe-area-inset-bottom))',
            }}
          >
            <div style={{ maxWidth: '720px', margin: '0 auto', gap: '8px' }} class="stack">
              <div class="row" style={{ gap: '8px', flexWrap: 'nowrap' }}>
                <span class="small" style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>
                  <strong>{formatTime(displayedTimePos)}</strong>
                </span>
                <input
                  type="range"
                  aria-label={t('comp.seekBarLabel')}
                  min={0}
                  max={safeDuration > 0 ? safeDuration : 1}
                  step={1}
                  disabled={safeDuration <= 0}
                  value={safeDuration > 0 ? displayedTimePos : 0}
                  onInput={(e) => {
                    draggingUntilRef.current = Date.now() + 1500;
                    const nextPos = Number((e.target as HTMLInputElement).value);
                    if (Number.isFinite(nextPos)) setSeekDraft(nextPos);
                  }}
                  onChange={(e) => {
                    const nextPos = Number((e.target as HTMLInputElement).value);
                    if (!Number.isFinite(nextPos)) {
                      setSeekDraft(null);
                      return;
                    }
                    setSeekDraft(nextPos);
                    void sendPlayback('seek_abs', nextPos).finally(() => setSeekDraft(null));
                  }}
                  style={{ flex: 1 }}
                />
                <span class="small muted" style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}>
                  {formatTime(safeDuration)}
                </span>
              </div>

              <div class="row between" style={{ gap: '8px' }}>
                <div class="row" style={{ gap: '4px', flexWrap: 'nowrap' }}>
                  <button
                    type="button"
                    aria-label={t('comp.volDown')}
                    style={{ padding: '4px 9px' }}
                    onClick={() => void sendPlayback('volume_delta', -5)}
                  >
                    −
                  </button>
                  <span class="small muted" style={{ whiteSpace: 'nowrap', minWidth: '58px', textAlign: 'center', fontVariantNumeric: 'tabular-nums' }}>
                    {t('comp.volume', { vol: safeVol })}
                  </span>
                  <button
                    type="button"
                    aria-label={t('comp.volUp')}
                    style={{ padding: '4px 9px' }}
                    onClick={() => void sendPlayback('volume_delta', 5)}
                  >
                    +
                  </button>
                  {manifest?.statusMetric && metricVal !== undefined && (
                    <span class="small muted" style={{ whiteSpace: 'nowrap', marginLeft: '4px' }}>
                      · {manifest.statusMetric.label} {String(metricVal)}{manifest.statusMetric.unit || ''}
                    </span>
                  )}
                </div>
                <div class="row" style={{ gap: '6px' }}>
                  <button type="button" onClick={() => void sendPlayback('seek_rel', -5)}>-5s</button>
                  <button type="button" class="primary" onClick={() => void sendPlayback('toggle_pause')}>
                    {mpvState.paused ? t('comp.play') : t('comp.pause')}
                  </button>
                  <button type="button" onClick={() => void sendPlayback('seek_rel', 5)}>+5s</button>
                  {(manifest?.quickActions || []).map((qa) => {
                    const on = qa.key ? Boolean(extState[qa.key]) : true;
                    return (
                      <button type="button" key={qa.actionId} onClick={() => void sendExtAction(qa.actionId, qa.value)}>
                        {on ? qa.onLabel : (qa.offLabel || qa.onLabel)}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>
          </div>
        );
      })()}
    </div>
  );
}
