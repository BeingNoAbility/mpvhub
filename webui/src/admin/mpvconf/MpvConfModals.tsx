import { isZhLocale, useI18n } from '../../i18n';
import { ModalDialog } from '../../shared/Controls';
import { IconShield } from '../../shared/Icons';
import type { FileRevision } from '../../shared/types';
import { DiffView } from '../DiffView';
import {
  copyTextWithFallback,
  type DraftDelta,
  type EnrichedOption,
  type MpvConfConflict,
  type MpvConfResp,
  type StagedMpvConf,
} from './mpvConfHelpers';

export interface MpvConfModalsProps {
  data: MpvConfResp;
  isPro: boolean;
  isSimple: boolean;
  busy: boolean;
  showSnaps: boolean;
  staged: StagedMpvConf | null;
  conflict: MpvConfConflict | null;
  cleanDraft: Record<string, string>;
  draftDelta: DraftDelta;
  catalogByKey: Record<string, EnrichedOption>;
  onCloseSnaps: () => void;
  onRollback: (snapshotId: string) => void;
  onCloseConflict: () => void;
  onReloadConf: () => void;
  onForceCommit: (overrideRevs: { mpvConf?: FileRevision; managed?: FileRevision }) => void;
  onCopiedConflictSnippet: () => void;
  onCloseStageModal: () => void;
  onCommit: () => void;
}

function SimpleDeltaSummary({
  staged,
  draftDelta,
  catalogByKey,
  isZh,
}: {
  staged: StagedMpvConf;
  draftDelta: DraftDelta;
  catalogByKey: Record<string, EnrichedOption>;
  isZh: boolean;
}) {
  const { t } = useI18n();
  const labelFor = (key: string) => {
    const opt = catalogByKey[key];
    return opt ? (isZh ? opt.labelZh : opt.labelEn) : key;
  };
  return (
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
          {draftDelta.added.map(({ key, next }) => (
            <div key={key} class="row between small">
              <span>{labelFor(key)}</span>
              <span class="badge ok">+ {next}</span>
            </div>
          ))}
        </div>
      )}
      {draftDelta.modified.length > 0 && (
        <div class="card inset stack" style={{ gap: '6px', padding: '12px' }}>
          <strong class="small" style={{ color: 'var(--warn-text)' }}>
            {t('mpvconf.deltaModifiedHeading', { count: draftDelta.modified.length })}
          </strong>
          {draftDelta.modified.map(({ key, prev, next }) => (
            <div key={key} class="row between small">
              <span>{labelFor(key)}</span>
              <span class="row" style={{ gap: '6px' }}>
                <span class="badge">{prev}</span>
                <span class="muted">→</span>
                <span class="badge warn">{next}</span>
              </span>
            </div>
          ))}
        </div>
      )}
      {draftDelta.removed.length > 0 && (
        <div class="card inset stack" style={{ gap: '6px', padding: '12px' }}>
          <strong class="small" style={{ color: 'var(--err-text)' }}>
            {t('mpvconf.deltaRemovedHeading', { count: draftDelta.removed.length })}
          </strong>
          {draftDelta.removed.map(({ key, prev }) => (
            <div key={key} class="row between small">
              <span>{labelFor(key)}</span>
              <span class="badge err">- {prev}</span>
            </div>
          ))}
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
  );
}

