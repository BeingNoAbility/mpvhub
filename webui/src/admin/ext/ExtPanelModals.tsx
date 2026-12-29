import { type MessageKey, useI18n } from '../../i18n';
import type {
  CASConflictPayload,
  ExtensionDecl,
  FieldGroupSpec,
  FileRevision,
  SecretFieldState,
  UnifiedFieldSpec,
} from '../../shared/types';
import { DiffView } from '../DiffView';

export interface StatusItemSpec {
  label: string;
  value: string;
}

export interface ActionSpec {
  id: string;
  label: string;
  description?: string;
  variant?: 'default' | 'primary' | 'danger';
  passDraftValues?: boolean;
}

export interface ExtSchemaResp {
  protocolVersion?: string;
  schemaVersion?: number;
  pluginId: string;
  displayName: string;
  configFile?: string;
  configMode?: string;
  offlineMode?: boolean;
  capabilities?: {
    adminSchema?: boolean;
    adminTune?: boolean;
    adminSave?: boolean;
    adminAction?: boolean;
  };
  statusItems?: StatusItemSpec[];
  actions?: ActionSpec[];
  values: Record<string, unknown>;
  secretState?: Record<string, SecretFieldState>;
  fileRevision?: FileRevision;
  resolvedConfigPath?: string;
  groups?: FieldGroupSpec[];
  fields: UnifiedFieldSpec[];
}

export interface ExtEventSignal {
  kind: 'state' | 'schema';
  windowId: string;
  pluginId: string;
  revision?: number;
  patch?: Record<string, unknown>;
  seq: number;
}

export interface ExtPanelProps {
  instanceId: string;
  ext: ExtensionDecl;
  mode?: 'live' | 'offline';
  embedded?: boolean;
  liveAvailable?: boolean;
  hasRunningWindows?: boolean;
  extEvent?: ExtEventSignal | null;
  onOpenBridgeSettings?: () => void;
  onSwitchToLive?: () => void;
}

export type OccupiedKeysMap = Record<string, Array<{ source: string; owner: string; command?: string }>>;

export interface ExtTuneResp {
  ok?: boolean;
  stale?: boolean;
  revision?: number;
}

export interface ExtSaveResp {
  ok: boolean;
  path: string;
  fileRevision: FileRevision;
  reloadedCount?: number;
  reloadErrors?: string[];
}

export interface ExtActionResp {
  ok: boolean;
  message: string;
  fieldErrors?: Record<string, string>;
  refreshSchema?: boolean;
}

type TranslateFn = (key: MessageKey, params?: Record<string, string | number>) => string;

const OFFLINE_ERR_KEYS: Record<string, MessageKey> = {
  offline_unsupported: 'ext.offlineErrUnsupported',
  package_disabled: 'ext.offlineErrDisabled',
  missing_runtime: 'ext.offlineErrMissingPython',
  hash_mismatch: 'ext.offlineErrHashMismatch',
  quarantine_blocked: 'ext.offlineErrQuarantine',
  start_timeout: 'ext.offlineErrTimeout',
  package_busy: 'ext.offlineErrBusy',
};

export function formatOfflineLoadError(code: string, rawMsg: string, t: TranslateFn): string {
  const key = OFFLINE_ERR_KEYS[code];
  return key ? t(key) : t('ext.offlineErrGeneric', { msg: rawMsg });
}

export function buildInitialExtValues(data: ExtSchemaResp): Record<string, unknown> {
  const nextVals: Record<string, unknown> = { ...(data.values || {}) };
  for (const f of data.fields || []) {
    if (f.type === 'secret') nextVals[f.key] = '';
  }
  return nextVals;
}

export function buildLiveRestorePatch(
  schema: ExtSchemaResp,
  savedValues: Record<string, unknown>,
): Record<string, unknown> {
  const liveRestore: Record<string, unknown> = {};
  for (const f of schema.fields || []) {
    if (f.live && f.type !== 'secret' && f.key in savedValues) {
      liveRestore[f.key] = savedValues[f.key];
    }
  }
  return liveRestore;
}

export function stripSecretValues(
  curVals: Record<string, unknown>,
  secretKeys: Set<string>,
): Record<string, unknown> {
  const out: Record<string, unknown> = { ...curVals };
  for (const k of secretKeys) out[k] = '';
  return out;
}

