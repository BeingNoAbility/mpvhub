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
import { formatTime, formatUnixTs, type PublicInstance, type RichText } from '../shared/types';

interface CompanionState {
  displayName: string;
  paused: boolean;
  timePos: number;
  duration: number;
  volume: number;
  [key: string]: unknown;
}

interface SearchTargetSpec {
  id: string;
  label: string;
  placeholder?: string;
  twoLevel?: boolean;
  selectField?: string;
  backLabel?: string;
  switchToTabId?: string;
}

interface QuickToggleSpec {
  key: string;
  onLabel: string;
  offLabel: string;
}

interface QuickSliderSpec {
  key: string;
  label: string;
  min: number;
  max: number;
  step: number;
  format?: 'percent' | 'number';
  unit?: string;
}

interface QuickStepperSpec {
  label: string;
  stateKey: string;
  action: string;
  step: number;
  unit?: string;
}

interface QuickActionSpec {
  action: string;
  stateKey?: string;
  onLabel: string;
  offLabel?: string;
}

interface ManifestTab {
  id: string;
  label: string;
  primitive: 'thread-list' | 'article-list' | 'search-picker' | 'quick-sliders';
  endpoint?: string;
  detailEndpoint?: string;
  searchEndpoint?: string;
  childrenEndpoint?: string;
  selectEndpoint?: string;
  title?: string;
  emptyMessage?: string;
  conflictMessage?: string;
  searchActionLabel?: string;
  searchTarget?: string;
  targets?: SearchTargetSpec[];
  toggles?: QuickToggleSpec[];
  sliders?: QuickSliderSpec[];
  steppers?: QuickStepperSpec[];
}

interface CompanionManifest {
  pluginId: string;
  displayName: string;
  statusMetric?: { label: string; stateKey: string };
  quickActions?: QuickActionSpec[];
  tabs: ManifestTab[];
}

interface ReplyItem {
  id: number;
  author: string;
  createdAt: number;
  content: RichText;
}

interface ThreadItem {
  id: number;
  author: string;
  createdAt: number;
  content: RichText;
  replies: ReplyItem[];
  reactionCount: number;
}

interface ThreadListResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  metaLabel?: string;
  sortMode: string;
  total: number;
  items: ThreadItem[];
}

interface ArticleSummary {
  itemId: number;
  author: string;
  title: string;
  summary: string;
  replies: number;
  updatedAt: number;
}

interface ArticleListResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  metaLabel?: string;
  total: number;
  hasMore: boolean;
  items: ArticleSummary[];
}

interface ArticleDetail {
  itemId: number;
  title: string;
  author: string;
  content: RichText;
  comments: ReplyItem[];
}

interface ChildPickItem {
  itemId: number;
  itemCode: string;
  itemTitle: string;
}

const MAX_LOADING_POLLS = 8;

