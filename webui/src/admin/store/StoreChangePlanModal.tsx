import { type MessageKey, translate, useI18n } from '../../i18n';
import { ModalDialog } from '../../shared/Controls';
import { IconShield } from '../../shared/Icons';
import { DiffView } from '../DiffView';
import { useUiMode } from '../uiMode';
import {
  capabilityLabel,
  type PackageManifest,
  pickPkgText,
  type StorePlanRequest,
  type StoreProgress,
} from './storeHelpers';

export interface ScriptOptsDefaultChange {
  packageId: string;
  scriptOptsName: string;
  file: string;
  key: string;
  value: string;
  status: 'apply' | 'preserved-user' | 'already-set';
  existingValue?: string;
}

export interface ScriptOptsDiff {
  packageId: string;
  scriptOptsName: string;
  file: string;
  diff: string;
  changes: ScriptOptsDefaultChange[];
  preservedCount?: number;
}

export interface ChangeAction {
  kind: 'install' | 'upgrade' | 'enable' | 'disable' | 'remove';
  packageId: string;
  version?: string;
  oldVersion?: string;
  reason: string;
  slot?: string;
  capabilities?: string[];
  gatekeeperNotice?: string;
}

export interface ChangePlan {
  actions: ChangeAction[];
  recipeId?: string;
  managedOptions?: Record<string, string>;
  shaderPresets?: Record<string, string>;
  warnings?: string[];
  recommendations?: string[];
  capabilities?: string[];
  hasNativeBinary: boolean;
}

export interface PlanResponse {
  plan: ChangePlan;
  expired?: boolean;
  freezeWarning?: string;
  previewOnly?: boolean;
  managedDiff?: string;
  inputConfDiff?: string;
  scriptOptsDiffs?: ScriptOptsDiff[];
}

export interface PendingPlanState {
  req: StorePlanRequest;
  resp: PlanResponse;
  title: string;
}

function actionLabel(kind: ChangeAction['kind']): { text: string; cls: string } {
  switch (kind) {
    case 'install':
      return { text: translate('store.actionInstall'), cls: 'badge ok' };
    case 'upgrade':
      return { text: translate('store.actionUpgrade'), cls: 'badge ok' };
    case 'enable':
      return { text: translate('store.actionEnable'), cls: 'badge ok' };
    case 'disable':
      return { text: translate('store.actionDisable'), cls: 'badge warn' };
    case 'remove':
      return { text: translate('store.actionRemove'), cls: 'badge err' };
  }
}

function PlanActionRow({
  act,
  pkgMeta,
  isPro,
}: {
  act: ChangeAction;
  pkgMeta?: PackageManifest;
  isPro: boolean;
}) {
  const { locale, t } = useI18n();
  const a = actionLabel(act.kind);
  const actLabel = !isPro && pkgMeta ? pickPkgText(pkgMeta, locale).name : act.packageId;
  const actCaps = act.capabilities || pkgMeta?.capabilities || [];
  const findings = pkgMeta?.scanFindings || [];

  return (
    <div class="card inset stack" style={{ gap: '6px', padding: '12px 14px' }}>
      <div class="row between">
        <div class="row">
          <span class={a.cls}>{a.text}</span>
          <strong>{actLabel}</strong>
          {act.version && <span class="small muted">v{act.version}</span>}
          {isPro && <span class="badge">{act.reason}</span>}
        </div>
        <div class="row" style={{ gap: '4px' }}>
          {actCaps.length === 0 && (act.kind === 'install' || act.kind === 'upgrade') ? (
            <span class="badge ok">{t('store.capPure')}</span>
          ) : (
            actCaps.map((c) => {
              const r = capabilityLabel(c);
              return (
                <span key={c} class={r.cls}>
                  {r.text}
                </span>
              );
            })
          )}
        </div>
      </div>
      {isPro && pkgMeta?.provenance && (
        <div class="small muted">
          {t('store.provenanceSummary', {
            repo: pkgMeta.provenance.sourceRepo,
            commit: pkgMeta.provenance.sourceCommit.slice(0, 10),
          })}
        </div>
      )}
      {isPro && findings.length > 0 && (
        <details class="disclosure">
          <summary class="small">{t('store.scanFindingsSummary', { count: findings.length })}</summary>
          <div class="stack small" style={{ marginTop: '6px', gap: '3px', fontFamily: 'monospace' }}>
            {findings.map((fd, fi) => (
              <div key={fi}>
                [{fd.capability}] {fd.file}
                {fd.line ? `:${fd.line}` : ''} ({fd.rule})
              </div>
            ))}
          </div>
        </details>
      )}
      {act.gatekeeperNotice && (
        <div class="small" style={{ color: 'var(--warn-text)' }}>
          {act.gatekeeperNotice}
        </div>
      )}
    </div>
  );
}

