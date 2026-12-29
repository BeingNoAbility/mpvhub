import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import { isZhLocale, useI18n, type MessageKey } from '../i18n';
import { useUiMode } from './uiMode';
import { IconBolt, IconRefresh, IconShield } from '../shared/Icons';
import { ModalDialog, ToggleSwitch } from '../shared/Controls';
import {
  handleTabListKeyDown,
  type CASConflictPayload,
  type FileRevision,
  type PublicInstance,
} from '../shared/types';

function cleanDraftOptions(raw: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (v.trim() !== '') out[k] = v;
  }
  return out;
}

function formatChoiceLabel(c: ChoiceOption, locale: string, isSimple: boolean): string {
  const full = isZhLocale(locale) ? (c.label || c.labelEn || c.value) : (c.labelEn || c.label || c.value);
  if (!isSimple) return full;
  const m = full.match(/\(([^)]+)\)/);
  if (m && m[1]) {
    return m[1].replace(/\s*\/\s*libplacebo/i, '').trim();
  }
  return full;
}

interface ChoiceOption {
  value: string;
  label: string;
  labelEn?: string;
  supported: boolean;
  unsupportedReason?: string;
  unsupportedReasonEn?: string;
}

interface EnrichedOption {
  key: string;
  group: string;
  tier: 'basic' | 'standard';
  labelZh: string;
  labelEn: string;
  description: string;
  descriptionEn?: string;
  aliases?: string[];
  control: 'select' | 'bool' | 'number' | 'string';
  default: string;
  recommended?: string;
  min?: number;
  max?: number;
  step?: number;
  choices?: ChoiceOption[];
  livePreview: boolean;
  restartRequired: boolean;
  supportedByMpv: boolean;
  mpvDefault?: string;
  source: 'default' | 'user' | 'plugin' | 'managed';
  sourceLocation?: string;
  userLocation?: string;
  pluginSource?: string;
  pluginValue?: string;
  effectiveValue: string;
  userValue?: string;
  managedValue?: string;
  userAfterAnchor?: boolean;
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

const GROUPS: { id: string; labelKey: MessageKey }[] = [
  { id: 'all', labelKey: 'mpvconf.group.all' },
  { id: 'video', labelKey: 'mpvconf.group.video' },
  { id: 'hwdec', labelKey: 'mpvconf.group.hwdec' },
  { id: 'sub', labelKey: 'mpvconf.group.sub' },
  { id: 'audio', labelKey: 'mpvconf.group.audio' },
  { id: 'cache', labelKey: 'mpvconf.group.cache' },
  { id: 'ui', labelKey: 'mpvconf.group.ui' },
];

export default function MpvConfPanel({
  instances,
  activeInstance,
  telemetry,
  pendingFix,
  onClearPendingFix,
  onOpenStore,
  onOpenDoctor,
}: {
  instances: PublicInstance[];
  activeInstance?: PublicInstance | null;
  telemetry: PreviewStatus | null;
  pendingFix: { options: Record<string, string>; reason: string } | null;
  onClearPendingFix: () => void;
  onOpenStore?: () => void;
  onOpenDoctor?: () => void;
}) {
  const { t, locale } = useI18n();
  const { isSimple, isPro } = useUiMode();
  const [data, setData] = useState<MpvConfResp | null>(null);
  const [draft, setDraft] = useState<Record<string, string>>({});
  const [tier, setTier] = useState<'basic' | 'standard' | 'all'>('basic');
  const [group, setGroup] = useState('all');
  const [query, setQuery] = useState('');
  const [modifiedOnly, setModifiedOnly] = useState(false);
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
  const [showStoreNext, setShowStoreNext] = useState(false);
  const [showDoctorReturn, setShowDoctorReturn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [previewBusy, setPreviewBusy] = useState(false);
  const [previewOverride, setPreviewOverride] = useState<PreviewStatus | null>(null);

  const searchRef = useRef<HTMLInputElement | null>(null);
  const previewTimersRef = useRef<Record<string, number>>({});
  const targetInstance = activeInstance || instances[0] || null;
  const preview = previewOverride || telemetry || data?.preview || { active: false, mode: 'none', hwdecFallback: false, deltaDrops3s: 0, estimatedVfFps: 0, paused: false, telemetryGray: true, timePos: 0 };

  // Clear local optimistic preview hydration once a fresh SSE telemetry event arrives
  useEffect(() => {
    if (telemetry) setPreviewOverride(null);
  }, [telemetry]);

  // Clamp tier to basic when switching to Simple mode so newcomers stay in the clean Top 20 view
  const effectiveTier = isSimple ? 'basic' : tier;

  const closeStageModal = () => {
    setStaged(null);
    setConflict(null);
    setCommitReason('mpvhub-config-commit');
  };

  const loadConf = async () => {
    setLoading(true);
    setMsg(null);
    setStaged(null);
    setConflict(null);
    setCommitReason('mpvhub-config-commit');
    try {
      const resp = await adminGet<MpvConfResp>('/api/admin/mpvconf');
      setData(resp);
      setPreviewOverride(null);
      setDraft({ ...(resp.managedState?.globalOptions || {}) });
    } catch (e) {
      setMsg({ kind: 'err', text: t('mpvconf.loadErr', { msg: (e as Error).message }) });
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

  // Receive 1-click fix proposals from Config Doctor or Setup Wizard and immediately open Diff + Dry-run modal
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
    if (effectiveTier !== 'all') return;
    const timer = window.setTimeout(async () => {
      try {
        const res = await adminGet<{ options?: DynamicOpt[] }>(`/api/admin/env?all=1&limit=80&q=${encodeURIComponent(query)}`);
        setAllOpts(res.options || []);
      } catch { /* ignore */ }
    }, 150);
    return () => window.clearTimeout(timer);
  }, [effectiveTier, query]);

  const runStage = async (targetDraft: Record<string, string> = draft) => {
    setBusy(true);
    setMsg(null);
    setConflict(null);
    try {
      const res = await adminPost<{ mpvConfDiff: string; managedDiff: string; stagedManagedText: string; dryRun?: DryRunResult }>(
        '/api/admin/mpvconf/stage',
        { globalOptions: cleanDraftOptions(targetDraft) },
      );
      setStaged(res);
    } catch (e) {
      setMsg({ kind: 'err', text: t('mpvconf.stageErr', { msg: (e as Error).message }) });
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
      const reason = commitReason;
      const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/commit', {
        globalOptions: cleanDraftOptions(draft),
        expectedMpvConfRevision: overrideRevs?.mpvConf ?? data.mpvConfRevision,
        expectedManagedRevision: overrideRevs?.managed ?? data.managedRevision,
        reason,
      });
      setData(next);
      setDraft({ ...(next.managedState?.globalOptions || {}) });
      setStaged(null);
      setShowStoreNext(reason.startsWith('wizard-'));
      setShowDoctorReturn(reason.startsWith('doctor-fix'));
      setCommitReason('mpvhub-config-commit');
      setMsg({ kind: 'ok', text: isPro ? t('mpvconf.commitOk') : t('mpvconf.simpleCommitOk') });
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
        // Preserve `staged` (stagedManagedText & diff) so the conflict modal can copy the real rendered managed snippet.
        setConflict(err.body);
      } else if (err.status === 422 && err.body?.dryRun) {
        setStaged((prev) => prev ? { ...prev, dryRun: err.body?.dryRun } : { mpvConfDiff: '', managedDiff: '', stagedManagedText: '', dryRun: err.body?.dryRun });
        setMsg({ kind: 'err', text: t('mpvconf.dryRunBlocked') });
      } else {
        setMsg({ kind: 'err', text: t('mpvconf.commitErr', { msg: err.message }) });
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
        setMsg({ kind: 'err', text: t('mpvconf.previewApplyErr', { key, msg: (err as Error).message }) });
      });
    }, 100);
  };

  const resolveFallbackValue = (opt: EnrichedOption): string => (
    (opt.userAfterAnchor && opt.userValue)
      ? opt.userValue
      : (opt.pluginValue || opt.userValue || opt.mpvDefault || opt.default || '')
  );

  const setOptValue = (opt: EnrichedOption, val: string, removeFromDraft = false) => {
    const next = { ...draft };
    if (removeFromDraft || (val.trim() === '' && opt.control !== 'string')) {
      delete next[opt.key];
    } else {
      // Keep empty string in draft while actively editing a string field so non-empty fallback/effective values
      // do not snap back mid-keystroke; empty values are pruned on blur and stripped by cleanDraftOptions().
      next[opt.key] = val;
    }
    setDraft(next);
    if (preview.active && opt.livePreview) {
      const targetVal = removeFromDraft
        ? resolveFallbackValue(opt)
        : (val.trim() === '' ? (opt.control === 'string' ? '' : resolveFallbackValue(opt)) : val);
      if (targetVal !== '') {
        schedulePreviewApply(opt.key, targetVal);
      }
    }
  };

  const attachPreview = async () => {
    if (!targetInstance || previewBusy) return;
    setPreviewBusy(true);
    setMsg(null);
    try {
      const st = await adminPost<PreviewStatus>('/api/admin/preview/attach', { instanceId: targetInstance.instanceId });
      setPreviewOverride(st);
      setData((prev) => (prev ? { ...prev, preview: st } : prev));
      setMsg({ kind: 'ok', text: t('mpvconf.attachOk', { name: targetInstance.displayName }) });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setPreviewBusy(false);
    }
  };

  const startSandboxPreview = async () => {
    if (previewBusy) return;
    setPreviewBusy(true);
    setMsg(null);
    try {
      const st = await adminPost<PreviewStatus>('/api/admin/preview/sandbox', {
        globalOptions: cleanDraftOptions(draft),
        instanceId: targetInstance?.instanceId || '',
      });
      setPreviewOverride(st);
      setData((prev) => (prev ? { ...prev, preview: st } : prev));
      setMsg({ kind: 'ok', text: t('mpvconf.sandboxOk') });
    } catch (e) {
      setMsg({ kind: 'err', text: (e as Error).message });
    } finally {
      setPreviewBusy(false);
    }
  };

  const stopPreview = async () => {
    if (previewBusy) return;
    const prevMode = preview.mode;
    setPreviewBusy(true);
    setMsg(null);
    try {
      const st = await adminPost<PreviewStatus>('/api/admin/preview/stop', { commit: false });
      setPreviewOverride(st);
      setData((prev) => (prev ? { ...prev, preview: st } : prev));
      setMsg({ kind: 'ok', text: prevMode === 'external' ? t('mpvconf.stopExternalOk') : t('mpvconf.stopSandboxOk') });
    } catch (e) {
      setMsg({ kind: 'err', text: t('mpvconf.stopErr', { msg: (e as Error).message }) });
    } finally {
      setPreviewBusy(false);
    }
  };

  const catalogByKey = useMemo(() => {
    const m: Record<string, EnrichedOption> = {};
    for (const o of data?.catalog || []) m[o.key] = o;
    return m;
  }, [data]);

  const cleanDraft = useMemo(() => cleanDraftOptions(draft), [draft]);
  const modifiedCount = Object.keys(cleanDraft).length;

  const draftDelta = useMemo(() => {
    const committed = data?.managedState?.globalOptions || {};
    const added: Array<{ key: string; next: string }> = [];
    const modified: Array<{ key: string; prev: string; next: string }> = [];
    const removed: Array<{ key: string; prev: string }> = [];
    const allKeys = Array.from(new Set([...Object.keys(committed), ...Object.keys(cleanDraft)])).sort();
    for (const k of allKeys) {
      const inCommitted = Object.prototype.hasOwnProperty.call(committed, k);
      const inDraft = Object.prototype.hasOwnProperty.call(cleanDraft, k);
      if (!inCommitted && inDraft) {
        added.push({ key: k, next: cleanDraft[k] });
      } else if (inCommitted && !inDraft) {
        removed.push({ key: k, prev: committed[k] });
      } else if (inCommitted && inDraft && committed[k] !== cleanDraft[k]) {
        modified.push({ key: k, prev: committed[k], next: cleanDraft[k] });
      }
    }
    return {
      added,
      modified,
      removed,
      total: added.length + modified.length + removed.length,
    };
  }, [data?.managedState?.globalOptions, cleanDraft]);

  const isDirty = draftDelta.total > 0;

  const discardDraft = () => {
    if (!data) return;
    const committed = { ...(data.managedState?.globalOptions || {}) };
    const prevDraft = draft;
    setDraft(committed);
    setMsg({ kind: 'ok', text: t('mpvconf.draftDiscarded') });
    if (preview.active) {
      for (const key of new Set([...Object.keys(prevDraft), ...Object.keys(committed)])) {
        if (prevDraft[key] === committed[key]) continue;
        const opt = catalogByKey[key];
        if (!opt?.livePreview) continue;
        const targetVal = Object.prototype.hasOwnProperty.call(committed, key)
          ? committed[key]
          : resolveFallbackValue(opt);
        if (targetVal !== '') {
          schedulePreviewApply(key, targetVal);
        }
      }
    }
  };

  const filteredCatalog = useMemo(() => {
    if (!data) return [];
    const q = query.trim().toLowerCase();
    return data.catalog.filter((opt) => {
      if (q === '' && effectiveTier === 'basic' && opt.tier !== 'basic') return false;
      if (group !== 'all' && opt.group !== group) return false;
      if (isPro && modifiedOnly && !(opt.key in draft)) return false;
      if (q === '') return true;
      return (
        opt.key.toLowerCase().includes(q) ||
        opt.labelZh.toLowerCase().includes(q) ||
        opt.labelEn.toLowerCase().includes(q) ||
        (opt.aliases || []).some((a) => a.toLowerCase().includes(q))
      );
    });
  }, [data, effectiveTier, group, query, isPro, modifiedOnly, draft]);

  if (loading) return <div class="card muted" role="status" aria-live="polite">{t('mpvconf.loading')}</div>;
  if (!data) return <div class="card banner err" role="alert">{msg?.text || t('mpvconf.loadEmpty')}</div>;

  const isZh = isZhLocale(locale);
  const showPreviewBar = isPro || preview.active || Boolean(targetInstance);
  const tierIds = ['basic', 'standard', 'all'] as const;
  const groupIds = GROUPS.map((g) => g.id);

  return (
    <div class="stack">
      {/* Header + Telemetry Status Lights */}
      <div class="card stack" style={{ gap: '12px' }}>
        <div class="row between">
          <div>
            <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('mpvconf.title') : t('mpvconf.simpleTitle')}</h2>
            <div class="small muted">
              {isPro
                ? t('mpvconf.subtitle', {
                  dir: data.env.configDir,
                  ver: data.capabilities?.version || t('mpvconf.unknownVer'),
                  count: data.capabilities?.optionCount || 0,
                })
                : t('mpvconf.simpleSubtitle')}
            </div>
          </div>
          <div class="row">
            {isDirty && (
              <span class="badge warn">{t('mpvconf.dirtyBadge', { count: draftDelta.total })}</span>
            )}
            {isDirty && (
              <button type="button" disabled={busy} onClick={discardDraft}>
                {t('mpvconf.discardDraftBtn')}
              </button>
            )}
            {isPro && (
              <button type="button" aria-expanded={showSnaps ? 'true' : 'false'} onClick={() => setShowSnaps((v) => !v)}>
                {t('mpvconf.snapshotsBtn', { count: data.snapshots?.length || 0 })}
              </button>
            )}
            <button type="button" class="primary" onClick={() => void runStage()} disabled={busy}>
              {isPro ? t('mpvconf.stageBtn') : t('mpvconf.simpleStageBtn')}
            </button>
          </div>
        </div>

        {/* Live Preview & 3-Metric Telemetry Bar (shown in Pro, or when live window/preview is active) */}
        {showPreviewBar && (
          <div class="row between card inset" style={{ padding: '10px 14px' }}>
            <div class="row small">
              <span class={preview.active ? 'badge ok' : 'badge'}>
                {preview.active ? (preview.mode === 'sandbox' ? t('mpvconf.previewSandbox') : t('mpvconf.previewExternal')) : t('mpvconf.previewIdle')}
              </span>
              {preview.active && (
                <>
                  <span class={preview.hwdecFallback ? 'badge warn' : 'badge ok'}>
                    {t('mpvconf.hwdecLabel', {
                      val: `${preview.hwdecCurrent || t('mpvconf.hwdecSoft')}${preview.hwdecFallback ? t('mpvconf.hwdecFallback') : ''}`,
                    })}
                  </span>
                  <span class={preview.telemetryGray ? 'badge' : preview.deltaDrops3s > 3 ? 'badge err' : 'badge ok'}>
                    {t('mpvconf.dropsLabel', { val: preview.telemetryGray ? t('mpvconf.dropsGray') : preview.deltaDrops3s })}
                  </span>
                  <span class="badge">{t('mpvconf.fpsLabel', { val: preview.estimatedVfFps || 0 })}</span>
                </>
              )}
            </div>
            <div class="row">
              {!preview.active ? (
                <>
                  {targetInstance && (
                    <button type="button" disabled={previewBusy} onClick={() => void attachPreview()}>
                      <IconBolt size={13} />
                      <span>{t('mpvconf.attachBtn', { name: targetInstance.displayName }).replace(/^⚡\s*/, '')}</span>
                    </button>
                  )}
                  {isPro && (
                    <button type="button" disabled={previewBusy} onClick={() => void startSandboxPreview()}>
                      <IconRefresh size={13} />
                      <span>{t('mpvconf.sandboxBtn').replace(/^🔄\s*/, '')}</span>
                    </button>
                  )}
                </>
              ) : (
                <>
                  {isPro && preview.mode === 'external' && (
                    <button type="button" disabled={previewBusy} onClick={() => void startSandboxPreview()}>
                      <IconRefresh size={13} />
                      <span>{t('mpvconf.sandboxBtn').replace(/^🔄\s*/, '')}</span>
                    </button>
                  )}
                  <button type="button" class="danger" disabled={previewBusy} onClick={() => void stopPreview()}>
                    {t('mpvconf.stopBtn')}
                  </button>
                </>
              )}
            </div>
          </div>
        )}
      </div>

      {msg && (
        <div
          class={msg.kind === 'err' ? 'banner err' : 'banner ok'}
          role={msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={msg.kind === 'err' ? undefined : 'polite'}
        >
          {msg.text}
        </div>
      )}

      {showStoreNext && onOpenStore && (
        <div class="card inset row between" role="status" aria-live="polite" style={{ padding: '10px 14px' }}>
          <span class="small">{t('mpvconf.wizardNextStore')}</span>
          <button
            type="button"
            class="primary small"
            onClick={() => {
              setShowStoreNext(false);
              onOpenStore();
            }}
          >
            {t('mpvconf.wizardOpenStoreBtn')}
          </button>
        </div>
      )}

      {showDoctorReturn && onOpenDoctor && (
        <div class="card inset row between" role="status" aria-live="polite" style={{ padding: '10px 14px' }}>
          <span class="small">{isPro ? t('mpvconf.doctorReturnHint') : t('mpvconf.simpleDoctorReturnHint')}</span>
          <button
            type="button"
            class="primary small"
            onClick={() => {
              setShowDoctorReturn(false);
              onOpenDoctor();
            }}
          >
            {isPro ? t('mpvconf.doctorReturnBtn') : t('mpvconf.simpleDoctorReturnBtn')}
          </button>
        </div>
      )}

      {/* Snapshot Rollback Drawer */}
      {isPro && showSnaps && (
        <div class="card stack">
          <div class="row between">
            <strong>{t('mpvconf.snapsTitle')}</strong>
            <button type="button" class="ghost small" onClick={() => setShowSnaps(false)}>{t('common.collapse')}</button>
          </div>
          {!data.snapshots?.length ? (
            <div class="small muted">{t('mpvconf.snapsEmpty')}</div>
          ) : (
            data.snapshots.map((sn) => (
              <div key={sn.id} class="row between small card inset" style={{ padding: '8px 12px' }}>
                <div><strong>{sn.id}</strong> · <span class="muted">{sn.reason}</span></div>
                <button
                  type="button"
                  onClick={async () => {
                    setBusy(true);
                    try {
                      const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/rollback', { snapshotId: sn.id });
                      setData(next);
                      setDraft({ ...(next.managedState?.globalOptions || {}) });
                      setMsg({ kind: 'ok', text: t('mpvconf.rollbackOk', { id: sn.id }) });
                    } catch (e) { setMsg({ kind: 'err', text: (e as Error).message }); }
                    finally { setBusy(false); }
                  }}
                >
                  {t('mpvconf.rollbackBtn')}
                </button>
              </div>
            ))
          )}
        </div>
      )}

      {/* CAS 409 Conflict 3-Option Draft-Preserving Centered Modal */}
      {conflict && (
        <ModalDialog
          labelledBy="mpvconf-cas-title"
          canClose={!busy}
          onClose={() => setConflict(null)}
          style={{ borderColor: 'var(--warn)' }}
        >
          <div class="row between">
            <strong id="mpvconf-cas-title">{t('mpvconf.casTitle', { file: conflict.conflictFile ? ` · ${conflict.conflictFile}` : '' })}</strong>
            <button type="button" class="ghost small" disabled={busy} onClick={() => setConflict(null)}>
              {t('common.close')}
            </button>
          </div>
          <div class="small muted">{t('mpvconf.casDesc')}</div>
          {conflict.diskDiffFromExpected?.trim() ? (
            <DiffView diff={conflict.diskDiffFromExpected} title={t('mpvconf.casDiffTitle')} />
          ) : (
            <pre class="small" style={{ background: 'var(--diff-bg)', padding: '10px', borderRadius: '8px', overflow: 'auto', maxHeight: '180px' }}>
              {conflict.currentDiskText || t('mpvconf.casEmptyDisk')}
            </pre>
          )}
          {staged?.managedDiff?.trim() && (
            <details class="disclosure">
              <summary>▸ {t('mpvconf.casStagedDiffTitle')}</summary>
              <div style={{ marginTop: '8px' }}>
                <DiffView diff={staged.managedDiff} title={t('mpvconf.managedDiffTitle')} />
              </div>
            </details>
          )}
          <div class="row modal-footer-sticky" style={{ flexWrap: 'wrap' }}>
            <button type="button" disabled={busy} onClick={() => void loadConf()}>{t('mpvconf.casReload')}</button>
            <button
              type="button"
              class="primary"
              disabled={busy}
              onClick={() => void runCommit({
                mpvConf: conflict.actualMpvConfRevision ?? (conflict.conflictFile === 'mpv.conf' ? conflict.actualRevision : data.mpvConfRevision),
                managed: conflict.actualManagedRevision ?? (conflict.conflictFile !== 'mpv.conf' ? conflict.actualRevision : data.managedRevision),
              })}
            >
              {t('mpvconf.casForce')}
            </button>
            <button
              type="button"
              onClick={() => {
                const snippet = staged?.stagedManagedText || Object.entries(cleanDraft).map(([k, v]) => `${k}=${v}`).join('\n');
                const notifyCopied = () => setMsg({ kind: 'ok', text: t('mpvconf.casCopied') });
                if (navigator.clipboard?.writeText) {
                  void navigator.clipboard.writeText(snippet).then(notifyCopied).catch(() => {
                    const ta = document.createElement('textarea');
                    ta.value = snippet;
                    document.body.appendChild(ta);
                    ta.select();
                    document.execCommand('copy');
                    document.body.removeChild(ta);
                    notifyCopied();
                  });
                  return;
                }
                const ta = document.createElement('textarea');
                ta.value = snippet;
                document.body.appendChild(ta);
                ta.select();
                document.execCommand('copy');
                document.body.removeChild(ta);
                notifyCopied();
              }}
            >
              {t('mpvconf.casCopy')}
            </button>
          </div>
        </ModalDialog>
      )}

      {/* Filter Bar: Pro Tier Segmented Control + Search + Groups */}
      <div class="card stack" style={{ gap: '10px', padding: '14px 16px' }}>
        <div class="row between" style={{ gap: '10px' }}>
          {isPro ? (
            <div class="row" style={{ gap: '8px' }}>
              <div class="seg-group" role="tablist">
                <button
                  type="button"
                  role="tab"
                  aria-selected={tier === 'basic' ? 'true' : 'false'}
                  class={`seg-btn ${tier === 'basic' ? 'active' : ''}`}
                  onClick={() => setTier('basic')}
                  onKeyDown={(e) => handleTabListKeyDown(e, tierIds, tier, (id) => setTier(id as 'basic' | 'standard' | 'all'))}
                >
                  {t('mpvconf.tierBasic')}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={tier === 'standard' ? 'true' : 'false'}
                  class={`seg-btn ${tier === 'standard' ? 'active' : ''}`}
                  onClick={() => setTier('standard')}
                  onKeyDown={(e) => handleTabListKeyDown(e, tierIds, tier, (id) => setTier(id as 'basic' | 'standard' | 'all'))}
                >
                  {t('mpvconf.tierStandard')}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={tier === 'all' ? 'true' : 'false'}
                  class={`seg-btn ${tier === 'all' ? 'active' : ''}`}
                  onClick={() => setTier('all')}
                  onKeyDown={(e) => handleTabListKeyDown(e, tierIds, tier, (id) => setTier(id as 'basic' | 'standard' | 'all'))}
                >
                  {t('mpvconf.tierAll')}
                </button>
              </div>
              {tier !== 'all' && (
                <button
                  type="button"
                  aria-pressed={modifiedOnly ? 'true' : 'false'}
                  class={modifiedOnly ? 'primary' : 'ghost small'}
                  onClick={() => setModifiedOnly((v) => !v)}
                >
                  {t('mpvconf.modifiedOnly', { count: modifiedCount })}
                </button>
              )}
            </div>
          ) : (
            <div class="row" role="tablist" style={{ gap: '6px' }}>
              {GROUPS.map((g) => (
                <button
                  key={g.id}
                  type="button"
                  role="tab"
                  aria-selected={group === g.id ? 'true' : 'false'}
                  class={group === g.id ? 'primary' : 'ghost'}
                  style={{ padding: '5px 10px', fontSize: '12.5px' }}
                  onClick={() => setGroup(g.id)}
                  onKeyDown={(e) => handleTabListKeyDown(e, groupIds, group, setGroup)}
                >
                  {t(g.labelKey)}
                </button>
              ))}
            </div>
          )}
          <div style={{ minWidth: isPro ? '240px' : '200px', flex: isPro ? '0 1 320px' : '1 1 200px', maxWidth: isPro ? '320px' : '260px' }}>
            <input
              ref={searchRef}
              type="search"
              aria-label={isPro ? t('mpvconf.searchPlaceholder') : t('mpvconf.simpleSearchPlaceholder')}
              placeholder={isPro ? t('mpvconf.searchPlaceholder') : t('mpvconf.simpleSearchPlaceholder')}
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
            />
          </div>
        </div>
        {isPro && effectiveTier !== 'all' && (
          <div class="row" role="tablist" style={{ gap: '6px' }}>
            {GROUPS.map((g) => (
              <button
                key={g.id}
                type="button"
                role="tab"
                aria-selected={group === g.id ? 'true' : 'false'}
                class={group === g.id ? 'primary' : 'ghost'}
                style={{ padding: '5px 10px', fontSize: '12.5px' }}
                onClick={() => setGroup(g.id)}
                onKeyDown={(e) => handleTabListKeyDown(e, groupIds, group, setGroup)}
              >
                {t(g.labelKey)}
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Mode A/B: Curated Option Grid */}
      {effectiveTier !== 'all' ? (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(310px, 1fr))', gap: '12px' }}>
          {filteredCatalog.map((opt) => {
            const hasRawDraft = Object.prototype.hasOwnProperty.call(draft, opt.key);
            const hasDraft = Object.prototype.hasOwnProperty.call(cleanDraft, opt.key);
            const fallbackVal = resolveFallbackValue(opt);
            const curVal = hasRawDraft ? draft[opt.key] : (opt.source === 'managed' ? fallbackVal : opt.effectiveValue);
            const hasUserVal = Boolean(opt.userValue);
            const hasPluginVal = Boolean(opt.pluginValue);
            const isPluginEffective = !hasDraft && (
              opt.source === 'plugin' || (opt.source === 'managed' && !opt.userAfterAnchor && hasPluginVal)
            );
            const shadowedByPostAnchor = Boolean(opt.userAfterAnchor && hasDraft && hasUserVal);
            const postAnchorDiffers = Boolean(shadowedByPostAnchor && cleanDraft[opt.key] !== opt.userValue);
            const userLoc = opt.userLocation || opt.sourceLocation || 'mpv.conf';
            const sourceLabel = postAnchorDiffers
              ? (isPro
                ? t('mpvconf.srcUserOverride', { loc: userLoc })
                : t('mpvconf.srcSimpleUserOverride'))
              : shadowedByPostAnchor
                ? (isPro ? t('mpvconf.srcUser', { loc: userLoc }).trim() : t('mpvconf.srcSimpleUser'))
                : hasDraft
                  ? (isPro ? t('mpvconf.srcManaged') : t('mpvconf.srcSimpleManaged'))
                  : isPluginEffective
                    ? t('mpvconf.srcPlugin', { plugin: opt.pluginSource || 'plugin' })
                    : hasUserVal
                      ? (isPro ? t('mpvconf.srcUser', { loc: userLoc }).trim() : t('mpvconf.srcSimpleUser'))
                      : t('mpvconf.srcDefault');
            const sourceClass = shadowedByPostAnchor
              ? 'badge warn'
              : hasDraft
                ? 'badge ok'
                : isPluginEffective
                  ? 'badge accent'
                  : hasUserVal
                    ? 'badge warn'
                    : 'badge';
            const parsedNum = Number(curVal);
            const sliderVal = curVal !== '' && Number.isFinite(parsedNum) ? parsedNum : (opt.min ?? 0);
            const primaryLabel = isZh ? opt.labelZh : opt.labelEn;
            const desc = isZh ? opt.description : (opt.descriptionEn || '');
            const choices = opt.choices || [];
            const useSegSelect = opt.control === 'select'
              && choices.length >= 2 && choices.length <= 3
              && choices.some((c) => c.value === curVal)
              && choices.every((c) => formatChoiceLabel(c, locale, isSimple).length <= 14);
            const controlInputId = `mpvopt-${opt.key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
            const hasDirectInput = opt.control === 'number' || opt.control === 'string' || (opt.control === 'select' && !useSegSelect);

            return (
              <div
                key={opt.key}
                class="card stack"
                style={{
                  gap: '10px',
                  justifyContent: 'space-between',
                  opacity: opt.supportedByMpv ? 1 : 0.58,
                  ...(postAnchorDiffers ? { borderColor: 'var(--warn)' } : {}),
                }}
              >
                <div class="stack" style={{ gap: '6px' }}>
                  <div class="row between" style={{ flexWrap: 'nowrap', alignItems: 'flex-start', gap: '8px' }}>
                    <div style={{ minWidth: 0, flex: 1 }}>
                      {hasDirectInput ? (
                        <label htmlFor={controlInputId} style={{ display: 'block', fontWeight: 700 }}>{primaryLabel}</label>
                      ) : (
                        <strong style={{ display: 'block' }}>{primaryLabel}</strong>
                      )}
                      {isPro && (
                        <div class="small muted" style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                          <code>{opt.key}</code>
                        </div>
                      )}
                    </div>
                    <div class="row" style={{ gap: '4px', flexWrap: 'nowrap', flexShrink: 0 }}>
                      {(isPro || hasDraft || isPluginEffective || hasUserVal) && <span class={sourceClass}>{sourceLabel}</span>}
                      {isPro && (
                        <span class="badge" title={opt.livePreview ? t('mpvconf.tipLive') : t('mpvconf.tipRestart')}>
                          {opt.livePreview ? <IconBolt size={11} /> : <IconRefresh size={11} />}
                        </span>
                      )}
                      {hasDraft && (
                        <button
                          type="button"
                          class="ghost"
                          title={t('mpvconf.tipUnmanage')}
                          aria-label={`${t('mpvconf.tipUnmanage')}: ${primaryLabel}`}
                          style={{ padding: '2px 6px', lineHeight: 1 }}
                          onClick={() => setOptValue(opt, '', true)}
                        >
                          ×
                        </button>
                      )}
                    </div>
                  </div>
                  {desc && <div class="small muted">{desc}</div>}
                  {postAnchorDiffers && (
                    <div class="small" style={{ color: 'var(--warn-text)' }}>
                      {t('mpvconf.postAnchorWarn', { loc: userLoc, val: opt.userValue || '' })}
                    </div>
                  )}
                </div>

                <div>
                  {opt.control === 'bool' && (
                    <ToggleSwitch
                      checked={curVal === 'yes' || curVal === 'true'}
                      disabled={!opt.supportedByMpv}
                      labelOn={t('common.enabled')}
                      labelOff={t('common.disabled')}
                      ariaLabel={primaryLabel}
                      onChange={(on) => setOptValue(opt, on ? 'yes' : 'no')}
                    />
                  )}
                  {opt.control === 'select' && (
                    useSegSelect ? (
                      <div class="seg-group full" role="group" aria-label={primaryLabel}>
                        {choices.map((c) => {
                          const cLabel = formatChoiceLabel(c, locale, isSimple);
                          const unReason = isZh ? (c.unsupportedReason || c.unsupportedReasonEn || '') : (c.unsupportedReasonEn || c.unsupportedReason || '');
                          return (
                            <button
                              key={c.value}
                              type="button"
                              aria-pressed={curVal === c.value ? 'true' : 'false'}
                              class={`seg-btn ${curVal === c.value ? 'active' : ''}`}
                              disabled={!opt.supportedByMpv || !c.supported}
                              title={!c.supported ? unReason : c.value}
                              onClick={() => setOptValue(opt, c.value)}
                            >
                              {cLabel}
                            </button>
                          );
                        })}
                      </div>
                    ) : (
                      <select id={controlInputId} value={curVal} disabled={!opt.supportedByMpv} onChange={(e) => setOptValue(opt, (e.target as HTMLSelectElement).value)}>
                        {curVal === '' && !choices.some((c) => c.value === '') && (
                          <option value="">{t('mpvconf.mpvDefaultOption')}</option>
                        )}
                        {!choices.some((c) => c.value === curVal) && curVal && (
                          <option value={curVal}>{t('mpvconf.currentVal', { val: curVal })}</option>
                        )}
                        {choices.map((c) => {
                          const cLabel = formatChoiceLabel(c, locale, isSimple);
                          const unReason = isZh ? (c.unsupportedReason || c.unsupportedReasonEn || '') : (c.unsupportedReasonEn || c.unsupportedReason || '');
                          return (
                            <option key={c.value} value={c.value} disabled={!c.supported}>
                              {cLabel}{!c.supported ? t('mpvconf.unavailable', { reason: unReason }) : ''}
                            </option>
                          );
                        })}
                      </select>
                    )
                  )}
                  {opt.control === 'number' && (
                    <div class="row">
                      <input
                        id={controlInputId}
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
                      id={controlInputId}
                      type="text"
                      disabled={!opt.supportedByMpv}
                      value={curVal}
                      onInput={(e) => setOptValue(opt, (e.target as HTMLInputElement).value)}
                      onBlur={() => {
                        if (Object.prototype.hasOwnProperty.call(draft, opt.key) && draft[opt.key].trim() === '') {
                          setOptValue(opt, '', true);
                        }
                      }}
                    />
                  )}
                </div>
              </div>
            );
          })}
        </div>
      ) : (
        /* Mode C (Pro): Full Dynamic `mpv --list-options` Search */
        <div class="card stack">
          <div class="small muted">{t('mpvconf.allHint')}</div>
          {allOpts.map((o) => (
            <div key={o.name} class="row between small" style={{ borderBottom: '1px solid var(--border)', paddingBottom: '8px' }}>
              <div>
                <label htmlFor={`mpvall-${o.name}`}><code>--{o.name}</code></label>{' '}
                {o.deprecated && <span class="badge warn">{t('mpvconf.deprecated')}</span>}
                <div class="muted">{o.rawSpec}</div>
              </div>
              <div class="row" style={{ minWidth: '220px' }}>
                <input
                  id={`mpvall-${o.name}`}
                  type="text"
                  placeholder={o.default || t('mpvconf.enterValPlaceholder')}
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

      {/* Centered Modal: Staging Diff & Real mpv Dry-run (never jumps/pushes the option grid!) */}
      {staged && !conflict && (
        <ModalDialog
          labelledBy="mpvconf-stage-title"
          canClose={!busy}
          onClose={closeStageModal}
        >
          <div class="row between">
            <div class="row">
              <h3 id="mpvconf-stage-title" style={{ margin: 0 }}>{isPro ? t('mpvconf.stageTitle') : t('mpvconf.simpleModalTitle')}</h3>
              {staged.dryRun && (
                <span class={staged.dryRun.ok ? 'badge ok' : 'badge err'}>
                  {staged.dryRun.ok && <IconShield size={12} />}
                  {staged.dryRun.ok
                    ? (isPro ? t('mpvconf.dryRunOk') : t('mpvconf.simpleDryRunOk'))
                    : t('mpvconf.dryRunFail', { count: staged.dryRun.issues?.length || 1 })}
                </span>
              )}
            </div>
            <button type="button" class="ghost small" disabled={busy} onClick={closeStageModal}>{t('common.close')}</button>
          </div>

          {staged.dryRun?.issues && staged.dryRun.issues.length > 0 && (
            <div class="banner err stack small" role="alert" style={{ gap: '4px' }}>
              {staged.dryRun.issues.map((iss, idx) => (
                <div key={idx}>[{iss.severity}] {iss.file ? `${iss.file}:L${iss.line} ` : ''}{iss.message}</div>
              ))}
            </div>
          )}

          {isSimple ? (
            <div class="stack">
              <div class="small muted">
                {draftDelta.total > 0
                  ? t('mpvconf.simpleDeltaSummary', {
                    added: draftDelta.added.length,
                    modified: draftDelta.modified.length,
                    removed: draftDelta.removed.length,
                  })
                  : t('mpvconf.simpleNoDelta')}
              </div>
              {draftDelta.added.length > 0 && (
                <div class="card inset stack" style={{ gap: '6px', padding: '12px' }}>
                  <strong class="small" style={{ color: 'var(--ok-text)' }}>
                    {t('mpvconf.deltaAddedHeading', { count: draftDelta.added.length })}
                  </strong>
                  {draftDelta.added.map(({ key, next }) => {
                    const opt = catalogByKey[key];
                    const lbl = opt ? (isZh ? opt.labelZh : opt.labelEn) : key;
                    return (
                      <div key={key} class="row between small">
                        <span>{lbl}</span>
                        <span class="badge ok">+ {next}</span>
                      </div>
                    );
                  })}
                </div>
              )}
              {draftDelta.modified.length > 0 && (
                <div class="card inset stack" style={{ gap: '6px', padding: '12px' }}>
                  <strong class="small" style={{ color: 'var(--warn-text)' }}>
                    {t('mpvconf.deltaModifiedHeading', { count: draftDelta.modified.length })}
                  </strong>
                  {draftDelta.modified.map(({ key, prev, next }) => {
                    const opt = catalogByKey[key];
                    const lbl = opt ? (isZh ? opt.labelZh : opt.labelEn) : key;
                    return (
                      <div key={key} class="row between small">
                        <span>{lbl}</span>
                        <span class="row" style={{ gap: '6px' }}>
                          <span class="badge">{prev}</span>
                          <span class="muted">→</span>
                          <span class="badge warn">{next}</span>
                        </span>
                      </div>
                    );
                  })}
                </div>
              )}
              {draftDelta.removed.length > 0 && (
                <div class="card inset stack" style={{ gap: '6px', padding: '12px' }}>
                  <strong class="small" style={{ color: 'var(--err-text)' }}>
                    {t('mpvconf.deltaRemovedHeading', { count: draftDelta.removed.length })}
                  </strong>
                  {draftDelta.removed.map(({ key, prev }) => {
                    const opt = catalogByKey[key];
                    const lbl = opt ? (isZh ? opt.labelZh : opt.labelEn) : key;
                    return (
                      <div key={key} class="row between small">
                        <span>{lbl}</span>
                        <span class="badge err">- {prev}</span>
                      </div>
                    );
                  })}
                </div>
              )}
              <details class="disclosure">
                <summary>▸ {t('mpvconf.showRawDiff')}</summary>
                <div class="stack" style={{ marginTop: '10px' }}>
                  <DiffView diff={staged.mpvConfDiff} title={t('mpvconf.mpvConfDiffTitle')} />
                  <DiffView diff={staged.managedDiff} title={t('mpvconf.managedDiffTitle')} />
                </div>
              </details>
            </div>
          ) : (
            <div class="stack">
              <DiffView diff={staged.mpvConfDiff} title={t('mpvconf.mpvConfDiffTitle')} />
              <DiffView diff={staged.managedDiff} title={t('mpvconf.managedDiffTitle')} />
            </div>
          )}

          <div class="row between modal-footer-sticky">
            <span class="small muted" style={{ flex: '1 1 240px' }}>{isPro ? t('store.modalFooterHint') : t('mpvconf.simpleModalFooter')}</span>
            <div class="row" style={{ flexShrink: 0 }}>
              <button type="button" disabled={busy} onClick={closeStageModal}>{t('common.cancel')}</button>
              <button
                type="button"
                class="primary"
                disabled={busy || (staged.dryRun && !staged.dryRun.ok)}
                onClick={() => void runCommit()}
              >
                {busy ? t('common.saving') : (isPro ? t('mpvconf.commitBtn') : t('mpvconf.simpleCommitBtn'))}
              </button>
            </div>
          </div>
        </ModalDialog>
      )}
    </div>
  );
}