export function App() {
  const [auth, setAuth] = useState<'loading' | 'ready' | 'pair'>('loading');
  const [pairCode, setPairCode] = useState('');
  const [pairErr, setPairErr] = useState('');
  const [sseErr, setSseErr] = useState('');
  const [actionErr, setActionErr] = useState('');

  const [instances, setInstances] = useState<PublicInstance[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [selectedExtId, setSelectedExtId] = useState('');
  const [offlineReading, setOfflineReading] = useState(false);

  const [state, setState] = useState<CompanionState | null>(null);
  const [manifest, setManifest] = useState<CompanionManifest | null>(null);
  const [activeTabId, setActiveTabId] = useState('');

  // Generic thread-list state
  const [sortMode, setSortMode] = useState<'default' | 'hot' | 'latest'>('default');
  const [revealSpoilers, setRevealSpoilers] = useState(false);
  const [threads, setThreads] = useState<ThreadListResp | null>(null);
  const [loadingPolls, setLoadingPolls] = useState(0);

  // Generic article-list / detail reader state (preserved in offline mode if mpv closes)
  const [articles, setArticles] = useState<ArticleListResp | null>(null);
  const [selectedArticle, setSelectedArticle] = useState<ArticleDetail | null>(null);
  const selectedArticleRef = useRef<ArticleDetail | null>(null);
  selectedArticleRef.current = selectedArticle;
  const selectedIdRef = useRef<string>('');
  selectedIdRef.current = selectedId;

  // Generic 1-level / 2-level search-picker state
  const [searchTarget, setSearchTarget] = useState('');
  const [searchKw, setSearchKw] = useState('');
  const [searchItems, setSearchItems] = useState<{ id: number; title: string; subtitle?: string }[]>([]);
  const [pickedGroup, setPickedGroup] = useState<{ id: number; title: string } | null>(null);
  const [subItems, setSubItems] = useState<ChildPickItem[]>([]);
  const [searchMsg, setSearchMsg] = useState('');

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

    const handleInstances = (list: PublicInstance[]) => {
      sseFailCountRef.current = 0;
      setSseErr('');
      setInstances(list);
      const curId = selectedIdRef.current;
      if (curId && list.some((i) => i.instanceId === curId)) {
        setOfflineReading(false);
        return;
      }
      // Preserve offline reader cleanly using latest ref (no stale closure, no side-effects in state updater!)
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
    es.onerror = () => {
      sseFailCountRef.current += 1;
      if (sseFailCountRef.current >= 3) {
        closeSSE();
        void compGet('/api/companion/session')
          .then(() => {
            setSseErr('与电脑端副屏连接已断开（可能已停止副屏或网络切换），请点击重试或重新配对。');
          })
          .catch(() => {
            // 401 is intercepted globally by compGet -> returns cleanly to pairing screen.
            setSseErr('与电脑端副屏连接已断开（可能已停止副屏或网络切换），请点击重试或重新配对。');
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
      setState(null);
      setManifest(null);
      setSelectedArticle(null);
      setOfflineReading(false);
      setPairErr('会话已断开或已被电脑端撤销，请重新扫码或输入配对码。');
      setAuth('pair');
    });

    (async () => {
      const r = await bootstrapCompanionSession();
      if (!r.ok) {
        if (r.error) setPairErr(`配对失败：${r.error}`);
        setAuth('pair');
        return;
      }
      setAuth('ready');
      try {
        const res = await compGet<{ instances: PublicInstance[] }>('/api/companion/instances');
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

  useEffect(() => {
    if (auth !== 'ready' || !selectedId || offlineReading) return;
    let alive = true;
    const refreshState = async () => {
      if (Date.now() < draggingUntilRef.current) return;
      try {
        const st = await compGet<CompanionState>(`/api/companion/instances/${encodeURIComponent(selectedId)}/state`);
        if (alive && Date.now() >= draggingUntilRef.current) setState(st);
      } catch { /* handled by 401 handler / SSE */ }
    };
    void refreshState();
    const timer = window.setInterval(() => {
      if (!document.hidden) void refreshState();
    }, 2500);
    return () => {
      alive = false;
      window.clearInterval(timer);
    };
  }, [auth, selectedId, offlineReading]);

  useEffect(() => {
    if (!extBase || !activeExt?.companionManifestEndpoint) {
      setManifest(null);
      setThreads(null);
      setArticles(null);
      return;
    }
    let alive = true;
    (async () => {
      try {
        const m = await compGet<CompanionManifest>(`${extBase}${activeExt.companionManifestEndpoint}`);
        if (!alive) return;
        setManifest(m);
        setActiveTabId((prev) => (m.tabs.some((t) => t.id === prev) ? prev : m.tabs[0]?.id || ''));
        const pickerTab = m.tabs.find((t) => t.primitive === 'search-picker');
        if (pickerTab?.targets?.length) {
          setSearchTarget((prev) => (pickerTab.targets!.some((tg) => tg.id === prev) ? prev : pickerTab.targets![0].id));
        }
      } catch (e) {
        if (alive) setActionErr(`加载扩展清单失败：${(e as Error).message}`);
      }
    })();
    return () => { alive = false; };
  }, [extBase, activeExt?.companionManifestEndpoint]);

  const activeTab = manifest?.tabs.find((t) => t.id === activeTabId) || null;
  const activeSearchTarget = activeTab?.targets?.find((tg) => tg.id === searchTarget) || activeTab?.targets?.[0] || null;

  const loadThreads = async (refresh = false) => {
    if (!extBase || !activeTab?.endpoint) return;
    setActionErr('');
    try {
      const q = `?sort=${sortMode}${refresh ? '&refresh=1' : ''}`;
      const data = await compGet<ThreadListResp>(`${extBase}${activeTab.endpoint}${q}`);
      setThreads(data);
      if (data.status !== 'loading') setLoadingPolls(0);
    } catch (e) {
      setThreads({ status: 'error', error: (e as Error).message, sortMode, total: 0, items: [] });
    }
  };

  const loadArticles = async (more = false) => {
    if (!extBase || !activeTab?.endpoint) return;
    setActionErr('');
    try {
      const data = await compGet<ArticleListResp>(`${extBase}${activeTab.endpoint}${more ? '?more=1' : ''}`);
      setArticles(data);
      if (data.status !== 'loading') setLoadingPolls(0);
    } catch (e) {
      setArticles({ status: 'error', error: (e as Error).message, total: 0, hasMore: false, items: [] });
    }
  };

  useEffect(() => {
    if (!activeTab || offlineReading) return;
    setLoadingPolls(0);
    if (activeTab.primitive === 'thread-list') {
      void loadThreads(false);
    } else if (activeTab.primitive === 'article-list') {
      void loadArticles(false);
    }
  }, [activeTab?.id, activeTab?.primitive, sortMode, selectedId, activeExt?.pluginId, offlineReading]);

  // Bounded auto-recheck while extension lazy-loads remote metadata (stops after MAX_LOADING_POLLS).
  useEffect(() => {
    if (threads?.status !== 'loading' && articles?.status !== 'loading') return;
    if (loadingPolls >= MAX_LOADING_POLLS) return;
    const t = window.setTimeout(() => {
      setLoadingPolls((n) => n + 1);
      if (activeTab?.primitive === 'thread-list') void loadThreads(false);
      if (activeTab?.primitive === 'article-list') void loadArticles(false);
    }, 1500);
    return () => window.clearTimeout(t);
  }, [threads?.status, articles?.status, activeTab?.primitive, loadingPolls]);

  const sendPlayback = async (action: string, value?: number) => {
    if (!selectedId || offlineReading) return;
    setActionErr('');
    try {
      const next = await compPost<CompanionState>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/playback`,
        { action, value },
      );
      setState(next);
    } catch (e) {
      setActionErr(`播控操作失败：${(e as Error).message}`);
    }
  };

  const flushQuickTune = async () => {
    if (!extBase || !activeTab?.endpoint) return;
    const patch = { ...pendingTuneRef.current };
    if (Object.keys(patch).length === 0) return;
    pendingTuneRef.current = {};
    const seq = ++clientSeqRef.current;
    try {
      const res = await compPost<{ state: CompanionState }>(`${extBase}${activeTab.endpoint}`, { ...patch, clientSeq: seq });
      if (res.state && seq === clientSeqRef.current && Object.keys(pendingTuneRef.current).length === 0) setState(res.state);
    } catch (e) {
      setActionErr(`微调失败：${(e as Error).message}`);
    }
  };

  const queueQuickTune = (patch: Record<string, unknown>, immediate = false) => {
    draggingUntilRef.current = Date.now() + 800;
    setState((prev) => (prev ? { ...prev, ...patch } : prev));
    pendingTuneRef.current = { ...pendingTuneRef.current, ...patch };
    if (immediate) {
      if (tuneTimerRef.current !== null) {
        window.clearTimeout(tuneTimerRef.current);
        tuneTimerRef.current = null;
      }
      void flushQuickTune();
      return;
    }
    if (tuneTimerRef.current === null) {
      tuneTimerRef.current = window.setTimeout(() => {
        tuneTimerRef.current = null;
        void flushQuickTune();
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
          setPairErr('错误次数达到 5 次，当前配对码已作废，请在电脑端点击「刷新配对码」重试。');
        } else if (r.error === 'pairing_expired') {
          setPairErr('配对码已过期，请在电脑端重新生成。');
        } else {
          setPairErr(`配对码不正确（剩余机会 ${r.attemptsRemaining ?? 0} 次）`);
        }
        return;
      }
      setAuth('ready');
      const res = await compGet<{ instances: PublicInstance[] }>('/api/companion/instances');
      setInstances(res.instances || []);
      if (res.instances?.[0]) setSelectedId(res.instances[0].instanceId);
      connectSSE();
    } catch (err) {
      setPairErr(`网络异常：${(err as Error).message}`);
    }
  };

  if (auth === 'loading') {
    return <div style={{ padding: '40px', textAlign: 'center' }} class="muted">正在连接副屏会话...</div>;
  }

  if (auth === 'pair') {
    return (
      <div style={{ maxWidth: '420px', margin: '64px auto', padding: '0 16px' }}>
        <form class="card stack" onSubmit={handlePairSubmit}>
          <h2 style={{ margin: 0 }}>配对 mpvhub 手机副屏</h2>
          <div class="small muted">请扫描电脑端二维码，或输入 6 位临时配对码（60 秒有效）。</div>
          {pairErr && <div class="banner err small">{pairErr}</div>}
          <input
            type="text"
            inputMode="numeric"
            placeholder="输入 6 位数字配对码"
            maxLength={6}
            value={pairCode}
            onInput={(e) => setPairCode((e.target as HTMLInputElement).value)}
            style={{ fontSize: '20px', letterSpacing: '6px', textAlign: 'center' }}
          />
          <button type="submit" class="primary">确认配对</button>
        </form>
      </div>
    );
  }

  const jumpToSearch = (target?: string) => {
    const tab = manifest?.tabs.find((t) => t.primitive === 'search-picker');
    if (target) setSearchTarget(target);
    else if (tab?.targets?.[0]) setSearchTarget(tab.targets[0].id);
    if (tab) setActiveTabId(tab.id);
  };

  const metricVal = manifest?.statusMetric && state ? state[manifest.statusMetric.stateKey] : undefined;

  return (
    <div style={{ paddingBottom: '104px', maxWidth: '720px', margin: '0 auto', padding: '12px 12px 110px' }} class="stack">
      {/* Multi-window switcher bar */}
      <div class="row" style={{ overflowX: 'auto', flexWrap: 'nowrap', paddingBottom: '4px' }}>
        {instances.length === 0 ? (
          <span class="badge">暂无运行中的 mpv 窗口</span>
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

      {/* Multi-extension selector when an instance exposes >1 Companion extension */}
      {instanceExts.length > 1 && !selectedArticle && (
        <div class="row small" style={{ gap: '6px' }}>
          <span class="muted">扩展：</span>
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
          <button onClick={connectSSE}>重试连接</button>
        </div>
      )}

      {actionErr && (
        <div class="banner err row between small">
          <span>{actionErr}</span>
          <button onClick={() => setActionErr('')}>关闭</button>
        </div>
      )}

      {offlineReading && (
        <div class="banner row between small">
          <span>原 mpv 窗口已关闭，当前保留只读离线阅读模式。</span>
          {instances[0] && (
            <button onClick={() => { setOfflineReading(false); setSelectedArticle(null); setSelectedId(instances[0].instanceId); }}>
              切换至活跃窗口
            </button>
          )}
        </div>
      )}

      {/* Extension-declared tabs */}
      {manifest && manifest.tabs.length > 0 && !selectedArticle && (
        <div class="row" style={{ gap: '6px' }}>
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
          当前窗口为纯净 mpv 实例，可直接使用底部遥控栏控制播放、暂停、跳转与音量。
        </div>
      )}

      {/* Article Detail Reader */}
      {selectedArticle && (
        <div class="card stack">
          <div class="row between">
            <button onClick={() => setSelectedArticle(null)}>← 返回列表</button>
            <button onClick={() => setRevealSpoilers((v) => !v)}>{revealSpoilers ? '隐藏剧透' : '显示全部剧透'}</button>
          </div>
          <h2 style={{ margin: '4px 0' }}>{selectedArticle.title}</h2>
          <div class="small muted">作者：{selectedArticle.author}</div>
          <RichTextView value={selectedArticle.content} revealSpoilers={revealSpoilers} />
          {selectedArticle.comments.length > 0 && (
            <div class="stack" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
              <strong>评论 ({selectedArticle.comments.length})</strong>
              {selectedArticle.comments.map((c) => (
                <div key={c.id} class="card" style={{ background: '#11151e', padding: '10px' }}>
                  <div class="row between small muted">
                    <span>{c.author}</span>
                    <span>{formatUnixTs(c.createdAt)}</span>
                  </div>
                  <RichTextView value={c.content} revealSpoilers={revealSpoilers} />
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive: thread-list */}
      {!selectedArticle && activeTab?.primitive === 'thread-list' && (
        <div class="stack">
          <div class="row between">
            <div class="row" style={{ gap: '6px' }}>
              {(['default', 'hot', 'latest'] as const).map((m) => (
                <button key={m} class={sortMode === m ? 'primary' : ''} onClick={() => setSortMode(m)}>
                  {m === 'default' ? '默认' : m === 'hot' ? '热门' : '最新'}
                </button>
              ))}
            </div>
            <div class="row" style={{ gap: '6px' }}>
              <button onClick={() => setRevealSpoilers((v) => !v)}>{revealSpoilers ? '隐剧透' : '显剧透'}</button>
              <button onClick={() => { setLoadingPolls(0); void loadThreads(true); }}>刷新</button>
            </div>
          </div>

          {threads?.status === 'loading' && (
            <div class="card row between muted">
              <span>{loadingPolls >= MAX_LOADING_POLLS ? '匹配超时，请手动刷新或搜索绑定。' : '正在自动匹配并加载内容...'}</span>
              {loadingPolls >= MAX_LOADING_POLLS && (
                <button onClick={() => { setLoadingPolls(0); void loadThreads(true); }}>重试</button>
              )}
            </div>
          )}
          {threads?.status === 'error' && <div class="banner err">{threads.error}</div>}
          {(threads?.status === 'unmatched' || threads?.status === 'conflict') && (
            <div class="card stack">
              <div>
                {threads.status === 'conflict'
                  ? (activeTab.conflictMessage || '检测到条目冲突，请手动确认：')
                  : (activeTab.emptyMessage || '尚未匹配内容条目')}
              </div>
              <button class="primary" onClick={() => jumpToSearch(activeTab.searchTarget)}>
                {activeTab.searchActionLabel || '手动搜索绑定'}
              </button>
            </div>
          )}
          {threads?.status === 'ready' && (
            <div class="stack">
              <div class="small muted">
                {threads.metaLabel}（共 {threads.total} 条）
              </div>
              {(threads.items || []).map((th) => (
                <div key={th.id} class="card stack" style={{ gap: '8px' }}>
                  <div class="row between small muted">
                    <strong>{th.author}</strong>
                    <span>{formatUnixTs(th.createdAt)}</span>
                  </div>
                  <RichTextView value={th.content} revealSpoilers={revealSpoilers} />
                  {th.replies.length > 0 && (
                    <div class="stack" style={{ paddingLeft: '10px', borderLeft: '2px solid var(--border)', gap: '6px' }}>
                      {th.replies.map((rep) => (
                        <div key={rep.id} class="small">
                          <span class="muted">{rep.author}：</span>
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

      {/* Primitive: article-list */}
      {!selectedArticle && activeTab?.primitive === 'article-list' && (
        <div class="stack">
          {articles?.status === 'loading' && (
            <div class="card row between muted">
              <span>{loadingPolls >= MAX_LOADING_POLLS ? '加载超时，请手动重试。' : '正在加载文章列表...'}</span>
              {loadingPolls >= MAX_LOADING_POLLS && (
                <button onClick={() => { setLoadingPolls(0); void loadArticles(false); }}>重试</button>
              )}
            </div>
          )}
          {articles?.status === 'error' && <div class="banner err">{articles.error}</div>}
          {(articles?.status === 'unmatched' || articles?.status === 'conflict') && (
            <div class="card stack">
              <div>{activeTab.emptyMessage || '尚未绑定内容条目'}</div>
              <button class="primary" onClick={() => jumpToSearch(activeTab.searchTarget)}>
                {activeTab.searchActionLabel || '手动搜索绑定'}
              </button>
            </div>
          )}
          {articles?.status === 'ready' && (
            <div class="stack">
              {(articles.items || []).map((rv) => (
                <div
                  key={rv.itemId}
                  class="card stack"
                  style={{ cursor: 'pointer', gap: '6px' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.detailEndpoint) return;
                    setActionErr('');
                    try {
                      const d = await compGet<ArticleDetail>(`${extBase}${activeTab.detailEndpoint}${rv.itemId}`);
                      setSelectedArticle(d);
                    } catch (e) {
                      setActionErr(`加载全文失败：${(e as Error).message}`);
                    }
                  }}
                >
                  <strong>{rv.title}</strong>
                  <div class="small muted">{rv.author} · {rv.replies} 回复</div>
                  <div class="small">{rv.summary}</div>
                </div>
              ))}
              {articles.hasMore && <button onClick={() => void loadArticles(true)}>加载更多</button>}
            </div>
          )}
        </div>
      )}

      {/* Primitive: search-picker (1-level or 2-level, 100% neutral wire schema) */}
      {!selectedArticle && activeTab?.primitive === 'search-picker' && (
        <div class="card stack">
          {activeTab.targets && activeTab.targets.length > 0 && (
            <div class="row">
              {activeTab.targets.map((tg) => (
                <button
                  key={tg.id}
                  class={activeSearchTarget?.id === tg.id ? 'primary' : ''}
                  onClick={() => { setSearchTarget(tg.id); setPickedGroup(null); setSearchItems([]); }}
                >
                  {tg.label}
                </button>
              ))}
            </div>
          )}
          <form
            class="row"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!extBase || !activeTab.searchEndpoint || !searchKw.trim()) return;
              setSearchMsg('');
              setActionErr('');
              setPickedGroup(null);
              try {
                const res = await compPost<{ items: { id: number; title: string; subtitle?: string }[] }>(
                  `${extBase}${activeTab.searchEndpoint}`,
                  { target: activeSearchTarget?.id || '', keyword: searchKw.trim() },
                );
                setSearchItems(res.items || []);
                if (!res.items?.length) setSearchMsg('未找到匹配结果');
              } catch (err) {
                setSearchMsg((err as Error).message);
              }
            }}
          >
            <input
              type="search"
              placeholder={activeSearchTarget?.placeholder || '输入关键词搜索'}
              value={searchKw}
              onInput={(e) => setSearchKw((e.target as HTMLInputElement).value)}
              style={{ flex: 1 }}
            />
            <button type="submit" class="primary">搜索</button>
          </form>
          {searchMsg && <div class="banner small">{searchMsg}</div>}

          {pickedGroup ? (
            <div class="stack">
              <div class="row between">
                <strong>选择子项：{pickedGroup.title}</strong>
                <button onClick={() => setPickedGroup(null)}>{activeSearchTarget?.backLabel || '返回列表'}</button>
              </div>
              {subItems.map((ch) => (
                <button
                  key={ch.itemId}
                  style={{ textAlign: 'left' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.selectEndpoint) return;
                    setActionErr('');
                    try {
                      await compPost(`${extBase}${activeTab.selectEndpoint}`, {
                        target: activeSearchTarget?.id || '',
                        groupId: pickedGroup.id,
                        groupTitle: pickedGroup.title,
                        itemId: ch.itemId,
                        itemCode: ch.itemCode,
                        itemTitle: ch.itemTitle,
                      });
                      setSearchMsg(`已绑定：${pickedGroup.title} · #${ch.itemCode}`);
                      setPickedGroup(null);
                    } catch (err) {
                      setActionErr(`绑定失败：${(err as Error).message}`);
                    }
                  }}
                >
                  #{ch.itemCode} · {ch.itemTitle}
                </button>
              ))}
            </div>
          ) : (
            <div class="stack">
              {searchItems.map((it) => (
                <button
                  key={it.id}
                  style={{ textAlign: 'left' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.selectEndpoint) return;
                    setActionErr('');
                    try {
                      if (activeSearchTarget?.twoLevel && activeTab.childrenEndpoint) {
                        const res = await compGet<{ children: ChildPickItem[] }>(
                          `${extBase}${activeTab.childrenEndpoint}${it.id}`,
                        );
                        setPickedGroup({ id: it.id, title: it.title });
                        setSubItems(res.children || []);
                      } else {
                        const field = activeSearchTarget?.selectField || 'itemId';
                        await compPost(`${extBase}${activeTab.selectEndpoint}`, {
                          target: activeSearchTarget?.id || '',
                          [field]: it.id,
                        });
                        setSearchMsg(`已绑定：${it.title}`);
                        if (activeSearchTarget?.switchToTabId) {
                          setActiveTabId(activeSearchTarget.switchToTabId);
                        }
                      }
                    } catch (err) {
                      setActionErr(`操作失败：${(err as Error).message}`);
                    }
                  }}
                >
                  <div><strong>{it.title}</strong></div>
                  {it.subtitle && <div class="small muted">{it.subtitle}</div>}
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Primitive: quick-sliders (in-memory only, 100ms throttled + drag suppression) */}
      {!selectedArticle && activeTab?.primitive === 'quick-sliders' && state && (
        <div class="card stack">
          <div class="row between">
            <strong>{activeTab.title || activeTab.label}</strong>
            <div class="row">
              {(activeTab.toggles || []).map((tg) => {
                const cur = Boolean(state[tg.key]);
                return (
                  <button
                    key={tg.key}
                    class={cur ? 'primary' : ''}
                    onClick={() => queueQuickTune({ [tg.key]: !cur }, true)}
                  >
                    {cur ? tg.onLabel : tg.offLabel}
                  </button>
                );
              })}
            </div>
          </div>

          {(activeTab.sliders || []).map((sl) => {
            const raw = Number(state[sl.key] ?? sl.min);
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
                  onInput={(e) => queueQuickTune({ [sl.key]: Number((e.target as HTMLInputElement).value) })}
                />
              </div>
            );
          })}

          {(activeTab.steppers || []).map((st) => {
            const cur = Number(state[st.stateKey] ?? 0);
            const u = st.unit || '';
            return (
              <div key={st.stateKey} class="row between">
                <span class="small">{st.label}：{cur >= 0 ? '+' : ''}{cur.toFixed(1)}{u}</span>
                <div class="row">
                  <button onClick={() => void sendPlayback(st.action, -st.step)}>-{st.step}{u}</button>
                  <button onClick={() => void sendPlayback(st.action, st.step)}>+{st.step}{u}</button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Sticky neutral bottom mini-remote */}
      {state && !offlineReading && (
        <div
          style={{
            position: 'fixed',
            left: 0,
            right: 0,
            bottom: 0,
            background: 'rgba(18, 22, 31, 0.96)',
            borderTop: '1px solid var(--border)',
            padding: '10px 14px',
          }}
        >
          <div style={{ maxWidth: '720px', margin: '0 auto' }} class="row between">
            <div class="small" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: '42%' }}>
              <div><strong>{formatTime(state.timePos)}</strong> / {formatTime(state.duration)}</div>
              <div class="muted">
                音量 {Math.round(state.volume)}%
                {manifest?.statusMetric && metricVal !== undefined ? ` · ${manifest.statusMetric.label} ${String(metricVal)}` : ''}
              </div>
            </div>
            <div class="row" style={{ gap: '6px' }}>
              <button onClick={() => void sendPlayback('seek_rel', -5)}>-5s</button>
              <button class="primary" onClick={() => void sendPlayback('toggle_pause')}>
                {state.paused ? '播放' : '暂停'}
              </button>
              <button onClick={() => void sendPlayback('seek_rel', 5)}>+5s</button>
              {(manifest?.quickActions || []).map((qa) => {
                const on = qa.stateKey ? Boolean(state[qa.stateKey]) : true;
                return (
                  <button key={qa.action} onClick={() => void sendPlayback(qa.action)}>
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
