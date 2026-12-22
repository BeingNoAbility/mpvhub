import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import type { CASConflictPayload, FileRevision, PublicInstance } from '../shared/types';

interface ChoiceOption {
  value: string;
  label: string;
  supported: boolean;
  unsupportedReason?: string;
}

interface EnrichedOption {
  key: string;
  group: string;
  tier: 'basic' | 'standard';
  labelZh: string;
  labelEn: string;
  description: string;
  aliases?: string[];
  control: 'select' | 'bool' | 'number' | 'string';
  default: string;
  min?: number;
  max?: number;
  step?: number;
  choices?: ChoiceOption[];
  livePreview: boolean;
  restartRequired: boolean;
  supportedByMpv: boolean;
  mpvDefault?: string;
  source: 'default' | 'user' | 'managed';
  sourceLocation?: string;
  effectiveValue: string;
  userValue?: string;
  managedValue?: string;
}

interface SnapshotMeta {
  id: string;
  reason: string;
  createdAt: number;
}

interface DryRunResult {
  ok: boolean;
  exitCode: number;
  issues?: { severity: string; file?: string; line?: number; message: string }[];
}

export interface PreviewStatus {
  active: boolean;
  mode: 'none' | 'external' | 'sandbox';
  instanceId?: string;
  expectedHwdec?: string;
  hwdecCurrent?: string;
  hwdecFallback: boolean;
  deltaDrops3s: number;
  estimatedVfFps: number;
  voConfigured?: string;
  paused: boolean;
  telemetryGray: boolean;
  timePos: number;
  modifiedProps?: string[];
}

interface MpvConfResp {
  env: { configDir: string; mpvBin: string; mpvFound: boolean; configSource: string };
  capabilities?: { version: string; optionCount: number };
  catalog: EnrichedOption[];
  managedState: { globalOptions: Record<string, string> };
  mpvConfRevision: FileRevision;
  managedRevision: FileRevision;
  snapshots?: SnapshotMeta[];
  preview: PreviewStatus;
}

interface DynamicOpt {
  name: string;
  type: string;
  rawSpec: string;
  default?: string;
  deprecated?: boolean;
}

const GROUPS = [
  { id: 'all', label: '全部' },
  { id: 'video', label: '画质与渲染' },
  { id: 'hwdec', label: '硬件解码' },
  { id: 'sub', label: '字幕与字体' },
  { id: 'audio', label: '音频输出' },
  { id: 'cache', label: '缓存与网络' },
  { id: 'ui', label: '界面与行为' },
];

