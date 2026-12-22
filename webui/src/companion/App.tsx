import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { bootstrapCompanionSession, compGet, compPost, pairWithCode } from './api';
import { RichTextView } from '../shared/RichTextView';
import { formatTime, formatUnixTs, type PublicInstance, type RichText } from '../shared/types';

interface CompanionState {
  displayName: string;
  paused: boolean;
  timePos: number;
  duration: number;
  volume: number;
  danmakuEnabled: boolean;
  danmakuCount: number;
  danmakuOpacity: number;
  danmakuFontSize: number;
  offsetSec: number;
  bangumiSubjectTitle: string;
  bangumiEpisodeSort?: number;
}

interface ManifestTab {
  id: string;
  label: string;
  primitive: 'thread-list' | 'article-list' | 'search-picker' | 'quick-sliders';
  endpoint?: string;
  detailEndpoint?: string;
  searchEndpoint?: string;
  episodesEndpoint?: string;
  selectEndpoint?: string;
}

interface CompanionManifest {
  pluginId: string;
  displayName: string;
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

interface CommentsResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  subjectTitle?: string;
  episodeTitle?: string;
  episodeSort?: number;
  sortMode: string;
  total: number;
  threads: ThreadItem[];
}

interface ReviewSummary {
  id: number;
  blogId: number;
  author: string;
  title: string;
  summary: string;
  replies: number;
  updatedAt: number;
}

interface ReviewsResp {
  status: 'loading' | 'ready' | 'unmatched' | 'conflict' | 'error';
  error?: string;
  subjectTitle?: string;
  total: number;
  hasMore: boolean;
  reviews: ReviewSummary[];
}

interface ReviewDetail {
  blogId: number;
  title: string;
  author: string;
  content: RichText;
  comments: ReplyItem[];
}

