import { type MessageKey, useI18n } from '../../i18n';
import { ModalDialog } from '../../shared/Controls';
import { IconShield } from '../../shared/Icons';
import { type FileRevision, formatUnixTs } from '../../shared/types';
import { DiffView } from '../DiffView';
import { HighRiskConfirmModal } from './HighRiskConfirmModal';
import type {
  HighRiskConfirmPayload,
  InputConfConflict,
  InputConfSnapshotMeta,
  StageInputConfResp,
} from './inputConfTypes';

export interface InputConfModalsProps {
  snapshots: InputConfSnapshotMeta[];
  showSnaps: boolean;
  staged: StageInputConfResp | null;
  conflict: InputConfConflict | null;
  highRiskConfirm: HighRiskConfirmPayload | null;
  isPro: boolean;
  busy: boolean;
  onCloseSnaps: () => void;
  onRollback: (snapshotId: string) => void;
  onCloseStage: () => void;
  onCommit: () => void;
  onCloseConflict: () => void;
  onReloadFromDisk: () => void;
  onForceCommit: (actualRev: FileRevision) => void;
  onCloseHighRisk: () => void;
  onConfirmHighRisk: () => void;
}

const REASON_KEYS: Record<string, MessageKey> = {
  binding_deleted: 'inputconf.reasonDeleted',
  section_binding: 'inputconf.reasonSection',
  high_risk_binding: 'inputconf.reasonHighRisk',
  key_rebound: 'inputconf.reasonRebound',
};

function IssueList({
  issues,
  kind,
  heading,
}: {
  issues: Array<{ severity: string; file?: string; line?: number; message: string }>;
  kind: 'err' | 'warn';
  heading?: string;
}) {
  if (issues.length === 0) return null;
  return (
    <div
      class={kind === 'err' ? 'banner err stack small' : 'banner stack small'}
      role={kind === 'err' ? 'alert' : 'status'}
      style={{ gap: '4px' }}
    >
      {heading && <strong>{heading}</strong>}
      {issues.map((iss, i) => (
        <div key={i}>
          [{iss.severity}] {iss.file ? `${iss.file}:L${iss.line || 0} ` : ''}
          {iss.message}
        </div>
      ))}
    </div>
  );
}

function StageDiffModal({
  staged,
  isPro,
  busy,
  onCloseStage,
  onCommit,
}: {
  staged: StageInputConfResp;
  isPro: boolean;
  busy: boolean;
  onCloseStage: () => void;
  onCommit: () => void;
}) {
  const { t } = useI18n();
  const issues = staged.dryRun?.issues || [];
  const errors = issues.filter((i) => i.severity === 'error');
  const warnings = issues.filter((i) => i.severity !== 'error');
  const preExistingWarnings = warnings.filter((i) => i.message.startsWith('[pre-existing]'));
  const otherWarnings = warnings.filter((i) => !i.message.startsWith('[pre-existing]'));
  const reasons = (staged.restartReasons || [])
    .map((r) => (REASON_KEYS[r] ? t(REASON_KEYS[r]) : r))
    .join(', ');

  return (
    <ModalDialog labelledBy="ic-stage-title" canClose={!busy} onClose={onCloseStage}>
      <div class="row between">
        <div class="row" style={{ gap: '8px' }}>
          <h3 id="ic-stage-title" style={{ margin: 0 }}>
            {t('inputconf.stageTitle')}
          </h3>
          {staged.dryRun && (
            <span class={staged.dryRun.ok ? 'badge ok' : 'badge err'}>
              {staged.dryRun.ok && <IconShield size={12} />}
              {staged.dryRun.ok
                ? t('inputconf.dryRunOk')
                : t('inputconf.dryRunFail', { count: errors.length || 1 })}
            </span>
          )}
        </div>
        <button type="button" class="ghost small" disabled={busy} onClick={onCloseStage}>
          {t('common.close')}
        </button>
      </div>
      <IssueList issues={errors} kind="err" />
      <IssueList issues={preExistingWarnings} kind="warn" heading={t('inputconf.dryRunPreExistingNote')} />
      <IssueList issues={otherWarnings} kind="warn" />
      {(staged.keyWarnings?.length || 0) > 0 && (
        <div class="banner stack small" role="status" style={{ gap: '4px' }}>
          {staged.keyWarnings?.map((kw, i) => (
            <div key={i}>
              <code>{kw.key}</code>: {kw.warnings.join('; ')}
            </div>
          ))}
        </div>
      )}
      {(staged.highRiskChanges?.length || 0) > 0 && (
        <div class="banner err small" role="alert">
          {t('inputconf.stageHighRiskPreview', { count: staged.highRiskChanges?.length || 0 })}
        </div>
      )}
      <div class="small muted">
        {staged.restartRequired
          ? t('inputconf.stageRestartNote', { reasons: reasons || 'input.conf' })
          : t('inputconf.stageLiveReady')}
      </div>
      {staged.diff?.trim() ? (
        isPro ? (
          <DiffView diff={staged.diff} title="input.conf" />
        ) : (
          <details class="disclosure">
            <summary>▸ {t('mpvconf.showRawDiff')}</summary>
            <div style={{ marginTop: '8px' }}>
              <DiffView diff={staged.diff} title="input.conf" />
            </div>
          </details>
        )
      ) : (
        <div class="small muted">{t('inputconf.noDiff')}</div>
      )}
      <div class="row between modal-footer-sticky">
        <span class="small muted">{t('store.modalFooterHint')}</span>
        <div class="row" style={{ flexShrink: 0 }}>
          <button type="button" disabled={busy} onClick={onCloseStage}>
            {t('common.cancel')}
          </button>
          <button
            type="button"
            class="primary"
            disabled={busy || Boolean(staged.dryRun && !staged.dryRun.ok)}
            onClick={onCommit}
          >
            {busy ? t('common.saving') : t('inputconf.commitBtn')}
          </button>
        </div>
      </div>
    </ModalDialog>
  );
}

