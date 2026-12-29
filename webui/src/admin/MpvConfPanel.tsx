import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { type MessageKey, type TemplateVars, useI18n } from '../i18n';
import type { PublicInstance } from '../shared/types';
import { adminGet, adminPost } from './api';
import { LanguagePresetCard } from './mpvconf/LanguagePresetCard';
import { MpvConfModals } from './mpvconf/MpvConfModals';
import {
  cleanDraftOptions,
  computeDraftDelta,
  type DynamicOpt,
  EMPTY_PREVIEW,
  filterMpvCatalog,
  type MpvConfConflict,
  type MpvConfResp,
  type PreviewStatus,
  resolveFallbackValue,
  type StagedMpvConf,
  updateDynamicDraftOption,
} from './mpvconf/mpvConfHelpers';
import { OptionCardGrid } from './mpvconf/OptionCardGrid';
import { PreviewTelemetryBar } from './mpvconf/PreviewTelemetryBar';
import {
  applyMpvOptValue,
  commitMpvConfDraft,
  discardMpvConfDraft,
  type MpvConfMutationsOpts,
  rollbackMpvConfSnapshot,
} from './mpvconf/useMpvConfMutations';
import { useUiMode } from './uiMode';

export type { PreviewStatus } from './mpvconf/mpvConfHelpers';

function useMpvConfEffects(opts: {
  effectiveTier: 'basic' | 'standard' | 'all';
  query: string;
  telemetry: PreviewStatus | null;
  pendingFix: { options: Record<string, string>; reason: string } | null;
  data: MpvConfResp | null;
  draftRef: { current: Record<string, string> };
  searchRef: { current: HTMLInputElement | null };
  previewTimersRef: { current: Record<string, number> };
  tRef: { current: (key: MessageKey, vars?: TemplateVars) => string };
  onClearPendingFix: () => void;
  setLoading: (v: boolean) => void;
  setBusy: (v: boolean) => void;
  setMsg: (m: { kind: 'ok' | 'err'; text: string } | null) => void;
  setStaged: (s: StagedMpvConf | null) => void;
  setConflict: (c: MpvConfConflict | null) => void;
  setData: (d: MpvConfResp) => void;
  setPreviewOverride: (st: PreviewStatus | null) => void;
  setDraft: (next: Record<string, string>) => void;
  setCommitReason: (reason: string) => void;
  setAllOpts: (opts: DynamicOpt[]) => void;
}) {
  const {
    effectiveTier,
    query,
    telemetry,
    pendingFix,
    data,
    draftRef,
    searchRef,
    previewTimersRef,
    tRef,
    onClearPendingFix,
    setLoading,
    setBusy,
    setMsg,
    setStaged,
    setConflict,
    setData,
    setPreviewOverride,
    setDraft,
    setCommitReason,
    setAllOpts,
  } = opts;

  const loadConf = useCallback(async () => {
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
      setMsg({ kind: 'err', text: tRef.current('mpvconf.loadErr', { msg: (e as Error).message }) });
    } finally {
      setLoading(false);
    }
  }, [
    setLoading,
    setMsg,
    setStaged,
    setConflict,
    setCommitReason,
    setData,
    setPreviewOverride,
    setDraft,
    tRef,
  ]);

  const runStage = useCallback(
    async (targetDraft?: Record<string, string>) => {
      setBusy(true);
      setMsg(null);
      setConflict(null);
      try {
        setStaged(
          await adminPost<StagedMpvConf>('/api/admin/mpvconf/stage', {
            globalOptions: cleanDraftOptions(targetDraft ?? draftRef.current),
          }),
        );
      } catch (e) {
        setMsg({ kind: 'err', text: tRef.current('mpvconf.stageErr', { msg: (e as Error).message }) });
      } finally {
        setBusy(false);
      }
    },
    [draftRef, setBusy, setMsg, setConflict, setStaged, tRef],
  );

  useEffect(() => {
    if (telemetry) setPreviewOverride(null);
  }, [telemetry, setPreviewOverride]);

  useEffect(() => {
    void loadConf();
    return () => {
      for (const id of Object.values(previewTimersRef.current)) window.clearTimeout(id);
    };
  }, [loadConf, previewTimersRef]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        searchRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [searchRef]);

  useEffect(() => {
    if (!pendingFix || !data) return;
    const nextDraft = { ...draftRef.current, ...pendingFix.options };
    setDraft(nextDraft);
    setCommitReason(pendingFix.reason);
    onClearPendingFix();
    void runStage(nextDraft);
  }, [pendingFix, data, draftRef, onClearPendingFix, runStage, setDraft, setCommitReason]);

  useEffect(() => {
    if (effectiveTier !== 'all') return;
    const timer = window.setTimeout(async () => {
      try {
        const res = await adminGet<{ options?: DynamicOpt[] }>(
          `/api/admin/env?all=1&limit=80&q=${encodeURIComponent(query)}`,
        );
        setAllOpts(res.options || []);
      } catch {
        /* ignore */
      }
    }, 150);
    return () => window.clearTimeout(timer);
  }, [effectiveTier, query, setAllOpts]);

  return { loadConf, runStage };
}