function MpvConfConflictModal({
  data,
  conflict,
  staged,
  cleanDraft,
  busy,
  onCloseConflict,
  onReloadConf,
  onForceCommit,
  onCopiedConflictSnippet,
}: {
  data: MpvConfResp;
  conflict: MpvConfConflict;
  staged: StagedMpvConf | null;
  cleanDraft: Record<string, string>;
  busy: boolean;
  onCloseConflict: () => void;
  onReloadConf: () => void;
  onForceCommit: (overrideRevs: { mpvConf?: FileRevision; managed?: FileRevision }) => void;
  onCopiedConflictSnippet: () => void;
}) {
  const { t } = useI18n();
  return (
    <ModalDialog
      labelledBy="mpvconf-cas-title"
      canClose={!busy}
      onClose={onCloseConflict}
      style={{ borderColor: 'var(--warn)' }}
    >
      <div class="row between">
        <strong id="mpvconf-cas-title">
          {t('mpvconf.casTitle', { file: conflict.conflictFile ? ` · ${conflict.conflictFile}` : '' })}
        </strong>
        <button type="button" class="ghost small" disabled={busy} onClick={onCloseConflict}>
          {t('common.close')}
        </button>
      </div>
      <div class="small muted">{t('mpvconf.casDesc')}</div>
      {conflict.diskDiffFromExpected?.trim() ? (
        <DiffView diff={conflict.diskDiffFromExpected} title={t('mpvconf.casDiffTitle')} />
      ) : (
        <pre
          class="small"
          style={{
            background: 'var(--diff-bg)',
            padding: '10px',
            borderRadius: '8px',
            overflow: 'auto',
            maxHeight: '180px',
          }}
        >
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
        <button type="button" disabled={busy} onClick={onReloadConf}>
          {t('mpvconf.casReload')}
        </button>
        <button
          type="button"
          class="primary"
          disabled={busy}
          onClick={() =>
            onForceCommit({
              mpvConf:
                conflict.actualMpvConfRevision ??
                (conflict.conflictFile === 'mpv.conf' ? conflict.actualRevision : data.mpvConfRevision),
              managed:
                conflict.actualManagedRevision ??
                (conflict.conflictFile !== 'mpv.conf' ? conflict.actualRevision : data.managedRevision),
            })
          }
        >
          {t('mpvconf.casForce')}
        </button>
        <button
          type="button"
          onClick={() => {
            const snippet =
              staged?.stagedManagedText ||
              Object.entries(cleanDraft)
                .map(([k, v]) => `${k}=${v}`)
                .join('\n');
            copyTextWithFallback(snippet, onCopiedConflictSnippet);
          }}
        >
          {t('mpvconf.casCopy')}
        </button>
      </div>
    </ModalDialog>
  );
}

function MpvConfStageModal({
  staged,
  isPro,
  isSimple,
  isZh,
  busy,
  draftDelta,
  catalogByKey,
  onCloseStageModal,
  onCommit,
}: {
  staged: StagedMpvConf;
  isPro: boolean;
  isSimple: boolean;
  isZh: boolean;
  busy: boolean;
  draftDelta: DraftDelta;
  catalogByKey: Record<string, EnrichedOption>;
  onCloseStageModal: () => void;
  onCommit: () => void;
}) {
  const { t } = useI18n();
  return (
    <ModalDialog labelledBy="mpvconf-stage-title" canClose={!busy} onClose={onCloseStageModal}>
      <div class="row between">
        <div class="row">
          <h3 id="mpvconf-stage-title" style={{ margin: 0 }}>
            {isPro ? t('mpvconf.stageTitle') : t('mpvconf.simpleModalTitle')}
          </h3>
          {staged.dryRun && (
            <span class={staged.dryRun.ok ? 'badge ok' : 'badge err'}>
              {staged.dryRun.ok && <IconShield size={12} />}
              {staged.dryRun.ok
                ? isPro
                  ? t('mpvconf.dryRunOk')
                  : t('mpvconf.simpleDryRunOk')
                : t('mpvconf.dryRunFail', { count: staged.dryRun.issues?.length || 1 })}
            </span>
          )}
        </div>
        <button type="button" class="ghost small" disabled={busy} onClick={onCloseStageModal}>
          {t('common.close')}
        </button>
      </div>

      {staged.dryRun?.issues && staged.dryRun.issues.length > 0 && (
        <div class="banner err stack small" role="alert" style={{ gap: '4px' }}>
          {staged.dryRun.issues.map((iss, idx) => (
            <div key={idx}>
              [{iss.severity}] {iss.file ? `${iss.file}:L${iss.line} ` : ''}
              {iss.message}
            </div>
          ))}
        </div>
      )}

      {isSimple ? (
        <SimpleDeltaSummary staged={staged} draftDelta={draftDelta} catalogByKey={catalogByKey} isZh={isZh} />
      ) : (
        <div class="stack">
          <DiffView diff={staged.mpvConfDiff} title={t('mpvconf.mpvConfDiffTitle')} />
          <DiffView diff={staged.managedDiff} title={t('mpvconf.managedDiffTitle')} />
        </div>
      )}

      <div class="row between modal-footer-sticky">
        <span class="small muted" style={{ flex: '1 1 240px' }}>
          {isPro ? t('store.modalFooterHint') : t('mpvconf.simpleModalFooter')}
        </span>
        <div class="row" style={{ flexShrink: 0 }}>
          <button type="button" disabled={busy} onClick={onCloseStageModal}>
            {t('common.cancel')}
          </button>
          <button
            type="button"
            class="primary"
            disabled={busy || (staged.dryRun && !staged.dryRun.ok)}
            onClick={onCommit}
          >
            {busy ? t('common.saving') : isPro ? t('mpvconf.commitBtn') : t('mpvconf.simpleCommitBtn')}
          </button>
        </div>
      </div>
    </ModalDialog>
  );
}

export function MpvConfModals({
  data,
  isPro,
  isSimple,
  busy,
  showSnaps,
  staged,
  conflict,
  cleanDraft,
  draftDelta,
  catalogByKey,
  onCloseSnaps,
  onRollback,
  onCloseConflict,
  onReloadConf,
  onForceCommit,
  onCopiedConflictSnippet,
  onCloseStageModal,
  onCommit,
}: MpvConfModalsProps) {
  const { t, locale } = useI18n();
  const isZh = isZhLocale(locale);

  return (
    <>
      {isPro && showSnaps && (
        <div class="card stack">
          <div class="row between">
            <strong>{t('mpvconf.snapsTitle')}</strong>
            <button type="button" class="ghost small" onClick={onCloseSnaps}>
              {t('common.collapse')}
            </button>
          </div>
          {!data.snapshots?.length ? (
            <div class="small muted">{t('mpvconf.snapsEmpty')}</div>
          ) : (
            data.snapshots.map((sn) => (
              <div key={sn.id} class="row between small card inset" style={{ padding: '8px 12px' }}>
                <div>
                  <strong>{sn.id}</strong> · <span class="muted">{sn.reason}</span>
                </div>
                <button type="button" onClick={() => onRollback(sn.id)}>
                  {t('mpvconf.rollbackBtn')}
                </button>
              </div>
            ))
          )}
        </div>
      )}

      {conflict && (
        <MpvConfConflictModal
          data={data}
          conflict={conflict}
          staged={staged}
          cleanDraft={cleanDraft}
          busy={busy}
          onCloseConflict={onCloseConflict}
          onReloadConf={onReloadConf}
          onForceCommit={onForceCommit}
          onCopiedConflictSnippet={onCopiedConflictSnippet}
        />
      )}

      {staged && !conflict && (
        <MpvConfStageModal
          staged={staged}
          isPro={isPro}
          isSimple={isSimple}
          isZh={isZh}
          busy={busy}
          draftDelta={draftDelta}
          catalogByKey={catalogByKey}
          onCloseStageModal={onCloseStageModal}
          onCommit={onCommit}
        />
      )}
    </>
  );
}