export default function MpvConfPanel({
  instances,
  activeInstance,
  telemetry,
  pendingFix,
  onClearPendingFix,
}: {
  instances: PublicInstance[];
  activeInstance?: PublicInstance | null;
  telemetry: PreviewStatus | null;
  pendingFix: { options: Record<string, string>; reason: string } | null;
  onClearPendingFix: () => void;
}) {
  const [data, setData] = useState<MpvConfResp | null>(null);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [tier, setTier] = useState<'basic' | 'standard' | 'all'>('basic');
  const [group, setGroup] = useState('all');
  const [query, setQuery] = useState('');
  const [allOpts, setAllOpts] = useState<DynamicOpt[]>([]);
  const [loading, setLoading] = useState(true);
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  const [staged, setStaged] = useState<{ mpvConfDiff: string; managedDiff: string; stagedManagedText: string; dryRun?: DryRunResult } | null>(null);
  const [commitReason, setCommitReason] = useState('mpvhub-config-commit');
  const [conflict, setConflict] = useState<(CASConflictPayload & {
    conflictFile?: string;
    actualMpvConfRevision?: FileRevision;
    actualManagedRevision?: FileRevision;
    diskDiffFromExpected?: string;
  }) | null>(null);
  const [showSnaps, setShowSnaps] = useState(false);
  const [busy, setBusy] = useState(false);

  const searchRef = useRef<HTMLInputElement | null>(null);
  const previewTimersRef = useRef<Record<string, number>>({});
  const targetInstance = activeInstance || instances[0] || null;
  const preview = telemetry || data?.preview || { active: false, mode: 'none', hwdecFallback: false, deltaDrops3s: 0, estimatedVfFps: 0, paused: false, telemetryGray: true, timePos: 0 };

  const loadConf = async () => {
    setLoading(true);
    setMsg(null);
    setConflict(null);
    try {
      const resp = await adminGet<MpvConfResp>('/api/admin/mpvconf');
      setData(resp);
      setDraft({ ...(resp.managedState?.globalOptions || {}) });
    } catch (e) {
      setMsg({ kind: 'err', text: `读取配置失败: ${(e as Error).message}` });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadConf();
    return () => {
      Object.values(previewTimersRef.current).forEach((id) => window.clearTimeout(id));
    };
  }, []);

  // Ctrl+K bilingual search shortcut
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Receive 1-click fix proposals from Config Doctor and immediately stage Diff + Dry-run
  useEffect(() => {
    if (!pendingFix || !data) return;
    const nextDraft = { ...draft, ...pendingFix.options };
    setDraft(nextDraft);
    setCommitReason(pendingFix.reason);
    onClearPendingFix();
    void runStage(nextDraft);
  }, [pendingFix, data]);

  // Dynamic mpv --list-options search when in 'all' mode
  useEffect(() => {
    if (tier !== 'all') return;
    const t = window.setTimeout(async () => {
      try {
        const res = await adminGet<{ options?: DynamicOpt[] }>(`/api/admin/env?all=1&limit=80&q=${encodeURIComponent(query)}`);
        setAllOpts(res.options || []);
      } catch { /* ignore */ }
    }, 150);
    return () => window.clearTimeout(t);
  }, [tier, query]);

  const runStage = async (targetDraft: Record<string, string> = draft) => {
    setBusy(true);
    setMsg(null);
    setConflict(null);
    try {
      const res = await adminPost<{ mpvConfDiff: string; managedDiff: string; stagedManagedText: string; dryRun?: DryRunResult }>(
        '/api/admin/mpvconf/stage',
        { globalOptions: targetDraft },
      );
      setStaged(res);
    } catch (e) {
      setMsg({ kind: 'err', text: `预检失败: ${(e as Error).message}` });
    } finally {
      setBusy(false);
    }
  };

  const runCommit = async (overrideRevs?: { mpvConf?: FileRevision; managed?: FileRevision }) => {
    if (!data) return;
    setBusy(true);
    setMsg(null);
    setConflict(null);
    try {
      const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/commit', {
        globalOptions: draft,
        expectedMpvConfRevision: overrideRevs?.mpvConf ?? data.mpvConfRevision,
        expectedManagedRevision: overrideRevs?.managed ?? data.managedRevision,
        reason: commitReason,
      });
      setData(next);
      setDraft({ ...(next.managedState?.globalOptions || {}) });
      setStaged(null);
      setMsg({ kind: 'ok', text: '已通过 mpv 实机 Dry-run，自动创建事务快照并原子提交配置！' });
    } catch (e) {
      const err = e as Error & {
        status?: number;
        body?: CASConflictPayload & {
          conflictFile?: string;
          actualMpvConfRevision?: FileRevision;
          actualManagedRevision?: FileRevision;
          diskDiffFromExpected?: string;
          dryRun?: DryRunResult;
        };
      };
      if (err.status === 409 && err.body) {
        setConflict(err.body);
      } else if (err.status === 422 && err.body?.dryRun) {
        setStaged((prev) => prev ? { ...prev, dryRun: err.body?.dryRun } : { mpvConfDiff: '', managedDiff: '', stagedManagedText: '', dryRun: err.body?.dryRun });
        setMsg({ kind: 'err', text: 'mpv 实机 Dry-run 校验未通过，已拦截落盘！请查看下方错误详情。' });
      } else {
        setMsg({ kind: 'err', text: `提交失败: ${err.message}` });
      }
    } finally {
      setBusy(false);
    }
  };

  const schedulePreviewApply = (key: string, val: string) => {
    if (previewTimersRef.current[key]) {
      window.clearTimeout(previewTimersRef.current[key]);
    }
    previewTimersRef.current[key] = window.setTimeout(() => {
      delete previewTimersRef.current[key];
      void adminPost('/api/admin/preview/apply', { key, value: val }).catch((err) => {
        setMsg({ kind: 'err', text: `热预览属性 ${key} 失败: ${(err as Error).message}` });
      });
    }, 100);
  };

  const setOptValue = (opt: EnrichedOption, val: string, removeFromDraft = false) => {
    const next = { ...draft };
    if (removeFromDraft || (val === '' && opt.control !== 'string')) {
      delete next[opt.key];
    } else {
      next[opt.key] = val;
    }
    setDraft(next);
    if (preview.active && opt.livePreview) {
      const targetVal = (removeFromDraft || val === '') ? (opt.userValue || opt.mpvDefault || opt.default || '') : val;
      if (targetVal !== '') {
        schedulePreviewApply(opt.key, targetVal);
      }
    }
  };

  const filteredCatalog = useMemo(() => {
    if (!data) return [];
    const q = query.trim().toLowerCase();
    return data.catalog.filter((opt) => {
      if (q === '' && tier === 'basic' && opt.tier !== 'basic') return false;
      if (group !== 'all' && opt.group !== group) return false;
      if (q === '') return true;
      return (
        opt.key.toLowerCase().includes(q) ||
        opt.labelZh.toLowerCase().includes(q) ||
        opt.labelEn.toLowerCase().includes(q) ||
        (opt.aliases || []).some((a) => a.toLowerCase().includes(q))
      );
    });
  }, [data, tier, group, query]);

  if (loading) return <div class="card muted">正在自省本机 mpv 能力并解析配置...</div>;
  if (!data) return <div class="card banner err">{msg?.text || '无法读取 mpv 配置'}</div>;

  return (
    <div class="stack" style={{ paddingBottom: '64px' }}>
      {/* Header + Telemetry Status Lights */}
      <div class="card stack" style={{ gap: '10px' }}>
        <div class="row between">
          <div>
            <h2 style={{ margin: '0 0 4px' }}>mpv 无损可视化配置</h2>
            <div class="small muted">
              目录：<code>{data.env.configDir}</code> · mpv {data.capabilities?.version || '未知'}（已自省 {data.capabilities?.optionCount || 0} 项动态参数）
            </div>
          </div>
          <div class="row">
            <button onClick={() => setShowSnaps((v) => !v)}>快照回滚 ({data.snapshots?.length || 0})</button>
            <button class="primary" onClick={() => void runStage()} disabled={busy}>
              预览 Diff &amp; Dry-run 校验
            </button>
          </div>
        </div>

        {/* Live Preview & 3-Metric Telemetry Bar */}
        <div class="row between card" style={{ background: '#11151e', padding: '10px 12px' }}>
          <div class="row small">
            <span class={preview.active ? 'badge ok' : 'badge'}>
              {preview.active ? (preview.mode === 'sandbox' ? '沙盒试看中' : '外部热预览中（不杀主进程）') : '预览未启动'}
            </span>
            {preview.active && (
              <>
                <span class={preview.hwdecFallback ? 'badge warn' : 'badge ok'}>
                  硬解：{preview.hwdecCurrent || '软解'}{preview.hwdecFallback ? '（已回退！）' : ''}
                </span>
                <span class={preview.telemetryGray ? 'badge' : preview.deltaDrops3s > 3 ? 'badge err' : 'badge ok'}>
                  Δ掉帧/3s：{preview.telemetryGray ? '暂停/跳转灰态' : preview.deltaDrops3s}
                </span>
                <span class="badge">帧率：{preview.estimatedVfFps || 0} fps</span>
              </>
            )}
          </div>
          <div class="row">
            {!preview.active ? (
              <>
                {targetInstance && (
                  <button
                    onClick={async () => {
                      try {
                        await adminPost('/api/admin/preview/attach', { instanceId: targetInstance.instanceId });
                        setMsg({ kind: 'ok', text: `已附着到 ${targetInstance.displayName}（仅开放 ⚡ 热预览，取消即原子还原）` });
                      } catch (e) { setMsg({ kind: 'err', text: (e as Error).message }); }
                    }}
                  >
                    ⚡ 附着窗口热预览 ({targetInstance.displayName})
                  </button>
                )}
                <button
                  onClick={async () => {
                    try {
                      await adminPost('/api/admin/preview/sandbox', {
                        globalOptions: draft,
                        instanceId: targetInstance?.instanceId || '',
                      });
                      setMsg({ kind: 'ok', text: '已启动独立沙盒试看窗口（完整加载暂存配置、插件补丁与当前播放进度）' });
                    } catch (e) { setMsg({ kind: 'err', text: (e as Error).message }); }
                  }}
                >
                  🔄 启动独立沙盒试看
                </button>
              </>
            ) : (
              <button
                class="danger"
                onClick={async () => {
                  try {
                    await adminPost('/api/admin/preview/stop', { commit: false });
                    setMsg({ kind: 'ok', text: preview.mode === 'external' ? '已停止预览并原子回滚全部临时修改的属性' : '已关闭沙盒试看窗口' });
                  } catch (e) {
                    setMsg({ kind: 'err', text: `停止预览失败: ${(e as Error).message}` });
                  }
                }}
              >
                停止并撤销临时预览
              </button>
            )}
          </div>
        </div>
      </div>

      {msg && <div class={msg.kind === 'err' ? 'banner err' : 'banner'}>{msg.text}</div>}

      {/* Snapshot Rollback Drawer */}
      {showSnaps && (
        <div class="card stack">
          <div class="row between">
            <strong>事务快照历史（一键字节级原子回滚）</strong>
            <button onClick={() => setShowSnaps(false)}>收起</button>
          </div>
          {!data.snapshots?.length ? (
            <div class="small muted">暂无历史快照（首次提交配置时自动生成）。</div>
          ) : (
            data.snapshots.map((sn) => (
              <div key={sn.id} class="row between small card" style={{ background: '#11151e', padding: '8px 12px' }}>
                <div><strong>{sn.id}</strong> · <span class="muted">{sn.reason}</span></div>
                <button
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/rollback', { snapshotId: sn.id });
                      setData(next);
                      setDraft({ ...(next.managedState?.globalOptions || {}) });
                      setMsg({ kind: 'ok', text: `已回滚至快照 ${sn.id}` });
                    } catch (e) { setMsg({ kind: 'err', text: (e as Error).message }); }
                    finally { setBusy(false); }
                  }}
                >
                  回滚至此快照
                </button>
              </div>
            ))
          )}
        </div>
      )}

      {/* CAS 409 Conflict 3-Option Draft-Preserving Modal */}
      {conflict && (
        <div class="card stack" style={{ borderColor: 'var(--warn)' }}>
          <strong>检测到磁盘外部修改冲突（HTTP 409 CAS Conflict{conflict.conflictFile ? ` · ${conflict.conflictFile}` : ''}）</strong>
          <div class="small muted">文件在你打开后被外部编辑器修改，你的表单草稿已完整保留：</div>
          {conflict.diskDiffFromExpected?.trim() ? (
            <DiffView diff={conflict.diskDiffFromExpected} title="磁盘最新态与当前草稿差异" />
          ) : (
            <pre class="small" style={{ background: '#0c0f15', padding: '10px', borderRadius: '8px', overflow: 'auto', maxHeight: '180px' }}>
              {conflict.currentDiskText || '(磁盘文件已为空或被外部删除)'}
            </pre>
          )}
          <div class="row">
            <button onClick={() => void loadConf()}>1. 放弃草稿重载磁盘最新态</button>
            <button
              class="primary"
              onClick={() => void runCommit({
                mpvConf: conflict.actualMpvConfRevision ?? (conflict.conflictFile === 'mpv.conf' ? conflict.actualRevision : data.mpvConfRevision),
                managed: conflict.actualManagedRevision ?? (conflict.conflictFile !== 'mpv.conf' ? conflict.actualRevision : data.managedRevision),
              })}
            >
              2. 自动快照后强制覆盖磁盘
            </button>
            <button
              onClick={() => {
                const ta = document.createElement('textarea');
                ta.value = staged?.stagedManagedText || Object.entries(draft).map(([k, v]) => `${k}=${v}`).join('\n');
                document.body.appendChild(ta);
                ta.select();
                document.execCommand('copy');
                document.body.removeChild(ta);
                setMsg({ kind: 'ok', text: '已复制当前托管配置片段供手动合并' });
              }}
            >
              3. 复制托管配置片段
            </button>
          </div>
        </div>
      )}

      {/* Staging Diff + Real mpv Dry-run Drawer */}
      {staged && (
        <div class="card stack" style={{ borderColor: 'var(--accent)' }}>
          <div class="row between">
            <strong>提交前预检：Unified Diff &amp; 实机 mpv Dry-run</strong>
            <div class="row">
              {staged.dryRun && (
                <span class={staged.dryRun.ok ? 'badge ok' : 'badge err'}>
                  {staged.dryRun.ok ? 'Dry-run 通过' : `Dry-run 发现 ${staged.dryRun.issues?.length || 1} 项错误`}
                </span>
              )}
              <button onClick={() => setStaged(null)}>关闭预检</button>
              <button
                class="primary"
                disabled={busy || (staged.dryRun && !staged.dryRun.ok)}
                onClick={() => void runCommit()}
              >
                确认原子提交（自动建快照）
              </button>
            </div>
          </div>
          {staged.dryRun?.issues && staged.dryRun.issues.length > 0 && (
            <div class="banner err stack small" style={{ gap: '4px' }}>
              {staged.dryRun.issues.map((iss, idx) => (
                <div key={idx}>[{iss.severity}] {iss.file ? `${iss.file}:L${iss.line} ` : ''}{iss.message}</div>
              ))}
            </div>
          )}
          <DiffView diff={staged.mpvConfDiff} title="mpv.conf（仅挂载 [default]+include 锚点，零破坏原有配置）" />
          <DiffView diff={staged.managedDiff} title="~~/.mpvhub/managed.mpv.conf（声明式确定性托管区）" />
        </div>
      )}

      {/* Filter Bar: Tier + Ctrl+K Search + Groups */}
      <div class="card stack" style={{ gap: '10px' }}>
        <div class="row between">
          <div class="row">
            <button class={tier === 'basic' ? 'primary' : ''} onClick={() => setTier('basic')}>精简 (Top 20)</button>
            <button class={tier === 'standard' ? 'primary' : ''} onClick={() => setTier('standard')}>标准 (Top 65+)</button>
            <button class={tier === 'all' ? 'primary' : ''} onClick={() => setTier('all')}>全量自省检索</button>
          </div>
          <div style={{ minWidth: '260px', flex: 1, maxWidth: '380px' }}>
            <input
              ref={searchRef}
              type="search"
              placeholder="搜索参数名 / 中文别名 (Ctrl+K)..."
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
            />
          </div>
        </div>
        {tier !== 'all' && (
          <div class="row" style={{ gap: '6px' }}>
            {GROUPS.map((g) => (
              <button key={g.id} class={group === g.id ? 'primary' : ''} onClick={() => setGroup(g.id)}>
                {g.label}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Mode A/B: Curated Option Grid */}
      {tier !== 'all' ? (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: '12px' }}>
          {filteredCatalog.map((opt) => {
            const hasDraft = opt.key in draft;
            const fallbackVal = opt.userValue || opt.mpvDefault || opt.default || '';
            const curVal = hasDraft ? draft[opt.key] : (opt.source === 'managed' ? fallbackVal : opt.effectiveValue);
            const hasUserVal = Boolean(opt.userValue);
            const sourceLabel = hasDraft ? 'mpvhub 托管' : hasUserVal ? `用户手写 ${opt.sourceLocation || ''}`.trim() : '默认';
            const sourceClass = hasDraft ? 'badge ok' : hasUserVal ? 'badge warn' : 'badge';
            const parsedNum = Number(curVal);
            const sliderVal = curVal !== '' && Number.isFinite(parsedNum) ? parsedNum : (opt.min ?? 0);

            return (
              <div key={opt.key} class="card stack" style={{ gap: '8px', opacity: opt.supportedByMpv ? 1 : 0.6 }}>
                <div class="row between">
                  <div>
                    <strong>{opt.labelZh}</strong>
                    <div class="small muted"><code>{opt.key}</code> · {opt.labelEn}</div>
                  </div>
                  <div class="row" style={{ gap: '4px' }}>
                    <span class={sourceClass}>{sourceLabel}</span>
                    <span class="badge" title={opt.livePreview ? '支持热生效预览' : '需重启沙盒或 mpv 生效'}>
                      {opt.livePreview ? '⚡' : '🔄'}
                    </span>
                    {hasDraft && (
                      <button
                        title="移出托管（恢复用户或默认）"
                        style={{ padding: '2px 7px' }}
                        onClick={() => setOptValue(opt, '', true)}
                      >
                        ×
                      </button>
                    )}
                  </div>
                </div>

                <div class="small muted">{opt.description}</div>

                {opt.control === 'bool' && (
                  <select value={curVal} disabled={!opt.supportedByMpv} onChange={(e) => setOptValue(opt, (e.target as HTMLSelectElement).value)}>
                    <option value="yes">yes (开启)</option>
                    <option value="no">no (关闭)</option>
                  </select>
                )}
                {opt.control === 'select' && (
                  <select value={curVal} disabled={!opt.supportedByMpv} onChange={(e) => setOptValue(opt, (e.target as HTMLSelectElement).value)}>
                    {!opt.choices?.some((c) => c.value === curVal) && curVal && (
                      <option value={curVal}>{curVal} (当前值)</option>
                    )}
                    {(opt.choices || []).map((c) => (
                      <option key={c.value} value={c.value} disabled={!c.supported}>
                        {c.label}{!c.supported ? ` [不可用: ${c.unsupportedReason}]` : ''}
                      </option>
                    ))}
                  </select>
                )}
                {opt.control === 'number' && (
                  <div class="row">
                    <input
                      type="range"
                      disabled={!opt.supportedByMpv}
                      min={opt.min ?? 0}
                      max={opt.max ?? 100}
                      step={opt.step ?? 1}
                      value={sliderVal}
                      onInput={(e) => setOptValue(opt, (e.target as HTMLInputElement).value)}
                      style={{ flex: 1 }}
                    />
                    <span class="badge">{curVal}</span>
                  </div>
                )}
                {opt.control === 'string' && (
                  <input
                    type="text"
                    disabled={!opt.supportedByMpv}
                    value={curVal}
                    onInput={(e) => setOptValue(opt, (e.target as HTMLInputElement).value)}
                  />
                )}
              </div>
            );
          })}
        </div>
      ) : (
        /* Mode C: Full Dynamic `mpv --list-options` Search */
        <div class="card stack">
          <div class="small muted">实时检索本机 <code>mpv --list-options</code> 全部参数（点击任意参数加入托管草稿）：</div>
          {allOpts.map((o) => (
            <div key={o.name} class="row between small" style={{ borderBottom: '1px solid var(--border)', paddingBottom: '8px' }}>
              <div>
                <code>--{o.name}</code> {o.deprecated && <span class="badge warn">已弃用</span>}
                <div class="muted">{o.rawSpec}</div>
              </div>
              <div class="row" style={{ minWidth: '220px' }}>
                <input
                  type="text"
                  placeholder={o.default || '输入参数值'}
                  value={draft[o.name] || ''}
                  onInput={(e) => {
                    const v = (e.target as HTMLInputElement).value;
                    setDraft((prev) => {
                      const next = { ...prev };
                      if (!v.trim()) delete next[o.name];
                      else next[o.name] = v;
                      return next;
                    });
                  }}
                />
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
