import type { MessageKey, TemplateVars } from '../../i18n';
import type { FileRevision } from '../../shared/types';
import { adminPost } from '../api';
import {
  cleanDraftOptions,
  collectRevertPreviewPatches,
  type DryRunResult,
  type EnrichedOption,
  type MpvConfConflict,
  type MpvConfResp,
  type PreviewStatus,
  resolveFallbackValue,
  type StagedMpvConf,
} from './mpvConfHelpers';

export interface MpvConfMutationsOpts {
  data: MpvConfResp | null;
  draft: Record<string, string>;
  commitReason: string;
  isPro: boolean;
  preview: PreviewStatus;
  catalogByKey: Record<string, EnrichedOption>;
  previewTimersRef: { current: Record<string, number> };
  t: (key: MessageKey, vars?: TemplateVars) => string;
  setData: (next: MpvConfResp) => void;
  setDraft: (next: Record<string, string>) => void;
  setBusy: (v: boolean) => void;
  setMsg: (m: { kind: 'ok' | 'err'; text: string } | null) => void;
  setStaged: (next: StagedMpvConf | null | ((prev: StagedMpvConf | null) => StagedMpvConf | null)) => void;
  setConflict: (c: MpvConfConflict | null) => void;
  setShowStoreNext: (v: boolean) => void;
  setShowDoctorReturn: (v: boolean) => void;
  setCommitReason: (reason: string) => void;
}

export async function commitMpvConfDraft(
  opts: MpvConfMutationsOpts,
  overrideRevs?: { mpvConf?: FileRevision; managed?: FileRevision },
): Promise<void> {
  if (!opts.data) return;
  opts.setBusy(true);
  opts.setMsg(null);
  opts.setConflict(null);
  try {
    const reason = opts.commitReason;
    const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/commit', {
      globalOptions: cleanDraftOptions(opts.draft),
      expectedMpvConfRevision: overrideRevs?.mpvConf ?? opts.data.mpvConfRevision,
      expectedManagedRevision: overrideRevs?.managed ?? opts.data.managedRevision,
      reason,
    });
    opts.setData(next);
    opts.setDraft({ ...(next.managedState?.globalOptions || {}) });
    opts.setStaged(null);
    opts.setShowStoreNext(reason.startsWith('wizard-'));
    opts.setShowDoctorReturn(reason.startsWith('doctor-fix'));
    opts.setCommitReason('mpvhub-config-commit');
    opts.setMsg({
      kind: 'ok',
      text: opts.isPro ? opts.t('mpvconf.commitOk') : opts.t('mpvconf.simpleCommitOk'),
    });
  } catch (e) {
    const err = e as Error & { status?: number; body?: MpvConfConflict & { dryRun?: DryRunResult } };
    if (err.status === 409 && err.body) opts.setConflict(err.body);
    else if (err.status === 422 && err.body?.dryRun) {
      opts.setStaged((prev) =>
        prev
          ? { ...prev, dryRun: err.body?.dryRun }
          : { mpvConfDiff: '', managedDiff: '', stagedManagedText: '', dryRun: err.body?.dryRun },
      );
      opts.setMsg({ kind: 'err', text: opts.t('mpvconf.dryRunBlocked') });
    } else opts.setMsg({ kind: 'err', text: opts.t('mpvconf.commitErr', { msg: err.message }) });
  } finally {
    opts.setBusy(false);
  }
}

export async function rollbackMpvConfSnapshot(opts: MpvConfMutationsOpts, snapshotId: string): Promise<void> {
  opts.setBusy(true);
  try {
    const next = await adminPost<MpvConfResp>('/api/admin/mpvconf/rollback', { snapshotId });
    opts.setData(next);
    opts.setDraft({ ...(next.managedState?.globalOptions || {}) });
    opts.setMsg({ kind: 'ok', text: opts.t('mpvconf.rollbackOk', { id: snapshotId }) });
  } catch (e) {
    opts.setMsg({ kind: 'err', text: (e as Error).message });
  } finally {
    opts.setBusy(false);
  }
}

function scheduleMpvPreviewApply(opts: MpvConfMutationsOpts, key: string, val: string): void {
  if (opts.previewTimersRef.current[key]) window.clearTimeout(opts.previewTimersRef.current[key]);
  opts.previewTimersRef.current[key] = window.setTimeout(() => {
    delete opts.previewTimersRef.current[key];
    void adminPost('/api/admin/preview/apply', { key, value: val }).catch((err) => {
      opts.setMsg({
        kind: 'err',
        text: opts.t('mpvconf.previewApplyErr', { key, msg: (err as Error).message }),
      });
    });
  }, 100);
}

export function applyMpvOptValue(
  opts: MpvConfMutationsOpts,
  opt: EnrichedOption,
  val: string,
  removeFromDraft = false,
): void {
  const next = { ...opts.draft };
  if (removeFromDraft || (val.trim() === '' && opt.control !== 'string')) delete next[opt.key];
  else next[opt.key] = val;
  opts.setDraft(next);
  if (opts.preview.active && opt.livePreview) {
    const targetVal = removeFromDraft
      ? resolveFallbackValue(opt)
      : val.trim() === ''
        ? opt.control === 'string'
          ? ''
          : resolveFallbackValue(opt)
        : val;
    if (targetVal !== '') scheduleMpvPreviewApply(opts, opt.key, targetVal);
  }
}

export function discardMpvConfDraft(opts: MpvConfMutationsOpts): void {
  if (!opts.data) return;
  const committed = { ...(opts.data.managedState?.globalOptions || {}) };
  const prevDraft = opts.draft;
  opts.setDraft(committed);
  opts.setMsg({ kind: 'ok', text: opts.t('mpvconf.draftDiscarded') });
  if (opts.preview.active) {
    for (const [key, val] of collectRevertPreviewPatches(prevDraft, committed, opts.catalogByKey)) {
      scheduleMpvPreviewApply(opts, key, val);
    }
  }
}