function resolveMpvLangVal(
  key: 'alang' | 'slang',
  draft: Record<string, string>,
  catalogByKey: Record<string, MpvConfResp['catalog'][number]>,
): string {
  if (draft[key] !== undefined) return draft[key];
  const opt = catalogByKey[key];
  if (!opt) return '';
  return opt.source === 'managed' ? resolveFallbackValue(opt) : opt.effectiveValue || '';
}

function omitLangDraftKeys(prev: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(prev).filter(([k]) => k !== 'alang' && k !== 'slang'));
}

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
  const { t } = useI18n();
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
  const [staged, setStaged] = useState<StagedMpvConf | null>(null);
  const [commitReason, setCommitReason] = useState('mpvhub-config-commit');
  const [conflict, setConflict] = useState<MpvConfConflict | null>(null);
  const [showSnaps, setShowSnaps] = useState(false);
  const [showStoreNext, setShowStoreNext] = useState(false);
  const [showDoctorReturn, setShowDoctorReturn] = useState(false);
  const [busy, setBusy] = useState(false);
  const [previewOverride, setPreviewOverride] = useState<PreviewStatus | null>(null);

  const tRef = useRef(t);
  tRef.current = t;
  const draftRef = useRef(draft);
  draftRef.current = draft;
  const searchRef = useRef<HTMLInputElement | null>(null);
  const previewTimersRef = useRef<Record<string, number>>({});
  const targetInstance = activeInstance || instances[0] || null;
  const preview = previewOverride || telemetry || data?.preview || EMPTY_PREVIEW;
  const effectiveTier = isSimple ? 'basic' : tier;

  const { loadConf, runStage } = useMpvConfEffects({
    effectiveTier,
    query,
    telemetry,
    pendingFix,
    data,
    draftRef,
    searchRef,
    previewTimersRef,
    tRef,
    onClearPendingFix,
    setLoading,
    setBusy,
    setMsg,
    setStaged,
    setConflict,
    setData,
    setPreviewOverride,
    setDraft,
    setCommitReason,
    setAllOpts,
  });

  const catalogByKey = useMemo(
    () => Object.fromEntries((data?.catalog || []).map((o) => [o.key, o])),
    [data],
  );
  const cleanDraft = useMemo(() => cleanDraftOptions(draft), [draft]);
  const draftDelta = useMemo(
    () => computeDraftDelta(data?.managedState?.globalOptions || {}, cleanDraft),
    [data?.managedState?.globalOptions, cleanDraft],
  );
  const filteredCatalog = useMemo(
    () =>
      data ? filterMpvCatalog(data.catalog, effectiveTier, group, query, isPro, modifiedOnly, draft) : [],
    [data, effectiveTier, group, query, isPro, modifiedOnly, draft],
  );

  const mutOpts: MpvConfMutationsOpts = {
    data,
    draft,
    commitReason,
    isPro,
    preview,
    catalogByKey,
    previewTimersRef,
    t,
    setData,
    setDraft,
    setBusy,
    setMsg,
    setStaged,
    setConflict,
    setShowStoreNext,
    setShowDoctorReturn,
    setCommitReason,
  };

  if (loading)
    return (
      <div class="card muted" role="status" aria-live="polite">
        {t('mpvconf.loading')}
      </div>
    );
  if (!data)
    return (
      <div class="card banner err" role="alert">
        {msg?.text || t('mpvconf.loadEmpty')}
      </div>
    );

  const showLanguagePresets = effectiveTier !== 'all' && (group === 'all' || group === 'sub');

  return (
    <div class="stack">
      <PreviewTelemetryBar
        data={data}
        draft={draft}
        isPro={isPro}
        isDirty={draftDelta.total > 0}
        dirtyCount={draftDelta.total}
        busy={busy}
        showSnaps={showSnaps}
        preview={preview}
        targetInstance={targetInstance}
        msg={msg}
        showStoreNext={showStoreNext}
        showDoctorReturn={showDoctorReturn}
        onDiscardDraft={() => discardMpvConfDraft(mutOpts)}
        onToggleSnaps={() => setShowSnaps((v) => !v)}
        onStage={() => void runStage()}
        onPreviewUpdated={(st) => {
          setPreviewOverride(st);
          setData((prev) => (prev ? { ...prev, preview: st } : prev));
        }}
        onMsg={setMsg}
        onOpenStore={onOpenStore}
        onDismissStoreNext={() => setShowStoreNext(false)}
        onOpenDoctor={onOpenDoctor}
        onDismissDoctorReturn={() => setShowDoctorReturn(false)}
      />
      <MpvConfModals
        data={data}
        isPro={isPro}
        isSimple={isSimple}
        busy={busy}
        showSnaps={showSnaps}
        staged={staged}
        conflict={conflict}
        cleanDraft={cleanDraft}
        draftDelta={draftDelta}
        catalogByKey={catalogByKey}
        onCloseSnaps={() => setShowSnaps(false)}
        onRollback={(id) => void rollbackMpvConfSnapshot(mutOpts, id)}
        onCloseConflict={() => setConflict(null)}
        onReloadConf={() => void loadConf()}
        onForceCommit={(revs) => void commitMpvConfDraft(mutOpts, revs)}
        onCopiedConflictSnippet={() => setMsg({ kind: 'ok', text: t('mpvconf.casCopied') })}
        onCloseStageModal={() => {
          setStaged(null);
          setConflict(null);
          setCommitReason('mpvhub-config-commit');
        }}
        onCommit={() => void commitMpvConfDraft(mutOpts)}
      />
      {showLanguagePresets && (
        <LanguagePresetCard
          presets={data.languagePresets}
          alang={resolveMpvLangVal('alang', draft, catalogByKey)}
          slang={resolveMpvLangVal('slang', draft, catalogByKey)}
          isPro={isPro}
          busy={busy}
          canReset={Object.hasOwn(cleanDraft, 'alang') || Object.hasOwn(cleanDraft, 'slang')}
          onSelectPreset={(alang, slang) => setDraft((prev) => ({ ...prev, alang, slang }))}
          onResetDefault={() => setDraft(omitLangDraftKeys)}
        />
      )}
      <OptionCardGrid
        isPro={isPro}
        isSimple={isSimple}
        tier={tier}
        effectiveTier={effectiveTier}
        group={group}
        query={query}
        modifiedOnly={modifiedOnly}
        modifiedCount={Object.keys(cleanDraft).length}
        searchRef={searchRef}
        filteredCatalog={filteredCatalog}
        allOpts={allOpts}
        draft={draft}
        cleanDraft={cleanDraft}
        onTierChange={setTier}
        onGroupChange={setGroup}
        onQueryChange={setQuery}
        onToggleModifiedOnly={() => setModifiedOnly((v) => !v)}
        onSetOptValue={(opt, val, remove) => applyMpvOptValue(mutOpts, opt, val, remove)}
        onSetDynamicOpt={(name, val) => setDraft((prev) => updateDynamicDraftOption(prev, name, val))}
      />
    </div>
  );
}