export function applyExtStatePatch(
  curVals: Record<string, unknown>,
  curSaved: Record<string, unknown>,
  patch: Record<string, unknown>,
  secretKeys: Set<string>,
  pendingPatch: Record<string, unknown>,
): {
  nextVals: Record<string, unknown>;
  nextSaved: Record<string, unknown>;
  valsChanged: boolean;
  savedChanged: boolean;
} {
  const nextVals = { ...curVals };
  const nextSaved = { ...curSaved };
  let valsChanged = false;
  let savedChanged = false;
  for (const [k, v] of Object.entries(patch)) {
    if (secretKeys.has(k) || k in pendingPatch) continue;
    const wasUnmodified = JSON.stringify(curVals[k]) === JSON.stringify(curSaved[k]);
    nextVals[k] = v;
    valsChanged = true;
    if (wasUnmodified) {
      nextSaved[k] = v;
      savedChanged = true;
    }
  }
  return { nextVals, nextSaved, valsChanged, savedChanged };
}

export function formatExtSaveOkMessage(isOffline: boolean, resp: ExtSaveResp, t: TranslateFn): string {
  if (isOffline) {
    const synced = resp.reloadedCount ?? 0;
    return synced > 0
      ? t('ext.saveOkOfflineReloaded', { path: resp.path, count: synced })
      : t('ext.saveOkOffline', { path: resp.path });
  }
  const reloadInfo = resp.reloadErrors?.length
    ? t('ext.reloadWarn', { errs: resp.reloadErrors.join('; ') })
    : t('ext.reloadOk', { count: resp.reloadedCount ?? 1 });
  return t('ext.saveOk', { path: resp.path, info: reloadInfo });
}

export function extractExtErrorDetail(
  err: Error & { body?: { fieldErrors?: Record<string, string>; errors?: string[] } },
): string {
  return err.body?.errors?.length ? err.body.errors.join('; ') : err.message;
}

export function ExtLoadErrorView({
  embedded,
  text,
  loadErrCode,
  onRetry,
  onOpenBridgeSettings,
}: {
  embedded: boolean;
  text: string;
  loadErrCode: string;
  onRetry: () => void;
  onOpenBridgeSettings?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div
      class={embedded ? 'banner err stack small' : 'card banner err stack'}
      role="alert"
      style={{ gap: '8px' }}
    >
      <div>{text}</div>
      <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
        {loadErrCode !== 'offline_unsupported' && loadErrCode !== 'package_disabled' && (
          <button type="button" onClick={onRetry}>
            {t('common.retry')}
          </button>
        )}
        {onOpenBridgeSettings && (
          <button type="button" class="primary" onClick={onOpenBridgeSettings}>
            {t('store.tabBridgeAndShortcuts')}
          </button>
        )}
      </div>
    </div>
  );
}

function ExtHeaderIdentity({
  schema,
  embedded,
  isOffline,
  isPro,
  hasAnySecret,
}: {
  schema: ExtSchemaResp;
  embedded: boolean;
  isOffline: boolean;
  isPro: boolean;
  hasAnySecret: boolean;
}) {
  const { t } = useI18n();
  const modeBadge = (
    <span class={isOffline ? 'badge' : 'badge ok'}>
      {isOffline ? t('ext.modeOfflineBadge') : t('ext.modeLiveBadge')}
    </span>
  );
  const pathText = schema.resolvedConfigPath || schema.configFile;

  if (embedded) {
    return (
      <div class="stack" style={{ gap: '4px' }}>
        <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
          {modeBadge}
          {isPro && (
            <span class="small muted">
              {pathText || t('ext.liveOnly')}
              {hasAnySecret && t('ext.secretProtect')}
            </span>
          )}
        </div>
      </div>
    );
  }
  return (
    <div class="stack" style={{ gap: '4px' }}>
      <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
        <h2 style={{ margin: 0 }}>{schema.displayName}</h2>
        {modeBadge}
      </div>
      {isPro && (
        <div class="small muted">
          <code>{schema.pluginId}</code>
          {pathText ? ` · ${pathText}` : t('ext.liveOnly')}
          {hasAnySecret && t('ext.secretProtect')}
        </div>
      )}
    </div>
  );
}