function PlanDiffSection({ resp, isPro }: { resp: PlanResponse; isPro: boolean }) {
  const { t } = useI18n();
  const scriptDiffs = (resp.scriptOptsDiffs || []).filter((d) => d.diff);
  if (!resp.managedDiff && !resp.inputConfDiff && scriptDiffs.length === 0) return null;

  const content = (
    <>
      {resp.managedDiff && <DiffView diff={resp.managedDiff} title={t('store.modalManagedDiff')} />}
      {resp.inputConfDiff && <DiffView diff={resp.inputConfDiff} title={t('store.modalInputDiff')} />}
      {scriptDiffs.map((d) => (
        <DiffView key={d.file} diff={d.diff} title={d.file} />
      ))}
    </>
  );

  if (isPro) return content;
  return (
    <details class="disclosure">
      <summary>▸ {t('mpvconf.showRawDiff')}</summary>
      <div class="stack" style={{ marginTop: '8px' }}>
        {content}
      </div>
    </details>
  );
}

export interface StoreChangePlanModalProps {
  pendingPlan: PendingPlanState;
  pkgById: Record<string, PackageManifest>;
  busy: boolean;
  errMsg: string;
  storeProgress?: StoreProgress | null;
  onClose: () => void;
  onConfirm: () => void;
}

type PlanModalKind = 'remove' | 'disable' | 'enable' | 'upgrade' | 'install';

const PLAN_MODAL_KEYS: Record<PlanModalKind, { title: MessageKey; footer: MessageKey; confirm: MessageKey }> =
  {
    remove: {
      title: 'store.modalTitleRemove',
      footer: 'store.simpleModalFooterRemove',
      confirm: 'store.modalConfirmRemove',
    },
    disable: {
      title: 'store.modalTitleDisable',
      footer: 'store.simpleModalFooterDisable',
      confirm: 'store.modalConfirmDisable',
    },
    enable: {
      title: 'store.modalTitleEnable',
      footer: 'store.simpleModalFooterEnable',
      confirm: 'store.modalConfirmEnable',
    },
    upgrade: {
      title: 'store.modalTitleUpgrade',
      footer: 'store.simpleModalFooterUpgrade',
      confirm: 'store.modalConfirmUpgrade',
    },
    install: {
      title: 'store.modalTitleInstall',
      footer: 'store.simpleModalFooterInstall',
      confirm: 'store.modalConfirmInstall',
    },
  };

function resolvePlanModalKind(req: StorePlanRequest, plan: ChangePlan): PlanModalKind {
  if (req.removePackageId) return 'remove';
  if (req.togglePackageId) return req.toggleEnabled ? 'enable' : 'disable';
  const allUpgrade =
    !req.recipeId &&
    !req.shareCode &&
    plan.actions.length > 0 &&
    plan.actions.every((a) => a.kind === 'upgrade');
  return req.upgradeAll || allUpgrade ? 'upgrade' : 'install';
}

function PlanScriptOptsPreview({
  diffs,
  pkgById,
  isPro,
}: {
  diffs: ScriptOptsDiff[];
  pkgById: Record<string, PackageManifest>;
  isPro: boolean;
}) {
  const { locale, t } = useI18n();
  if (diffs.length === 0) return null;
  return (
    <div class="card inset stack" style={{ gap: '6px' }}>
      <strong class="small">{t('store.modalRecipeOptsTitle')}</strong>
      {diffs.map((sd) => {
        const meta = !isPro ? pkgById[sd.packageId] : undefined;
        const pkgLabel = meta ? pickPkgText(meta, locale).name : sd.packageId;
        return (
          <div key={sd.packageId} class="stack" style={{ gap: '4px' }}>
            <div class="small">
              <strong>{pkgLabel}</strong>
              {isPro ? ` (${sd.file})` : ''}
            </div>
            {(sd.changes || [])
              .filter((c) => c.status !== 'already-set')
              .map((c) => (
                <div key={`${c.packageId}-${c.key}`} class="row between small">
                  <code>{c.key}</code>
                  {c.status === 'preserved-user' ? (
                    <span class="badge warn">
                      {t('store.modalRecipeOptsPreserved', { cur: c.existingValue || '' })}
                    </span>
                  ) : (
                    <span class="badge ok">{t('store.modalRecipeOptsSet', { val: c.value })}</span>
                  )}
                </div>
              ))}
          </div>
        );
      })}
    </div>
  );
}

