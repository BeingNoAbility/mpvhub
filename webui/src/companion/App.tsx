import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import {
  bootstrapCompanionSession,
  clearCompanionCsrf,
  compGet,
  compPost,
  pairWithCode,
  setCompanionUnauthorizedHandler,
} from './api';
import { RichTextView } from '../shared/RichTextView';
import { LocaleSwitcher, translate, useI18n } from '../i18n';
import { ThemeSwitcher } from '../shared/theme';
import {
  formatTime,
  formatUnixTs,
  normalizeOptionChoice,
  type CompanionPublicInstance,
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

// Extension-private live state served by GET /ext/v1/companion/state.
type ExtState = Record<string, unknown>;

interface BrowseTargetSpec {
  id: string;
  label: string;
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
}

interface ControlMetricSpec {
  label: string;
  stateKey: string;
  unit?: string;
}

interface ControlToggleSpec {
  key: string;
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
  label: string;
  stateKey: string;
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
  stateKey?: string;
  value?: number;
  onLabel: string;
  offLabel?: string;
}

interface SortOptionSpec {
  value: string;
  label: string;
}

interface ManifestTab {
  id: string;
  label: string;
  primitive: string; // 'thread-list' | 'article-list' | 'browser' | 'controls' (or unknown future primitive)
  endpoint?: string;
  detailEndpoint?: string;
  browseEndpoint?: string;
  selectEndpoint?: string;
  title?: string;
  sortOptions?: SortOptionSpec[];
  spoilerToggle?: boolean;
  emptyMessage?: string;
  conflictMessage?: string;
  emptyActionLabel?: string;
  emptyActionTabId?: string;
  emptyActionTarget?: string;
  targets?: BrowseTargetSpec[];
  searchable?: boolean;
  initialLoad?: boolean;
  placeholder?: string;
  switchToTabId?: string;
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
  statusMetric?: { label: string; stateKey: string; unit?: string };
  quickActions?: QuickActionSpec[];
  tabs: ManifestTab[];
}

interface ReplyItem {
  id: string;
  author?: string;
  createdAt?: number;
  content: RichText;
}

interface ThreadItem {
  id: string;
  author?: string;
  createdAt?: number;
  content: RichText;
  replies?: ReplyItem[];
  reactionCount?: number;
}

interface ThreadListResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  metaLabel?: string;
  sortMode?: string;
  total?: number;
  items: ThreadItem[];
}

interface ArticleSummary {
  id: string;
  title: string;
  summary?: string;
  author?: string;
  replies?: number;
  updatedAt?: number;
}

interface ArticleListResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  metaLabel?: string;
  total?: number;
  nextCursor?: string;
  items: ArticleSummary[];
}

interface ArticleDetail {
  id: string;
  title: string;
  author?: string;
  content: RichText;
  comments?: ReplyItem[];
}

interface BrowseNodeAction {
  actionId: string;
  label: string;
  variant?: 'default' | 'primary' | 'danger';
  confirmText?: string;
}

interface BrowseNode {
  id: string;
  title: string;
  subtitle?: string;
  badge?: string;
  expandable?: boolean;
  active?: boolean;
  actions?: BrowseNodeAction[];
}

interface Breadcrumb {
  id: string;
  title: string;
}

const MAX_LOADING_POLLS = 8;