export function InputConfModals(p: InputConfModalsProps) {
  const { t } = useI18n();
  const hrKey = p.highRiskConfirm
    ? `${p.highRiskConfirm.error}:${p.highRiskConfirm.highRiskChanges.map((c) => `${c.lineNo || 0}:${c.key}:${c.command}`).join('|')}`
    : '';
  return (
    <>
      {p.showSnaps && (
        <div class="card stack" style={{ gap: '10px' }}>
          <div class="row between">
            <strong>{t('inputconf.snapsTitle')}</strong>
            <button type="button" class="ghost small" onClick={p.onCloseSnaps}>
              {t('common.collapse')}
            </button>
          </div>
          {p.snapshots.length === 0 ? (
            <div class="small muted">{t('inputconf.snapsEmpty')}</div>
          ) : (
            p.snapshots.map((sn) => (
              <div key={sn.id} class="row between small card inset" style={{ padding: '8px 12px' }}>
                <div>
                  <strong>{sn.id}</strong> · <span class="muted">{sn.reason}</span>
                  {sn.createdAt > 0 && <span class="muted"> · {formatUnixTs(sn.createdAt)}</span>}
                </div>
                <button type="button" disabled={p.busy} onClick={() => p.onRollback(sn.id)}>
                  {t('inputconf.rollbackBtn')}
                </button>
              </div>
            ))
          )}
        </div>
      )}
      {p.conflict && (
        <ModalDialog
          labelledBy="ic-cas-title"
          canClose={!p.busy}
          onClose={p.onCloseConflict}
          style={{ borderColor: 'var(--warn)' }}
        >
          <div class="row between">
            <strong id="ic-cas-title">{t('inputconf.casTitle')}</strong>
            <button type="button" class="ghost small" disabled={p.busy} onClick={p.onCloseConflict}>
              {t('common.close')}
            </button>
          </div>
          <div class="small muted">{t('inputconf.casDesc')}</div>
          {p.conflict.diskDiffFromExpected?.trim() ? (
            <DiffView diff={p.conflict.diskDiffFromExpected} title="input.conf" />
          ) : (
            <pre class="small" style={{ background: 'var(--diff-bg)', padding: '10px', borderRadius: '8px' }}>
              {p.conflict.currentDiskText || t('mpvconf.casEmptyDisk')}
            </pre>
          )}
          <div class="row modal-footer-sticky">
            <button type="button" disabled={p.busy} onClick={p.onReloadFromDisk}>
              {t('inputconf.casReload')}
            </button>
            <button
              type="button"
              class="primary"
              disabled={p.busy}
              onClick={() => p.onForceCommit(p.conflict?.actualRevision as FileRevision)}
            >
              {t('inputconf.casForce')}
            </button>
          </div>
        </ModalDialog>
      )}
      {p.highRiskConfirm && (
        <HighRiskConfirmModal
          key={hrKey}
          payload={p.highRiskConfirm}
          busy={p.busy}
          onClose={p.onCloseHighRisk}
          onConfirm={p.onConfirmHighRisk}
        />
      )}
      {p.staged && !p.conflict && !p.highRiskConfirm && (
        <StageDiffModal
          staged={p.staged}
          isPro={p.isPro}
          busy={p.busy}
          onCloseStage={p.onCloseStage}
          onCommit={p.onCommit}
        />
      )}
    </>
  );
}