export function StoreChangePlanModal(p: StoreChangePlanModalProps) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const { pendingPlan, pkgById, busy } = p;
  const { plan } = pendingPlan.resp;
  const { req } = pendingPlan;
  const isLocalOnly = Boolean(req.removePackageId || req.togglePackageId);
  const modalKind = resolvePlanModalKind(req, plan);
  const isInstallOrUpgrade = modalKind === 'install' || modalKind === 'upgrade';
  const planCaps = plan.capabilities || [];
  const keys = PLAN_MODAL_KEYS[modalKind];
  const modalTitleText = isPro
    ? t('store.modalTitle', { title: pendingPlan.title })
    : t(keys.title, { title: pendingPlan.title });
  const modalFooterText = isPro ? t('store.modalFooterHint') : t(keys.footer);
  const modalConfirmText = isPro
    ? modalKind === 'remove'
      ? t('store.modalConfirmRemove')
      : t('store.modalConfirm')
    : t(keys.confirm);

  return (
    <ModalDialog labelledBy="store-plan-title" canClose={!busy} onClose={p.onClose}>
      <div class="row between">
        <h3 id="store-plan-title" style={{ margin: 0 }}>
          {modalTitleText}
        </h3>
        <button type="button" disabled={busy} onClick={p.onClose}>
          {t('common.cancel')}
        </button>
      </div>

      {isInstallOrUpgrade && (
        <div
          class={planCaps.length > 0 ? 'banner info stack small' : 'banner ok stack small'}
          role="status"
          aria-live="polite"
          style={{ gap: '6px' }}
        >
          <div class="row" style={{ gap: '8px', flexWrap: 'nowrap', alignItems: 'flex-start' }}>
            <IconShield size={16} />
            <span>{t('store.noSandboxNotice')}</span>
          </div>
          <div class="row" style={{ gap: '5px', flexWrap: 'wrap' }}>
            {planCaps.length === 0 ? (
              <span class="badge ok">{t('store.capPure')}</span>
            ) : (
              planCaps.map((c) => {
                const r = capabilityLabel(c);
                return (
                  <span key={c} class={r.cls}>
                    {r.text}
                  </span>
                );
              })
            )}
          </div>
        </div>
      )}

      {plan.warnings && plan.warnings.length > 0 && (
        <div class="banner stack" role="status" aria-live="polite" style={{ gap: '4px' }}>
          {plan.warnings.map((w, i) => (
            <div key={i}>{w}</div>
          ))}
        </div>
      )}

      {plan.recommendations && plan.recommendations.length > 0 && (
        <div class="card inset small">
          {t('store.modalRecommend', {
            list: plan.recommendations
              .map((pid) => {
                const meta = !isPro ? pkgById[pid] : undefined;
                return meta ? pickPkgText(meta, locale).name : pid;
              })
              .join(', '),
          })}
        </div>
      )}

      <div class="stack" style={{ gap: '6px' }}>
        {plan.actions.map((act, i) => (
          <PlanActionRow
            key={`${act.packageId}-${i}`}
            act={act}
            pkgMeta={pkgById[act.packageId]}
            isPro={isPro}
          />
        ))}
      </div>

      <PlanScriptOptsPreview diffs={pendingPlan.resp.scriptOptsDiffs || []} pkgById={pkgById} isPro={isPro} />

      <PlanDiffSection resp={pendingPlan.resp} isPro={isPro} />

      {pendingPlan.resp.previewOnly && !isLocalOnly && (
        <div class="banner small" role="status" aria-live="polite">
          {isPro ? t('store.modalPreviewNotice') : t('store.simpleModalPreviewNotice')}
        </div>
      )}

      {busy && p.storeProgress && (
        <div class="small muted" role="status" aria-live="polite">
          {t('store.modalProgress', { step: p.storeProgress.step, detail: p.storeProgress.detail })}
        </div>
      )}

      {p.errMsg && (
        <div class="banner err small" role="alert">
          {p.errMsg}
        </div>
      )}

      <div class="row between modal-footer-sticky">
        <span class="small muted" style={{ flex: '1 1 240px' }}>
          {modalFooterText}
        </span>
        <div class="row" style={{ flexShrink: 0 }}>
          <button type="button" disabled={busy} onClick={p.onClose}>
            {t('common.cancel')}
          </button>
          <button
            type="button"
            class={modalKind === 'remove' ? 'danger' : 'primary'}
            disabled={
              busy ||
              (!isLocalOnly && (Boolean(pendingPlan.resp.expired) || Boolean(pendingPlan.resp.previewOnly)))
            }
            onClick={p.onConfirm}
          >
            {busy ? t('common.working') : modalConfirmText}
          </button>
        </div>
      </div>
    </ModalDialog>
  );
}