export function App() {
  const [auth, setAuth] = useState<'loading' | 'ready' | 'pair'>('loading');
  const [pairCode, setPairCode] = useState('');
  const [pairErr, setPairErr] = useState('');

  const [instances, setInstances] = useState<PublicInstance[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [offlineReading, setOfflineReading] = useState(false);

  const [state, setState] = useState<CompanionState | null>(null);
  const [manifest, setManifest] = useState<CompanionManifest | null>(null);
  const [activeTabId, setActiveTabId] = useState('');

  // Thread list state
  const [sortMode, setSortMode] = useState<'default' | 'hot' | 'latest'>('default');
  const [revealSpoilers, setRevealSpoilers] = useState(false);
  const [comments, setComments] = useState<CommentsResp | null>(null);

  // Article list / detail state (preserved in offline read-only mode when mpv closes!)
  const [reviews, setReviews] = useState<ReviewsResp | null>(null);
  const [selectedReview, setSelectedReview] = useState<ReviewDetail | null>(null);

  // Two-level search picker state
  const [searchTarget, setSearchTarget] = useState<'bangumi' | 'danmaku'>('bangumi');
  const [searchKw, setSearchKw] = useState('');
  const [searchItems, setSearchItems] = useState<{ id: number; title: string; subtitle?: string }[]>([]);
  const [pickedAnime, setPickedAnime] = useState<{ id: number; title: string } | null>(null);
  const [episodes, setEpisodes] = useState<{ episodeId: number; episodeNumber: string; episodeTitle: string }[]>([]);
  const [searchMsg, setSearchMsg] = useState('');

  const esRef = useRef<EventSource | null>(null);
  const clientSeqRef = useRef(0);

  const activeInstance = useMemo(
    () => instances.find((i) => i.instanceId === selectedId) || null,
    [instances, selectedId],
  );
  const primaryExt = activeInstance?.extensions?.[0] || null;
  const extBase = activeInstance && primaryExt
    ? `/api/companion/instances/${encodeURIComponent(activeInstance.instanceId)}/ext/${primaryExt.pluginId}`
    : '';

  const connectSSE = () => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
    }
    const es = new EventSource('/api/companion/events');
    esRef.current = es;
    const handleInstances = (list: PublicInstance[]) => {
      setInstances(list);
      setSelectedId((prev) => {
        if (prev && list.some((i) => i.instanceId === prev)) {
          setOfflineReading(false);
          return prev;
        }
        // If user is reading a long review when the mpv window closes, keep reading in offline mode!
        if (prev && selectedReview) {
          setOfflineReading(true);
          return prev;
        }
        setOfflineReading(false);
        return list[0]?.instanceId || '';
      });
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
  };

  useEffect(() => {
    const onPageHide = () => {
      esRef.current?.close();
      esRef.current = null;
    };
    window.addEventListener('pagehide', onPageHide);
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
      window.removeEventListener('pagehide', onPageHide);
      onPageHide();
    };
  }, []);

  // Poll lightweight state for active window every 2.5s while visible.
  useEffect(() => {
    if (auth !== 'ready' || !selectedId || offlineReading) return;
    let alive = true;
    const refreshState = async () => {
      try {
        const st = await compGet<CompanionState>(`/api/companion/instances/${encodeURIComponent(selectedId)}/state`);
        if (alive) setState(st);
      } catch { /* handled by SSE */ }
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

  // Fetch plugin Companion manifest whenever active instance changes.
  useEffect(() => {
    if (!extBase || !primaryExt?.companionManifestEndpoint) {
      setManifest(null);
      return;
    }
    let alive = true;
    (async () => {
      try {
        const m = await compGet<CompanionManifest>(`${extBase}${primaryExt.companionManifestEndpoint}`);
        if (!alive) return;
        setManifest(m);
        setActiveTabId((prev) => (m.tabs.some((t) => t.id === prev) ? prev : m.tabs[0]?.id || ''));
      } catch { /* ignore */ }
    })();
    return () => { alive = false; };
  }, [extBase, primaryExt?.companionManifestEndpoint]);

  const activeTab = manifest?.tabs.find((t) => t.id === activeTabId) || null;

  const loadComments = async (refresh = false) => {
    if (!extBase || !activeTab?.endpoint) return;
    try {
      const q = `?sort=${sortMode}${refresh ? '&refresh=1' : ''}`;
      const data = await compGet<CommentsResp>(`${extBase}${activeTab.endpoint}${q}`);
      setComments(data);
    } catch (e) {
      setComments({ status: 'error', error: (e as Error).message, sortMode, total: 0, threads: [] });
    }
  };

  const loadReviews = async (more = false) => {
    if (!extBase || !activeTab?.endpoint) return;
    try {
      const data = await compGet<ReviewsResp>(`${extBase}${activeTab.endpoint}${more ? '?more=1' : ''}`);
      setReviews(data);
    } catch (e) {
      setReviews({ status: 'error', error: (e as Error).message, total: 0, hasMore: false, reviews: [] });
    }
  };

  useEffect(() => {
    if (!activeTab || offlineReading) return;
    if (activeTab.primitive === 'thread-list') {
      void loadComments(false);
    } else if (activeTab.primitive === 'article-list') {
      void loadReviews(false);
    }
  }, [activeTab?.id, activeTab?.primitive, sortMode, selectedId, offlineReading]);

  // Auto-recheck while lazy Bangumi attribution is in "loading" state.
  useEffect(() => {
    if (comments?.status !== 'loading' && reviews?.status !== 'loading') return;
    const t = window.setTimeout(() => {
      if (activeTab?.primitive === 'thread-list') void loadComments(false);
      if (activeTab?.primitive === 'article-list') void loadReviews(false);
    }, 1500);
    return () => window.clearTimeout(t);
  }, [comments?.status, reviews?.status, activeTab?.primitive]);

  const sendPlayback = async (action: string, value?: number) => {
    if (!selectedId || offlineReading) return;
    try {
      const next = await compPost<CompanionState>(
        `/api/companion/instances/${encodeURIComponent(selectedId)}/playback`,
        { action, value },
      );
      setState(next);
    } catch { /* ignore */ }
  };

  const sendQuickTune = async (patch: Record<string, unknown>) => {
    if (!extBase || !activeTab?.endpoint) return;
    const seq = ++clientSeqRef.current;
    try {
      const res = await compPost<{ state: CompanionState }>(`${extBase}${activeTab.endpoint}`, { ...patch, clientSeq: seq });
      if (res.state) setState(res.state);
    } catch { /* ignore */ }
  };

  const handlePairSubmit = async (e: Event) => {
    e.preventDefault();
    setPairErr('');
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

  const jumpToSearch = (target: 'bangumi' | 'danmaku') => {
    setSearchTarget(target);
    const tab = manifest?.tabs.find((t) => t.primitive === 'search-picker');
    if (tab) setActiveTabId(tab.id);
  };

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
                setSelectedReview(null);
                setSelectedId(inst.instanceId);
              }}
            >
              {inst.displayName}
            </button>
          ))
        )}
      </div>

      {offlineReading && (
        <div class="banner row between small">
          <span>原 mpv 窗口已关闭，当前保留只读离线阅读模式。</span>
          {instances[0] && (
            <button onClick={() => { setOfflineReading(false); setSelectedReview(null); setSelectedId(instances[0].instanceId); }}>
              切换至活跃窗口
            </button>
          )}
        </div>
      )}

      {/* Extension tabs */}
      {manifest && manifest.tabs.length > 0 && !selectedReview && (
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

      {/* Long Review Detail Reader (preserved even if mpv closes!) */}
      {selectedReview && (
        <div class="card stack">
          <div class="row between">
            <button onClick={() => setSelectedReview(null)}>← 返回列表</button>
            <button onClick={() => setRevealSpoilers((v) => !v)}>{revealSpoilers ? '隐藏剧透' : '显示全部剧透'}</button>
          </div>
          <h2 style={{ margin: '4px 0' }}>{selectedReview.title}</h2>
          <div class="small muted">作者：{selectedReview.author}</div>
          <RichTextView value={selectedReview.content} revealSpoilers={revealSpoilers} />
          {selectedReview.comments.length > 0 && (
            <div class="stack" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
              <strong>评论 ({selectedReview.comments.length})</strong>
              {selectedReview.comments.map((c) => (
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
      {!selectedReview && activeTab?.primitive === 'thread-list' && (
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
              <button onClick={() => void loadComments(true)}>刷新</button>
            </div>
          </div>

          {comments?.status === 'loading' && <div class="card muted">正在自动匹配并加载单集评论...</div>}
          {comments?.status === 'error' && <div class="banner err">{comments.error}</div>}
          {(comments?.status === 'unmatched' || comments?.status === 'conflict') && (
            <div class="card stack">
              <div>{comments.status === 'conflict' ? '检测到条目归属冲突，请手动确认：' : '当前集尚未匹配 Bangumi 条目'}</div>
              <button class="primary" onClick={() => jumpToSearch('bangumi')}>中文搜番绑定</button>
            </div>
          )}
          {comments?.status === 'ready' && (
            <div class="stack">
              <div class="small muted">
                {comments.subjectTitle} {comments.episodeSort ? `· 第${comments.episodeSort}话` : ''} {comments.episodeTitle}（共 {comments.total} 条）
              </div>
              {comments.threads.map((th) => (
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
      {!selectedReview && activeTab?.primitive === 'article-list' && (
        <div class="stack">
          {reviews?.status === 'loading' && <div class="card muted">正在加载条目长评...</div>}
          {reviews?.status === 'error' && <div class="banner err">{reviews.error}</div>}
          {(reviews?.status === 'unmatched' || reviews?.status === 'conflict') && (
            <div class="card stack">
              <div>尚未绑定 Bangumi 条目</div>
              <button class="primary" onClick={() => jumpToSearch('bangumi')}>中文搜番绑定</button>
            </div>
          )}
          {reviews?.status === 'ready' && (
            <div class="stack">
              {reviews.reviews.map((rv) => (
                <div
                  key={rv.blogId}
                  class="card stack"
                  style={{ cursor: 'pointer', gap: '6px' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.detailEndpoint) return;
                    const d = await compGet<ReviewDetail>(`${extBase}${activeTab.detailEndpoint}${rv.blogId}`);
                    setSelectedReview(d);
                  }}
                >
                  <strong>{rv.title}</strong>
                  <div class="small muted">{rv.author} · {rv.replies} 回复</div>
                  <div class="small">{rv.summary}</div>
                </div>
              ))}
              {reviews.hasMore && <button onClick={() => void loadReviews(true)}>加载更多长评</button>}
            </div>
          )}
        </div>
      )}

      {/* Primitive: search-picker (2-level anime -> episode) */}
      {!selectedReview && activeTab?.primitive === 'search-picker' && (
        <div class="card stack">
          <div class="row">
            <button class={searchTarget === 'bangumi' ? 'primary' : ''} onClick={() => { setSearchTarget('bangumi'); setPickedAnime(null); }}>
              Bangumi 评论条目标定
            </button>
            <button class={searchTarget === 'danmaku' ? 'primary' : ''} onClick={() => { setSearchTarget('danmaku'); setPickedAnime(null); }}>
              弹弹play 弹幕源
            </button>
          </div>
          <form
            class="row"
            onSubmit={async (e) => {
              e.preventDefault();
              if (!extBase || !activeTab.searchEndpoint || !searchKw.trim()) return;
              setSearchMsg('');
              setPickedAnime(null);
              try {
                const res = await compPost<{ items: { id: number; title: string; subtitle?: string }[] }>(
                  `${extBase}${activeTab.searchEndpoint}`,
                  { target: searchTarget, keyword: searchKw.trim() },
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
              placeholder="输入中文番剧名或 Bangumi 条目 ID"
              value={searchKw}
              onInput={(e) => setSearchKw((e.target as HTMLInputElement).value)}
              style={{ flex: 1 }}
            />
            <button type="submit" class="primary">搜索</button>
          </form>
          {searchMsg && <div class="banner small">{searchMsg}</div>}

          {pickedAnime ? (
            <div class="stack">
              <div class="row between">
                <strong>选择集数：{pickedAnime.title}</strong>
                <button onClick={() => setPickedAnime(null)}>返回番剧列表</button>
              </div>
              {episodes.map((ep) => (
                <button
                  key={ep.episodeId}
                  style={{ textAlign: 'left' }}
                  onClick={async () => {
                    if (!extBase || !activeTab.selectEndpoint) return;
                    await compPost(`${extBase}${activeTab.selectEndpoint}`, {
                      target: 'danmaku',
                      animeId: pickedAnime.id,
                      animeTitle: pickedAnime.title,
                      episodeId: ep.episodeId,
                      episodeNumber: ep.episodeNumber,
                      episodeTitle: ep.episodeTitle,
                    });
                    setSearchMsg(`已绑定弹幕：${pickedAnime.title} - 第${ep.episodeNumber}话`);
                    setPickedAnime(null);
                  }}
                >
                  第 {ep.episodeNumber} 话 · {ep.episodeTitle}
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
                    if (searchTarget === 'bangumi') {
                      await compPost(`${extBase}${activeTab.selectEndpoint}`, { target: 'bangumi', subjectId: it.id });
                      setSearchMsg(`已绑定 Bangumi：${it.title}`);
                      const cTab = manifest?.tabs.find((t) => t.primitive === 'thread-list');
                      if (cTab) setActiveTabId(cTab.id);
                    } else if (activeTab.episodesEndpoint) {
                      const res = await compGet<{ episodes: { episodeId: number; episodeNumber: string; episodeTitle: string }[] }>(
                        `${extBase}${activeTab.episodesEndpoint}${it.id}`,
                      );
                      setPickedAnime({ id: it.id, title: it.title });
                      setEpisodes(res.episodes || []);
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

      {/* Primitive: quick-sliders (in-memory only) */}
      {!selectedReview && activeTab?.primitive === 'quick-sliders' && state && (
        <div class="card stack">
          <div class="row between">
            <strong>实时弹幕微调（仅内存，不改盘）</strong>
            <button class={state.danmakuEnabled ? 'primary' : ''} onClick={() => void sendQuickTune({ danmakuEnabled: !state.danmakuEnabled })}>
              {state.danmakuEnabled ? '弹幕：开' : '弹幕：关'}
            </button>
          </div>
          <div class="stack" style={{ gap: '4px' }}>
            <div class="row between small"><span>透明度</span><span>{Math.round(state.danmakuOpacity * 100)}%</span></div>
            <input
              type="range" min={0.1} max={1} step={0.05} value={state.danmakuOpacity}
              onInput={(e) => void sendQuickTune({ danmakuOpacity: Number((e.target as HTMLInputElement).value) })}
            />
          </div>
          <div class="stack" style={{ gap: '4px' }}>
            <div class="row between small"><span>字号</span><span>{state.danmakuFontSize}px</span></div>
            <input
              type="range" min={18} max={64} step={2} value={state.danmakuFontSize}
              onInput={(e) => void sendQuickTune({ danmakuFontSize: Number((e.target as HTMLInputElement).value) })}
            />
          </div>
          <div class="row between">
            <span class="small">时间偏移：{state.offsetSec >= 0 ? '+' : ''}{state.offsetSec.toFixed(1)}s</span>
            <div class="row">
              <button onClick={() => void sendPlayback('offset_delta', -0.5)}>-0.5s</button>
              <button onClick={() => void sendPlayback('offset_delta', 0.5)}>+0.5s</button>
            </div>
          </div>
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
              <div class="muted">音量 {Math.round(state.volume)}% · 弹幕 {state.danmakuCount}</div>
            </div>
            <div class="row" style={{ gap: '6px' }}>
              <button onClick={() => void sendPlayback('seek_rel', -5)}>-5s</button>
              <button class="primary" onClick={() => void sendPlayback('toggle_pause')}>
                {state.paused ? '播放' : '暂停'}
              </button>
              <button onClick={() => void sendPlayback('seek_rel', 5)}>+5s</button>
              <button onClick={() => void sendPlayback('toggle_danmaku')}>
                {state.danmakuEnabled ? '关弹' : '开弹'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