export function App() {
  const { t } = useI18n();
  const [auth, setAuth] = useState<'loading' | 'ready' | 'pair'>('loading');
  const [pairCode, setPairCode] = useState('');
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
  const [extState, setExtState] = useState<ExtState>({});
  const [manifest, setManifest] = useState<CompanionManifest | null>(null);
  const [activeTabId, setActiveTabId] = useState('');

  // Generic thread-list state
  const [sortMode, setSortMode] = useState<string>('');
  const [revealSpoilers, setRevealSpoilers] = useState(false);
  const [threads, setThreads] = useState<ThreadListResp | null>(null);
  const [loadingPolls, setLoadingPolls] = useState(0);

  // Generic article-list / detail reader state (stateless cursor pagination, preserved in offline mode)
  const [articles, setArticles] = useState<ArticleListResp | null>(null);
  const [selectedArticle, setSelectedArticle] = useState<ArticleDetail | null>(null);
  const selectedArticleRef = useRef<ArticleDetail | null>(null);
  selectedArticleRef.current = selectedArticle;
  const selectedIdRef = useRef<string>('');
  selectedIdRef.current = selectedId;

  // Generic N-level browser primitive state
  const [browseTarget, setBrowseTarget] = useState('');
  const [browseQuery, setBrowseQuery] = useState('');
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [browseNodes, setBrowseNodes] = useState<BrowseNode[]>([]);
  const [browseMsg, setBrowseMsg] = useState('');

  const esRef = useRef<EventSource | null>(null);
  const sseFailCountRef = useRef(0);
  const clientSeqRef = useRef(0);
  const pendingTuneRef = useRef<Record<string, unknown>>({});
  const tuneTimerRef = useRef<number | null>(null);
  const draggingUntilRef = useRef<number>(0);

  const activeInstance = useMemo(
    () => instances.find((i) => i.instanceId === selectedId) || null,
    [instances, selectedId],
  );
  const instanceExts = activeInstance?.extensions || [];
  const activeExt = useMemo(
    () => instanceExts.find((e) => e.pluginId === selectedExtId) || instanceExts[0] || null,
    [instanceExts, selectedExtId],
  );
  const extBase = activeInstance && activeExt
    ? `/api/companion/instances/${encodeURIComponent(activeInstance.instanceId)}/ext/${activeExt.pluginId}`
    : '';

  const closeSSE = () => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
  };

  const connectSSE = () => {
    closeSSE();
    sseFailCountRef.current = 0;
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
      if (curId && selectedArticleRef.current) {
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
    es.addEventListener('server.shutdown', () => {
      closeSSE();
      setSseErr(translate('comp.serverShutdown'));
    });
    es.onerror = () => {
      sseFailCountRef.current += 1;
      if (sseFailCountRef.current >= 3) {
        closeSSE();
        void compGet('/api/companion/session')
          .then(() => {
            setSseErr(translate('comp.sseLost'));
          })
          .catch(() => {
            setSseErr(translate('comp.sseLost'));
          });
      }
    };
  };

  useEffect(() => {
    const onPageHide = () => closeSSE();
    window.addEventListener('pagehide', onPageHide);
    setCompanionUnauthorizedHandler(() => {
      closeSSE();
      clearCompanionCsrf();
      setMpvState(null);
      setExtState({});
      setManifest(null);
      setSelectedArticle(null);
      setOfflineReading(false);
      setPairErr(translate('comp.sessionRevoked'));
      setAuth('pair');
    });

    (async () => {
      const r = await bootstrapCompanionSession();
      if (!r.ok) {
        if (r.error) setPairErr(translate('comp.pairFail', { msg: r.error }));
        setAuth('pair');
        return;
      }
      setAuth('ready');
      try {
        const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
        setInstances(res.instances || []);
        if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      } catch { /* wait for SSE */ }
      connectSSE();
    })();
    return () => {
      setCompanionUnauthorizedHandler(null);
      window.removeEventListener('pagehide', onPageHide);
      if (tuneTimerRef.current !== null) window.clearTimeout(tuneTimerRef.current);
      onPageHide();
    };
  }, []);

  useEffect(() => {
    if (activeExt && activeExt.pluginId !== selectedExtId) {
      setSelectedExtId(activeExt.pluginId);
    }
  }, [activeExt?.pluginId]);

  // Poll window mpv playback state (always directly from mpvSocket) + active extension private state cleanly separated!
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
          const est = await compGet<ExtState>(`${extBase}/ext/v1/companion/state`);
          if (alive && Date.now() >= draggingUntilRef.current) setExtState(est || {});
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

  // Load extension Companion manifest from fixed canonical /ext/v1/companion/manifest.
  // Immediately clear stale extension state and cancel in-flight tune timers on extension switch to prevent cross-plugin 403/bleed!
  useEffect(() => {
    if (tuneTimerRef.current !== null) {
      window.clearTimeout(tuneTimerRef.current);
      tuneTimerRef.current = null;
    }
    pendingTuneRef.current = {};
    clientSeqRef.current += 1;
    setManifest(null);
    setExtState({});
    setActiveTabId('');
    setThreads(null);
    setArticles(null);
    setBrowseNodes([]);
    setBreadcrumbs([]);
    setBrowseMsg('');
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
        if (nextTab?.sortOptions?.length) {
          setSortMode(nextTab.sortOptions[0].value);
        } else {
          setSortMode('');
        }
        const bTab = m.tabs.find((t) => t.primitive === 'browser');
        if (bTab?.targets?.length) {
          setBrowseTarget(bTab.targets[0].id);
        } else {
          setBrowseTarget('');
        }
      } catch (e) {
        if (alive) setActionErr(translate('comp.manifestErr', { msg: (e as Error).message }));
      }
    })();
    return () => { alive = false; };
  }, [extBase, activeExt?.companionManifest]);

  const manifestReady = Boolean(manifest && activeExt && manifest.pluginId === activeExt.pluginId);
  const activeTab = manifestReady ? (manifest!.tabs.find((t) => t.id === activeTabId) || null) : null;
  const activeBrowseTarget = activeTab?.targets?.find((tg) => tg.id === browseTarget) || activeTab?.targets?.[0] || null;
  const browseSearchable = activeBrowseTarget ? (activeBrowseTarget.searchable ?? true) : (activeTab?.searchable ?? true);
  const browseInitialLoad = activeBrowseTarget ? Boolean(activeBrowseTarget.initialLoad) : Boolean(activeTab?.initialLoad);
  const browsePlaceholder = activeBrowseTarget?.placeholder || activeTab?.placeholder || t('comp.searchPlaceholder');
  const browseSwitchToTabId = activeBrowseTarget?.switchToTabId || activeTab?.switchToTabId;

  const loadThreads = async (refresh = false) => {
    if (!extBase || !activeTab?.endpoint) return;
    setActionErr('');
    try {
      const qs = new URLSearchParams();
      if (sortMode) qs.set('sort', sortMode);
      if (refresh) qs.set('refresh', '1');
      const suffix = qs.toString() ? `?${qs.toString()}` : '';
      const data = await compGet<ThreadListResp>(`${extBase}${activeTab.endpoint}${suffix}`);
      setThreads(data);
      if (data.status !== 'loading') setLoadingPolls(0);
    } catch (e) {
      setThreads({ status: 'error', error: (e as Error).message, total: 0, items: [] });
    }
  };

  const loadArticles = async (cursor = '') => {
    if (!extBase || !activeTab?.endpoint) return;
    setActionErr('');
    try {
      const suffix = cursor ? `?cursor=${encodeURIComponent(cursor)}` : '';
      const data = await compGet<ArticleListResp>(`${extBase}${activeTab.endpoint}${suffix}`);
      if (!cursor) {
        setArticles(data);
      } else {
        setArticles((prev) => {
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
      setArticles({ status: 'error', error: (e as Error).message, total: 0, items: [] });
    }
  };

  const loadBrowse = async (opts: { targetId?: string; q?: string; parentId?: string }) => {
    if (!extBase || !activeTab?.browseEndpoint) return;
    setBrowseMsg('');
    setActionErr('');
    try {
      const qs = new URLSearchParams();
      const tg = opts.targetId ?? activeBrowseTarget?.id ?? '';
      if (tg) qs.set('target', tg);
      if (opts.q) qs.set('q', opts.q);
      if (opts.parentId) qs.set('parentId', opts.parentId);
      const suffix = qs.toString() ? `?${qs.toString()}` : '';
      const res = await compGet<{ items: BrowseNode[]; message?: string }>(`${extBase}${activeTab.browseEndpoint}${suffix}`);
      setBrowseNodes(res.items || []);
      if (res.message) setBrowseMsg(res.message);
      else if (!res.items?.length) setBrowseMsg(t('comp.emptyBrowse'));
    } catch (e) {
      setBrowseMsg((e as Error).message);
    }
  };

  useEffect(() => {
    if (!manifestReady || !activeTab || offlineReading) return;
    setLoadingPolls(0);
    if (activeTab.primitive === 'thread-list') {
      if (activeTab.sortOptions?.length && !activeTab.sortOptions.some((s) => s.value === sortMode)) {
        setSortMode(activeTab.sortOptions[0].value);
        return;
      }
      void loadThreads(false);
    } else if (activeTab.primitive === 'article-list') {
      void loadArticles('');
    } else if (activeTab.primitive === 'browser') {
      setBreadcrumbs([]);
      if (browseInitialLoad) {
        void loadBrowse({ targetId: activeBrowseTarget?.id || '' });
      }
    }
  }, [manifestReady, activeTab?.id, activeTab?.primitive, activeBrowseTarget?.id, browseInitialLoad, sortMode, selectedId, activeExt?.pluginId, offlineReading]);

  // Bounded auto-recheck while extension lazy-loads remote metadata
  useEffect(() => {
    if (threads?.status !== 'loading' && articles?.status !== 'loading') return;
    if (loadingPolls >= MAX_LOADING_POLLS) return;
    const t = window.setTimeout(() => {
      setLoadingPolls((n) => n + 1);
      if (activeTab?.primitive === 'thread-list') void loadThreads(false);
      if (activeTab?.primitive === 'article-list') void loadArticles('');
    }, 1500);
    return () => window.clearTimeout(t);
  }, [threads?.status, articles?.status, activeTab?.primitive, loadingPolls]);

  // Direct mpvSocket window transport action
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
      } else {
        await loadBrowse({ targetId: activeBrowseTarget?.id || '', q: browseQuery.trim() });
      }
    } else if (activeTab.primitive === 'thread-list') {
      await loadThreads(true);
    } else if (activeTab.primitive === 'article-list') {
      await loadArticles('');
    }
  };

  // Extension-owned Companion action -> POST /ext/v1/companion/action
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
      const res = await compPost<{ ok?: boolean; message?: string; state?: ExtState; refreshView?: boolean }>(
        `${extBase}/ext/v1/companion/action`,
        payload,
      );
      if (res.state) setExtState(res.state);
      if (res.message) setActionMsg(res.message);
      if (res.refreshView) void refreshCurrentTab();
    } catch (e) {
      setActionErr(t('comp.actionErr', { msg: (e as Error).message }));
    } finally {
      setBusyActionKey('');
    }
  };

  // Extension-owned Companion live tune -> POST /ext/v1/companion/tune (100ms throttled + drag suppression)
  const flushExtTune = async () => {
    if (!extBase) return;
    const patch = { ...pendingTuneRef.current };
    if (Object.keys(patch).length === 0) return;
    pendingTuneRef.current = {};
    const seq = ++clientSeqRef.current;
    try {
      const res = await compPost<{ state?: ExtState }>(`${extBase}/ext/v1/companion/tune`, { ...patch, clientSeq: seq });
      if (res.state && seq === clientSeqRef.current && Object.keys(pendingTuneRef.current).length === 0) {
        setExtState(res.state);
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

  const handlePairSubmit = async (e: Event) => {
    e.preventDefault();
    setPairErr('');
    try {
      const r = await pairWithCode(pairCode);
      if (!r.ok) {
        if (r.error === 'pairing_invalidated') {
          setPairErr(t('comp.pairInvalidated'));
        } else if (r.error === 'pairing_expired') {
          setPairErr(t('comp.pairExpired'));
        } else {
          setPairErr(t('comp.pairWrong', { remain: r.attemptsRemaining ?? 0 }));
        }
        return;
      }
      setAuth('ready');
      const res = await compGet<{ instances: CompanionPublicInstance[] }>('/api/companion/instances');
      setInstances(res.instances || []);
      if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      connectSSE();
    } catch (err) {
      setPairErr(t('comp.pairNetErr', { msg: (err as Error).message }));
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
          {pairErr && <div class="banner err small">{pairErr}</div>}
          <input
            type="text"
            inputMode="numeric"
            placeholder={t('comp.pairPlaceholder')}
            maxLength={6}
            value={pairCode}
            onInput={(e) => setPairCode((e.target as HTMLInputElement).value)}
            style={{ fontSize: '20px', letterSpacing: '6px', textAlign: 'center' }}
          />
          <button type="submit" class="primary">{t('comp.pairSubmit')}</button>
        </form>
      </div>
    );
  }

  const jumpToActionTab = (tabId?: string, target?: string) => {
    const tab = (tabId ? manifest?.tabs.find((t) => t.id === tabId) : null)
      || manifest?.tabs.find((t) => t.primitive === 'browser');
    if (target) setBrowseTarget(target);
    else if (tab?.targets?.[0]) setBrowseTarget(tab.targets[0].id);
    if (tab) setActiveTabId(tab.id);
  };

  const metricVal = manifest?.statusMetric ? extState[manifest.statusMetric.stateKey] : undefined;
  const knownPrimitives = new Set(['thread-list', 'article-list', 'browser', 'controls']);

  return (
    <div style={{ paddingBottom: '104px', maxWidth: '720px', margin: '0 auto', padding: '12px 12px 110px' }} class="stack">
      {/* Multi-window switcher bar + modular language switcher */}
      <div class="row between" style={{ gap: '6px' }}>
        <div class="row" style={{ overflowX: 'auto', flexWrap: 'nowrap', paddingBottom: '4px', flex: 1 }}>
          {instances.length === 0 ? (
            <span class="badge">{t('comp.noWindows')}</span>
          ) : (
            instances.map((inst) => (
              <button
                key={inst.instanceId}
                class={selectedId === inst.instanceId && !offlineReading ? 'primary' : ''}
                style={{ whiteSpace: 'nowrap' }}
                onClick={() => {
                  setOfflineReading(false);
                  setSelectedArticle(null);
                  setSelectedId(inst.instanceId);
                }}
              >
                {inst.displayName}
              </button>
            ))
          )}
        </div>
        <div class="row" style={{ gap: '6px', flexWrap: 'nowrap' }}>
          <ThemeSwitcher compact />
          <LocaleSwitcher compact />
        </div>
      </div>

      {/* Multi-extension selector when 1 mpv window mounts N concurrent L3 plugins */}
      {instanceExts.length > 1 && !selectedArticle && (
        <div class="row small" style={{ gap: '6px', overflowX: 'auto' }}>
          <span class="muted">{t('comp.extLabel')}</span>
          {instanceExts.map((ext) => (
            <button
              key={ext.pluginId}
              class={activeExt?.pluginId === ext.pluginId ? 'primary' : ''}
              onClick={() => setSelectedExtId(ext.pluginId)}
            >
              {ext.displayName}
            </button>
          ))}
        </div>
      )}

      {sseErr && (
        <div class="banner err row between small">
          <span>{sseErr}</span>
          <button onClick={connectSSE}>{t('comp.retryConnect')}</button>
        </div>
      )}

      {actionErr && (
        <div class="banner err row between small">
          <span>{actionErr}</span>
          <button onClick={() => setActionErr('')}>{t('common.close')}</button>
        </div>
      )}

      {actionMsg && (
        <div class="banner row between small">
          <span>{actionMsg}</span>
          <button onClick={() => setActionMsg('')}>{t('common.close')}</button>
        </div>
      )}

      {offlineReading && (
        <div class="banner row between small">
          <span>{t('comp.offlineBanner')}</span>
          {instances[0] && (
            <button onClick={() => { setOfflineReading(false); setSelectedArticle(null); setSelectedId(instances[0].instanceId); }}>
              {t('comp.switchActive')}
            </button>
          )}
        </div>
      )}

      {/* Extension-declared tabs */}
      {manifest && manifest.tabs.length > 0 && !selectedArticle && (
        <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
          {manifest.tabs.map((tab) => (
            <button
              key={tab.id}
              class={activeTabId === tab.id ? 'primary' : ''}
              onClick={() => setActiveTabId(tab.id)}
            >
              {tab.label}
            </button>
          ))}
        </div>
      )}

      {/* Plain mpv window without extensions */}
      {activeInstance && instanceExts.length === 0 && !selectedArticle && (
        <div class="card small muted">
          {t('comp.noExtHint')}
        </div>
      )}

      {/* Article Detail Reader */}
      {selectedArticle && (
        <div class="card stack">
          <div class="row between">
            <button onClick={() => setSelectedArticle(null)}>{t('comp.backToList')}</button>
            {(selectedArticle.content?.hasSpoiler || selectedArticle.comments?.some((c) => c.content?.hasSpoiler) || activeTab?.spoilerToggle) && (
              <button onClick={() => setRevealSpoilers((v) => !v)}>{revealSpoilers ? t('comp.hideSpoilers') : t('comp.showSpoilers')}</button>
            )}
          </div>
          <h2 style={{ margin: '4px 0' }}>{selectedArticle.title}</h2>
          {selectedArticle.author && <div class="small muted">{t('comp.author', { name: selectedArticle.author })}</div>}
          <RichTextView value={selectedArticle.content} revealSpoilers={revealSpoilers} />
          {selectedArticle.comments && selectedArticle.comments.length > 0 && (
            <div class="stack" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
              <strong>{t('comp.commentsCount', { count: selectedArticle.comments.length })}</strong>
              {selectedArticle.comments.map((c) => (
                <div key={c.id} class="card inset" style={{ padding: '10px' }}>
                  {(c.author || c.createdAt) && (
                    <div class="row between small muted">
                      <span>{c.author || ''}</span>
                      <span>{c.createdAt ? formatUnixTs(c.createdAt) : ''}</span>
                    </div>
                  )}
                  <RichTextView value={c.content} revealSpoilers={revealSpoilers} />
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive 1: thread-list */}
      {!selectedArticle && activeTab?.primitive === 'thread-list' && (
        <div class="stack">
          <div class="row between">
            <div class="row" style={{ gap: '6px' }}>
              {(activeTab.sortOptions || []).map((opt) => (
                <button key={opt.value} class={sortMode === opt.value ? 'primary' : ''} onClick={() => setSortMode(opt.value)}>
                  {opt.label}
                </button>
              ))}
            </div>
            <div class="row" style={{ gap: '6px' }}>
              {activeTab.spoilerToggle && (
                <button onClick={() => setRevealSpoilers((v) => !v)}>{revealSpoilers ? t('comp.hideSpoilersShort') : t('comp.showSpoilersShort')}</button>
              )}
              <button onClick={() => { setLoadingPolls(0); void loadThreads(true); }}>{t('common.refresh')}</button>
            </div>
          </div>

          {threads?.status === 'loading' && (
            <div class="card row between muted">
              <span>{loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingContent')}</span>
              {loadingPolls >= MAX_LOADING_POLLS && (
                <button onClick={() => { setLoadingPolls(0); void loadThreads(true); }}>{t('common.retry')}</button>
              )}
            </div>
          )}
          {threads?.status === 'error' && <div class="banner err">{threads.error}</div>}
          {(threads?.status === 'unmatched' || threads?.status === 'conflict') && (
            <div class="card stack">
              <div>
                {threads.status === 'conflict'
                  ? (activeTab.conflictMessage || t('comp.conflictFallback'))
                  : (activeTab.emptyMessage || t('comp.emptyThreads'))}
              </div>
              {activeTab.emptyActionLabel && (
                <button class="primary" onClick={() => jumpToActionTab(activeTab.emptyActionTabId, activeTab.emptyActionTarget)}>
                  {activeTab.emptyActionLabel}
                </button>
              )}
            </div>
          )}
          {threads?.status === 'ready' && (
            <div class="stack">
              {(threads.metaLabel || threads.total !== undefined) && (
                <div class="small muted">
                  {threads.metaLabel || ''}{threads.total !== undefined ? t('comp.totalItems', { count: threads.total }) : ''}
                </div>
              )}
              {(threads.items || []).map((th) => (
                <div key={th.id} class="card stack" style={{ gap: '8px' }}>
                  {(th.author || th.createdAt) && (
                    <div class="row between small muted">
                      <strong>{th.author || ''}</strong>
                      <span>{th.createdAt ? formatUnixTs(th.createdAt) : ''}</span>
                    </div>
                  )}
                  <RichTextView value={th.content} revealSpoilers={revealSpoilers} />
                  {th.replies && th.replies.length > 0 && (
                    <div class="stack" style={{ paddingLeft: '10px', borderLeft: '2px solid var(--border)', gap: '6px' }}>
                      {th.replies.map((rep) => (
                        <div key={rep.id} class="small">
                          {rep.author && <span class="muted">{rep.author}: </span>}
                          <RichTextView value={rep.content} revealSpoilers={revealSpoilers} />
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive 2: article-list (stateless cursor pagination + ?id= query detail) */}
      {!selectedArticle && activeTab?.primitive === 'article-list' && (
        <div class="stack">
          {articles?.status === 'loading' && (
            <div class="card row between muted">
              <span>{loadingPolls >= MAX_LOADING_POLLS ? t('comp.loadingTimeout') : t('comp.loadingList')}</span>
              {loadingPolls >= MAX_LOADING_POLLS && (
                <button onClick={() => { setLoadingPolls(0); void loadArticles(''); }}>{t('common.retry')}</button>
              )}
            </div>
          )}
          {articles?.status === 'error' && <div class="banner err">{articles.error}</div>}
          {(articles?.status === 'unmatched' || articles?.status === 'conflict') && (
            <div class="card stack">
              <div>{activeTab.emptyMessage || t('comp.emptyArticles')}</div>
              {activeTab.emptyActionLabel && (
                <button class="primary" onClick={() => jumpToActionTab(activeTab.emptyActionTabId, activeTab.emptyActionTarget)}>
                  {activeTab.emptyActionLabel}
                </button>
              )}
            </div>
          )}
          {articles?.status === 'ready' && (
            <div class="stack">
              {(articles.items || []).map((rv) => (
                <div
                  key={rv.id}
                  class="card stack"
                  style={{ cursor: activeTab.detailEndpoint ? 'pointer' : 'default', gap: '6px' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.detailEndpoint) return;
                    setActionErr('');
                    try {
                      const d = await compGet<ArticleDetail>(
                        `${extBase}${activeTab.detailEndpoint}?id=${encodeURIComponent(rv.id)}`,
                      );
                      setSelectedArticle(d);
                    } catch (e) {
                      setActionErr(t('comp.articleLoadErr', { msg: (e as Error).message }));
                    }
                  }}
                >
                  <strong>{rv.title}</strong>
                  {(rv.author || rv.replies !== undefined) && (
                    <div class="small muted">
                      {rv.author || ''}{rv.author && rv.replies !== undefined ? ' · ' : ''}{rv.replies !== undefined ? t('comp.repliesCount', { count: rv.replies }) : ''}
                    </div>
                  )}
                  {rv.summary && <div class="small">{rv.summary}</div>}
                </div>
              ))}
              {articles.nextCursor && (
                <button onClick={() => void loadArticles(articles.nextCursor)}>{t('comp.loadMore')}</button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Primitive 3: browser (searchable?, initialLoad?, N-level breadcrumbs, leaf select) */}
      {!selectedArticle && activeTab?.primitive === 'browser' && (
        <div class="card stack">
          <div class="row between" style={{ gap: '6px', flexWrap: 'wrap' }}>
            <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
              {activeTab.targets && activeTab.targets.length > 0 ? (
                activeTab.targets.map((tg) => (
                  <button
                    key={tg.id}
                    class={activeBrowseTarget?.id === tg.id ? 'primary' : ''}
                    onClick={() => {
                      setBrowseTarget(tg.id);
                      setBreadcrumbs([]);
                      setBrowseNodes([]);
                      setBrowseMsg('');
                    }}
                  >
                    {tg.label}
                  </button>
                ))
              ) : (
                <strong class="small muted">{activeTab.title || activeTab.label}</strong>
              )}
            </div>
            <button onClick={() => void refreshCurrentTab()}>{t('common.refresh')}</button>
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
                onClick={() => {
                  setBreadcrumbs([]);
                  if (browseInitialLoad || browseQuery.trim()) {
                    void loadBrowse({ q: browseQuery.trim() });
                  } else {
                    setBrowseNodes([]);
                  }
                }}
              >
                {t('comp.rootDir')}
              </button>
              {breadcrumbs.map((bc, idx) => (
                <button
                  key={bc.id}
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

          {browseMsg && <div class="banner small">{browseMsg}</div>}

          <div class="stack">
            {browseNodes.map((node) => {
              const rowActions = (node.actions || []).slice(0, 2);
              return (
                <div key={node.id} class="row" style={{ gap: '6px', alignItems: 'stretch' }}>
                  <button
                    class={node.active ? 'primary' : ''}
                    style={{ textAlign: 'left', flex: 1, minWidth: 0 }}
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
                        const res = await compPost<{ ok?: boolean; message?: string; state?: ExtState; refreshView?: boolean }>(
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
                        if (res.state) setExtState(res.state);
                        const msg = res.message || t('comp.selectedFallback', { title: node.title });
                        if (res.refreshView) {
                          setActionMsg(msg);
                          void refreshCurrentTab();
                        } else {
                          setBrowseMsg(msg);
                        }
                        if (browseSwitchToTabId) {
                          setActiveTabId(browseSwitchToTabId);
                        }
                      } catch (err) {
                        setActionErr(t('comp.selectErr', { msg: (err as Error).message }));
                      }
                    }}
                  >
                    <div class="row between" style={{ gap: '8px' }}>
                      <div class="row" style={{ gap: '6px', minWidth: 0 }}>
                        {node.badge && <span class="badge">{node.badge}</span>}
                        <strong style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>{node.title}</strong>
                      </div>
                      {node.expandable && <span class="small muted">→</span>}
                    </div>
                    {node.subtitle && <div class="small muted">{node.subtitle}</div>}
                  </button>
                  {rowActions.length > 0 && (
                    <div class="row" style={{ gap: '4px', flexShrink: 0 }}>
                      {rowActions.map((act) => {
                        const key = `${act.actionId}:${node.id}`;
                        return (
                          <button
                            key={act.actionId}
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
          </div>
        </div>
      )}

      {/* Primitive 4: controls (metrics + toggles + sliders + selects + steppers + actions) */}
      {!selectedArticle && activeTab?.primitive === 'controls' && (
        <div class="card stack">
          <div class="row between">
            <strong>{activeTab.title || activeTab.label}</strong>
            <div class="row" style={{ gap: '6px' }}>
              {(activeTab.toggles || []).map((tg) => {
                const cur = Boolean(extState[tg.key]);
                return (
                  <button
                    key={tg.key}
                    class={cur ? 'primary' : ''}
                    onClick={() => queueExtTune({ [tg.key]: !cur }, true)}
                  >
                    {cur ? tg.onLabel : tg.offLabel}
                  </button>
                );
              })}
            </div>
          </div>

          {activeTab.metrics && activeTab.metrics.length > 0 && (
            <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
              {activeTab.metrics.map((m) => (
                <span key={m.stateKey} class="badge">
                  {m.label}：{String(extState[m.stateKey] ?? '-')}{m.unit || ''}
                </span>
              ))}
            </div>
          )}

          {(activeTab.sliders || []).map((sl) => {
            const raw = Number(extState[sl.key] ?? sl.min);
            const display = sl.format === 'percent'
              ? `${Math.round(raw * 100)}%`
              : `${raw}${sl.unit || ''}`;
            return (
              <div key={sl.key} class="stack" style={{ gap: '4px' }}>
                <div class="row between small">
                  <span>{sl.label}</span>
                  <span>{display}</span>
                </div>
                <input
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
            return (
              <div key={sel.key} class="row between">
                <span class="small">{sel.label}</span>
                <select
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
            const cur = Number(extState[st.stateKey] ?? 0);
            const u = st.unit || '';
            return (
              <div key={st.stateKey} class="row between">
                <span class="small">{st.label}：{cur >= 0 ? '+' : ''}{cur.toFixed(1)}{u}</span>
                <div class="row">
                  <button onClick={() => void sendExtAction(st.actionId, -st.step)}>-{st.step}{u}</button>
                  <button onClick={() => void sendExtAction(st.actionId, st.step)}>+{st.step}{u}</button>
                </div>
              </div>
            );
          })}

          {activeTab.actions && activeTab.actions.length > 0 && (
            <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
              {activeTab.actions.map((act) => (
                <button
                  key={act.actionId}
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

      {/* Unknown future primitive graceful downgrade */}
      {!selectedArticle && activeTab && !knownPrimitives.has(activeTab.primitive) && (
        <div class="card small muted">
          {t('comp.unsupportedPrimitive', { primitive: activeTab.primitive })}
        </div>
      )}

      {/* Sticky neutral bottom mini-remote (window playback via direct mpvSocket + ext quickActions via /ext/v1/companion/action) */}
      {mpvState && !offlineReading && (
        <div
          style={{
            position: 'fixed',
            left: 0,
            right: 0,
            bottom: 0,
            background: 'var(--panel)',
            borderTop: '1px solid var(--border)',
            boxShadow: '0 -4px 16px rgba(0, 0, 0, 0.08)',
            padding: '10px 14px',
          }}
        >
          <div style={{ maxWidth: '720px', margin: '0 auto' }} class="row between">
            <div class="small" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: '42%' }}>
              <div><strong>{formatTime(mpvState.timePos)}</strong> / {formatTime(mpvState.duration)}</div>
              <div class="muted">
                {t('comp.volume', { vol: Math.round(mpvState.volume) })}
                {manifest?.statusMetric && metricVal !== undefined
                  ? ` · ${manifest.statusMetric.label} ${String(metricVal)}${manifest.statusMetric.unit || ''}`
                  : ''}
              </div>
            </div>
            <div class="row" style={{ gap: '6px' }}>
              <button onClick={() => void sendPlayback('seek_rel', -5)}>-5s</button>
              <button class="primary" onClick={() => void sendPlayback('toggle_pause')}>
                {mpvState.paused ? t('comp.play') : t('comp.pause')}
              </button>
              <button onClick={() => void sendPlayback('seek_rel', 5)}>+5s</button>
              {(manifest?.quickActions || []).map((qa) => {
                const on = qa.stateKey ? Boolean(extState[qa.stateKey]) : true;
                return (
                  <button key={qa.actionId} onClick={() => void sendExtAction(qa.actionId, qa.value)}>
                    {on ? qa.onLabel : (qa.offLabel || qa.onLabel)}
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
