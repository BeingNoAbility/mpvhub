import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import { FormRenderer } from '../shared/FormRenderer';
import {
  type CASConflictPayload,
  type FileRevision,
  pickExtDisplayName,
  type UnifiedFieldSpec,
} from '../shared/types';
import { adminGet } from './api';
import {
  ExtConflictCard,
  ExtLoadErrorView,
  ExtPanelHeader,
  type ExtPanelProps,
  type ExtSchemaResp,
  type OccupiedKeysMap,
} from './ext/ExtPanelModals';
import {
  createExtFieldUpdater,
  type ExtPanelActionsOpts,
  performExtAction,
  performExtReset,
  performExtSave,
  useExtLiveTune,
  useExtPanelSync,
} from './ext/useExtPanelSync';
import { useUiMode } from './uiMode';

export type { ExtEventSignal } from './ext/ExtPanelModals';

function useExtOccupiedKeys(fields: UnifiedFieldSpec[] | undefined, pluginId: string) {
  const [occupiedKeys, setOccupiedKeys] = useState<OccupiedKeysMap | undefined>(undefined);
  useEffect(() => {
    if (!(fields || []).some((f) => f.type === 'keybinding')) {
      setOccupiedKeys(undefined);
      return;
    }
    let alive = true;
    adminGet<{ occupied?: OccupiedKeysMap }>(
      `/api/admin/store/keybindings?packageId=${encodeURIComponent(pluginId)}`,
    )
      .then((res) => {
        if (alive) setOccupiedKeys(res.occupied || {});
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [fields, pluginId]);
  return occupiedKeys;
}

function ExtPanelBody(p: {
  schema: ExtSchemaResp;
  embedded: boolean;
  isOffline: boolean;
  isPro: boolean;
  isDirty: boolean;
  liveAvailable: boolean;
  hasRunningWindows: boolean;
  secretKeys: Set<string>;
  canSave: boolean;
  canAction: boolean;
  saving: boolean;
  runningAction: string;
  msg: { kind: 'ok' | 'err'; text: string } | null;
  conflict: CASConflictPayload | null;
  values: Record<string, unknown>;
  clearSecrets: Record<string, boolean>;
  fieldErrors: Record<string, string>;
  occupiedKeys: OccupiedKeysMap | undefined;
  resetKey: number;
  actionOpts: ExtPanelActionsOpts;
  onOpenBridgeSettings?: () => void;
  onSwitchToLive?: () => void;
  onReload: () => void;
  onSetMsg: (m: { kind: 'ok' | 'err'; text: string } | null) => void;
  onToggleClearSecret: (k: string, nextClear: boolean) => void;
}) {
  return (
    <div class="stack">
      <ExtPanelHeader
        schema={p.schema}
        embedded={p.embedded}
        isOffline={p.isOffline}
        isPro={p.isPro}
        isDirty={p.isDirty}
        liveAvailable={p.liveAvailable}
        hasRunningWindows={p.hasRunningWindows}
        hasAnySecret={p.secretKeys.size > 0 || p.schema.configMode === '0600'}
        canSave={p.canSave}
        canAction={p.canAction}
        saving={p.saving}
        runningAction={p.runningAction}
        onOpenBridgeSettings={p.onOpenBridgeSettings}
        onSwitchToLive={p.onSwitchToLive}
        onResetDraft={() => void performExtReset(p.actionOpts)}
        onSaveConfig={() => void performExtSave(p.actionOpts)}
        onRunAction={(act) => void performExtAction(p.actionOpts, act)}
      />
      {p.msg && (
        <div
          class={p.msg.kind === 'err' ? 'banner err' : 'banner ok'}
          role={p.msg.kind === 'err' ? 'alert' : 'status'}
          aria-live={p.msg.kind === 'err' ? undefined : 'polite'}
        >
          {p.msg.text}
        </div>
      )}
      {p.conflict && (
        <ExtConflictCard
          conflict={p.conflict}
          values={p.values}
          secretKeys={p.secretKeys}
          onReload={p.onReload}
          onForceSave={(actualRev) => void performExtSave(p.actionOpts, actualRev)}
          onCopied={(text) => p.onSetMsg({ kind: 'ok', text })}
        />
      )}
      <FormRenderer
        fields={p.schema.fields || []}
        groups={p.schema.groups || []}
        values={p.values}
        valueMode="typed"
        layout="grid"
        isPro={p.isPro}
        secretStates={p.schema.secretState}
        clearSecrets={p.clearSecrets}
        fieldErrors={p.fieldErrors}
        occupiedKeys={p.occupiedKeys}
        resetKey={p.resetKey}
        onChange={createExtFieldUpdater(p.actionOpts)}
        onToggleClearSecret={p.onToggleClearSecret}
      />
    </div>
  );
}

export default function ExtPanel({
  instanceId,
  ext,
  mode = 'live',
  embedded = false,
  liveAvailable = false,
  hasRunningWindows = false,
  extEvent,
  onOpenBridgeSettings,
  onSwitchToLive,
}: ExtPanelProps) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const [schema, setSchema] = useState<ExtSchemaResp | null>(null);
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [savedValues, setSavedValues] = useState<Record<string, unknown>>({});
  const [clearSecrets, setClearSecrets] = useState<Record<string, boolean>>({});
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [resetKey, setResetKey] = useState(0);
  const [rev, setRev] = useState<FileRevision | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [runningAction, setRunningAction] = useState<string>('');
  const [msg, setMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [loadErrCode, setLoadErrCode] = useState<string>('');
  const [conflict, setConflict] = useState<CASConflictPayload | null>(null);

  const isOffline = mode === 'offline' || instanceId === 'offline';
  const effCaps = schema?.capabilities || ext.capabilities;
  const effConfigFile = schema?.configFile || ext.configFile;
  const canTune = !isOffline && Boolean(effCaps?.adminTune);
  const canSave = Boolean(effCaps?.adminSave && effConfigFile);
  const canAction = Boolean(effCaps?.adminAction);

  const secretKeys = useMemo(() => {
    const s = new Set<string>(Object.keys(schema?.secretState || {}));
    for (const f of schema?.fields || []) if (f.type === 'secret') s.add(f.key);
    return s;
  }, [schema]);

  const isDirty = useMemo(
    () => Object.values(clearSecrets).some(Boolean) || JSON.stringify(values) !== JSON.stringify(savedValues),
    [values, savedValues, clearSecrets],
  );

  const stateRevRef = useRef(0);
  const valuesRef = useRef(values);
  valuesRef.current = values;
  const savedValuesRef = useRef(savedValues);
  savedValuesRef.current = savedValues;
  const isDirtyRef = useRef(isDirty);
  isDirtyRef.current = isDirty;

  const basePath = isOffline
    ? `/api/admin/ext/offline/${ext.pluginId}`
    : `/api/admin/ext/${encodeURIComponent(instanceId)}/${ext.pluginId}`;

  const { pendingPatchRef, inFlightRef, flushLiveTune, queueLivePatch, clearPendingTune } = useExtLiveTune(
    basePath,
    canTune,
    stateRevRef,
    setMsg,
  );

  const { loadSchema } = useExtPanelSync({
    basePath,
    isOffline,
    instanceId,
    pluginId: ext.pluginId,
    locale,
    liveAvailable,
    isDirty,
    secretKeys,
    extEvent,
    stateRevRef,
    inFlightRef,
    pendingPatchRef,
    clearPendingTune,
    onSwitchToLive,
    valuesRef,
    savedValuesRef,
    isDirtyRef,
    setSchema,
    setValues,
    setSavedValues,
    setClearSecrets,
    setFieldErrors,
    setRev,
    setLoading,
    setMsg,
    setLoadErrCode,
    setConflict,
  });

  const occupiedKeys = useExtOccupiedKeys(schema?.fields, ext.pluginId);

  const actionOpts: ExtPanelActionsOpts = {
    basePath,
    isOffline,
    canTune,
    canSave,
    canAction,
    schema,
    values,
    savedValues,
    clearSecrets,
    fieldErrors,
    rev,
    secretKeys,
    valuesRef,
    savedValuesRef,
    pendingPatchRef,
    flushLiveTune,
    queueLivePatch,
    loadSchema,
    t,
    setValues,
    setSavedValues,
    setClearSecrets,
    setFieldErrors,
    setResetKey,
    setRev,
    setSaving,
    setRunningAction,
    setMsg,
    setConflict,
  };

  if (loading) {
    const extName = pickExtDisplayName(ext, locale);
    return (
      <div class={embedded ? 'small muted' : 'card muted'}>
        {isOffline ? t('ext.offlineLoading', { name: extName }) : t('ext.loading', { name: extName })}
      </div>
    );
  }
  if (!schema) {
    return (
      <ExtLoadErrorView
        embedded={embedded}
        text={msg?.text || t('ext.loadEmpty')}
        loadErrCode={loadErrCode}
        onRetry={() => void loadSchema()}
        onOpenBridgeSettings={onOpenBridgeSettings}
      />
    );
  }

  return (
    <ExtPanelBody
      schema={schema}
      embedded={embedded}
      isOffline={isOffline}
      isPro={isPro}
      isDirty={isDirty}
      liveAvailable={liveAvailable}
      hasRunningWindows={hasRunningWindows}
      secretKeys={secretKeys}
      canSave={canSave}
      canAction={canAction}
      saving={saving}
      runningAction={runningAction}
      msg={msg}
      conflict={conflict}
      values={values}
      clearSecrets={clearSecrets}
      fieldErrors={fieldErrors}
      occupiedKeys={occupiedKeys}
      resetKey={resetKey}
      actionOpts={actionOpts}
      onOpenBridgeSettings={onOpenBridgeSettings}
      onSwitchToLive={onSwitchToLive}
      onReload={() => void loadSchema()}
      onSetMsg={setMsg}
      onToggleClearSecret={(k, nextClear) => {
        setClearSecrets((prev) => ({ ...prev, [k]: nextClear }));
        if (nextClear) setValues((prev) => ({ ...prev, [k]: '' }));
      }}
    />
  );
}