export function ExtPanelHeader(props: {
  schema: ExtSchemaResp;
  embedded: boolean;
  isOffline: boolean;
  isPro: boolean;
  isDirty: boolean;
  liveAvailable: boolean;
  hasRunningWindows: boolean;
  hasAnySecret: boolean;
  canSave: boolean;
  canAction: boolean;
  saving: boolean;
  runningAction: string;
  onOpenBridgeSettings?: () => void;
  onSwitchToLive?: () => void;
  onResetDraft: () => void;
  onSaveConfig: () => void;
  onRunAction: (act: ActionSpec) => void;
}) {
  const { t } = useI18n();
  const {
    schema,
    embedded,
    isOffline,
    isPro,
    isDirty,
    liveAvailable,
    hasRunningWindows,
    hasAnySecret,
    canSave,
    canAction,
    saving,
    runningAction,
  } = props;

  return (
    <div class={embedded ? 'stack' : 'card stack'} style={embedded ? { gap: '10px' } : undefined}>
      <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <ExtHeaderIdentity
          schema={schema}
          embedded={embedded}
          isOffline={isOffline}
          isPro={isPro}
          hasAnySecret={hasAnySecret}
        />
        <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
          {!embedded && props.onOpenBridgeSettings && (
            <div class="seg-group" role="tablist">
              <button type="button" role="tab" aria-selected="true" class="seg-btn active">
                {t('store.tabDetailedSettings')}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected="false"
                class="seg-btn"
                onClick={props.onOpenBridgeSettings}
              >
                {t('store.tabBridgeAndShortcuts')}
              </button>
            </div>
          )}
          {isDirty && <span class="badge warn">{t('ext.dirty')}</span>}
          <button type="button" onClick={props.onResetDraft} disabled={saving || !isDirty}>
            {t('ext.resetDraft')}
          </button>
          {canSave && (
            <button type="button" class="primary" onClick={props.onSaveConfig} disabled={saving}>
              {saving ? t('common.saving') : isPro ? t('ext.saveBtn') : t('store.simpleOptSaveBtn')}
            </button>
          )}
        </div>
      </div>

      {isOffline && liveAvailable && isDirty && props.onSwitchToLive && (
        <div
          class="banner info row between small"
          role="status"
          aria-live="polite"
          style={{ flexWrap: 'wrap', gap: '8px' }}
        >
          <span>{t('ext.modeLiveSwitchedBanner')}</span>
          <button type="button" class="small" onClick={props.onSwitchToLive}>
            {t('ext.switchLiveBtn')}
          </button>
        </div>
      )}

      {isOffline && !(liveAvailable && isDirty) && (
        <div class="small muted">
          {!liveAvailable && hasRunningWindows ? t('ext.modeOfflineHintRunning') : t('ext.modeOfflineHint')}
        </div>
      )}

      {schema.schemaVersion && schema.schemaVersion > 1 && (
        <div class="banner small" role="status" aria-live="polite">
          {t('ext.newerSchemaWarn', { ver: schema.schemaVersion })}
        </div>
      )}

      {schema.statusItems && schema.statusItems.length > 0 && (
        <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
          {schema.statusItems.map((st, idx) => (
            <span key={idx} class="badge">
              {st.label}: {st.value}
            </span>
          ))}
        </div>
      )}

      {canAction && schema.actions && schema.actions.length > 0 && (
        <div
          class="row"
          style={{ gap: '8px', paddingTop: '6px', borderTop: '1px solid var(--border)', flexWrap: 'wrap' }}
        >
          {schema.actions.map((act) => (
            <button
              key={act.id}
              type="button"
              class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
              disabled={saving || runningAction !== ''}
              title={act.description}
              onClick={() => props.onRunAction(act)}
            >
              {runningAction === act.id ? t('common.working') : act.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function ExtConflictCard({
  conflict,
  values,
  secretKeys,
  onReload,
  onForceSave,
  onCopied,
}: {
  conflict: CASConflictPayload;
  values: Record<string, unknown>;
  secretKeys: Set<string>;
  onReload: () => void;
  onForceSave: (actualRevision: FileRevision) => void;
  onCopied: (text: string) => void;
}) {
  const { t } = useI18n();

  const copyRedactedDraft = () => {
    const safeCopy: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(values)) {
      if (!secretKeys.has(k)) safeCopy[k] = v;
    }
    const ta = document.createElement('textarea');
    ta.value = JSON.stringify(safeCopy, null, 2);
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    onCopied(secretKeys.size > 0 ? t('ext.casCopiedRedacted') : t('ext.casCopied'));
  };

  return (
    <div class="card stack" role="alert" style={{ borderColor: 'var(--warn)' }}>
      <strong>{t('ext.casTitle')}</strong>
      <div class="small muted">{t('ext.casDesc')}</div>
      {conflict.secretsRedacted ? (
        <div class="banner small">{t('ext.casRedacted')}</div>
      ) : conflict.diskDiffFromExpected ? (
        <DiffView diff={conflict.diskDiffFromExpected} title={t('ext.casDiffTitle')} />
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
          {conflict.currentDiskText || t('ext.casEmptyDisk')}
        </pre>
      )}
      <div class="row">
        <button type="button" onClick={onReload}>
          {t('ext.casReload')}
        </button>
        <button type="button" class="primary" onClick={() => onForceSave(conflict.actualRevision)}>
          {t('ext.casForce')}
        </button>
        <button type="button" onClick={copyRedactedDraft}>
          {t('ext.casCopy')}
        </button>
      </div>
    </div>
  );
}
