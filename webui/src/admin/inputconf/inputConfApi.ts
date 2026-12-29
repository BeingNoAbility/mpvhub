import type { FileRevision } from '../../shared/types';
import { adminGet, adminPost } from '../api';
import type {
  BindingEdit,
  CommitInputConfResp,
  HighRiskChange,
  InputConfConflict,
  InputConfDryRunResult,
  InputConfStateResp,
  LiveBindingsResp,
  StageInputConfResp,
} from './inputConfTypes';

export interface ParsedInputConfError {
  kind: 'managed_anchor_protected' | 'cas_conflict' | 'dry_run_failed' | 'high_risk_required' | 'generic';
  message: string;
  conflict?: InputConfConflict;
  dryRun?: InputConfDryRunResult;
  highRiskChanges?: HighRiskChange[];
}

interface HttpErrorShape extends Error {
  status?: number;
  body?: {
    error?: string;
    dryRun?: InputConfDryRunResult;
    highRiskChanges?: HighRiskChange[];
  } & Partial<InputConfConflict>;
}

export function fetchInputConf(): Promise<InputConfStateResp> {
  return adminGet<InputConfStateResp>('/api/admin/inputconf');
}

export function fetchLiveInputBindings(windowId: string): Promise<LiveBindingsResp> {
  return adminGet<LiveBindingsResp>(`/api/admin/inputconf/live?windowId=${encodeURIComponent(windowId)}`);
}

export function stageInputConfEdits(edits: BindingEdit[]): Promise<StageInputConfResp> {
  return adminPost<StageInputConfResp>('/api/admin/inputconf/stage', { edits });
}

export function commitInputConfEdits(opts: {
  edits: BindingEdit[];
  expectedRevision?: FileRevision;
  acknowledgeHighRisk?: boolean;
}): Promise<CommitInputConfResp> {
  const body: {
    edits: BindingEdit[];
    expectedRevision?: FileRevision;
    acknowledgeHighRisk?: boolean;
  } = { edits: opts.edits };
  if (opts.expectedRevision) body.expectedRevision = opts.expectedRevision;
  if (opts.acknowledgeHighRisk) body.acknowledgeHighRisk = true;
  return adminPost<CommitInputConfResp>('/api/admin/inputconf/commit', body);
}

export function rollbackInputConfSnapshot(snapshotId: string): Promise<InputConfStateResp> {
  return adminPost<InputConfStateResp>('/api/admin/inputconf/rollback', { snapshotId });
}

export function parseInputConfError(err: unknown): ParsedInputConfError {
  const e = err as HttpErrorShape;
  const code = e?.body?.error || e?.message || '';
  if (
    e?.status === 400 &&
    (code === 'managed_anchor_protected' || code.includes('managed_anchor_protected'))
  ) {
    return { kind: 'managed_anchor_protected', message: code };
  }
  if (e?.status === 409 && e.body?.actualRevision) {
    return {
      kind: 'cas_conflict',
      message: code || 'cas_conflict',
      conflict: e.body as InputConfConflict,
    };
  }
  if (e?.status === 422 && code === 'high_risk_confirmation_required') {
    return {
      kind: 'high_risk_required',
      message: code,
      highRiskChanges: e.body?.highRiskChanges || [],
    };
  }
  if (e?.status === 422 && (code === 'dry_run_failed' || e.body?.dryRun)) {
    return {
      kind: 'dry_run_failed',
      message: code || 'dry_run_failed',
      dryRun: e.body?.dryRun,
    };
  }
  return { kind: 'generic', message: e?.message || String(err || 'unknown_error') };
}
