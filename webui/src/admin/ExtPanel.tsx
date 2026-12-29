import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import { useI18n } from '../i18n';
import { useUiMode } from './uiMode';
import { FormRenderer } from '../shared/FormRenderer';
import {
  pickExtDisplayName,
  type CASConflictPayload,
  type ExtensionDecl,
  type FieldGroupSpec,
  type FileRevision,
  type SecretFieldState,
  type UnifiedFieldSpec,
} from '../shared/types';

interface StatusItemSpec {
  label: string;
  value: string;
}

interface ActionSpec {
  id: string;
  label: string;
  description?: string;
  variant?: 'default' | 'primary' | 'danger';
  passDraftValues?: boolean;
}

interface ExtSchemaResp {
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
}: {
  instanceId: string;
  ext: ExtensionDecl;
  mode?: 'live' | 'offline';
  embedded?: boolean;
  liveAvailable?: boolean;
  hasRunningWindows?: boolean;
  extEvent?: ExtEventSignal | null;
  onOpenBridgeSettings?: () => void;
  onSwitchToLive?: () => void;
}) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const [schema, setSchema] = useState<ExtSchemaResp | null>(null);
  const [values, setValues] = useState<Record<string, unknown>>({});
  const [savedValues, setSavedValues] = useState<Record<string, unknown>>({});
  const [clearSecrets, setClearSecrets] = useState<Record<string, boolean>>({});
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [resetKey, setResetKey] = useState(0);
  const [occupiedKeys, setOccupiedKeys] = useState<Record<string, Array<{ source: string; owner: string; command?: string }>> | undefined>(undefined);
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
    for (const f of schema?.fields || []) {
      if (f.type === 'secret') s.add(f.key);
    }
    return s;
  }, [schema]);

  const isDirty = useMemo(() => {
    if (Object.values(clearSecrets).some(Boolean)) return true;
    return JSON.stringify(values) !== JSON.stringify(savedValues);
  }, [values, savedValues, clearSecrets]);

  const clientSeqRef = useRef(Date.now());
  const stateRevRef = useRef(0);
  const pendingPatchRef = useRef<Record<string, unknown>>({});
  const throttleTimerRef = useRef<number | null>(null);
  const inFlightRef = useRef(false);
  const loadReqSeqRef = useRef(0);
  const prevLocaleRef = useRef(locale);
  const handledExtEventSeqRef = useRef(extEvent?.seq ?? 0);
  const valuesRef = useRef(values);
  valuesRef.current = values;
  const savedValuesRef = useRef(savedValues);
  savedValuesRef.current = savedValues;
  const isDirtyRef = useRef(isDirty);
  isDirtyRef.current = isDirty;

  const basePath = isOffline
    ? `/api/admin/ext/offline/${ext.pluginId}`
    : `/api/admin/ext/${encodeURIComponent(instanceId)}/${ext.pluginId}`;

  const hydrateFromSchema = (data: ExtSchemaResp, opts?: { preserveDraft?: boolean }) => {
    const nextVals: Record<string, unknown> = { ...(data.values || {}) };
    for (const f of data.fields || []) {
      if (f.type === 'secret') {
        nextVals[f.key] = '';
      }
    }
    setSchema(data);
    setSavedValues({ ...nextVals });
    savedValuesRef.current = { ...nextVals };
    setRev(data.fileRevision);
    if (opts?.preserveDraft && isDirtyRef.current) {
      return;
    }
    setValues(nextVals);
    valuesRef.current = nextVals;
    setClearSecrets({});
    setFieldErrors({});
  };

  const formatOfflineLoadError = (code: string, rawMsg: string): string => {
    switch (code) {
      case 'offline_unsupported':
        return t('ext.offlineErrUnsupported');
      case 'package_disabled':
        return t('ext.offlineErrDisabled');
      case 'missing_runtime':
        return t('ext.offlineErrMissingPython');
      case 'hash_mismatch':
        return t('ext.offlineErrHashMismatch');
      case 'quarantine_blocked':
        return t('ext.offlineErrQuarantine');
      case 'start_timeout':
        return t('ext.offlineErrTimeout');
      case 'package_busy':
        return t('ext.offlineErrBusy');
      default:
        return t('ext.offlineErrGeneric', { msg: rawMsg });
    }
  };

  const loadSchema = async (opts?: { silent?: boolean; preserveDraft?: boolean }): Promise<boolean> => {
    const reqSeq = ++loadReqSeqRef.current;
    const silent = Boolean(opts?.silent);
    if (!silent) {
      setLoading(true);
      setMsg(null);
      setLoadErrCode('');
      setConflict(null);
    }
    try {
      const data = await adminGet<ExtSchemaResp>(`${basePath}/schema`);
      if (reqSeq !== loadReqSeqRef.current) return false;
      hydrateFromSchema(data, { preserveDraft: opts?.preserveDraft });
      return true;
    } catch (e) {
      if (reqSeq !== loadReqSeqRef.current) return false;
      if (!silent) {
        const err = e as Error & { body?: { code?: string; error?: string } };
        const code = err.body?.code || '';
        setLoadErrCode(code);
        setSchema(null);
        if (isOffline) {
          setMsg({ kind: 'err', text: formatOfflineLoadError(code, err.body?.error || err.message) });
        } else {
          setMsg({ kind: 'err', text: t('ext.loadErr', { msg: err.message }) });
        }
      }
      return false;
    } finally {
      if (reqSeq === loadReqSeqRef.current) {
        setLoading(false);
      }
    }
  };

  // Re-fetch cleanly on window/plugin/mode switch
  useEffect(() => {
    prevLocaleRef.current = locale;
    stateRevRef.current = 0;
    handledExtEventSeqRef.current = extEvent?.seq ?? 0;
    void loadSchema();
    return () => {
      loadReqSeqRef.current++;
      if (throttleTimerRef.current !== null) {
        window.clearTimeout(throttleTimerRef.current);
        throttleTimerRef.current = null;
      }
      pendingPatchRef.current = {};
    };
  }, [instanceId, ext.pluginId, mode]);

  // Refresh localized schema metadata on UI locale switch without clobbering unsaved drafts
  useEffect(() => {
    if (prevLocaleRef.current === locale) return;
    prevLocaleRef.current = locale;
    void loadSchema({ silent: true, preserveDraft: true });
  }, [locale]);

  // Auto-upgrade from offline -> live when mpv starts and user has no unsaved edits
  useEffect(() => {
    if (isOffline && liveAvailable && !isDirty && onSwitchToLive) {
      onSwitchToLive();
    }
  }, [isOffline, liveAvailable, isDirty]);

  // React to multiplexed upstream SSE events (`ext.schema` / `ext.state`)
  useEffect(() => {
    if (isOffline || !extEvent) return;
    if (extEvent.seq <= handledExtEventSeqRef.current) return;
    handledExtEventSeqRef.current = extEvent.seq;
    if (extEvent.windowId !== instanceId || extEvent.pluginId !== ext.pluginId) return;
    if (extEvent.kind === 'schema') {
      if (!isDirtyRef.current) void loadSchema({ silent: true });
      return;
    }
    if (extEvent.kind === 'state' && extEvent.patch) {
      // Protect actively dragged sliders while a live tune POST is in flight.
      if (inFlightRef.current) return;
      if (extEvent.revision !== undefined && extEvent.revision < stateRevRef.current) return;
      if (extEvent.revision !== undefined) stateRevRef.current = extEvent.revision;
      const curVals = valuesRef.current;
      const curSaved = savedValuesRef.current;
      const nextVals = { ...curVals };
      const nextSaved = { ...curSaved };
      let valsChanged = false;
      let savedChanged = false;
      for (const [k, v] of Object.entries(extEvent.patch || {})) {
        if (secretKeys.has(k) || (k in pendingPatchRef.current)) continue;
        const wasUnmodified = JSON.stringify(curVals[k]) === JSON.stringify(curSaved[k]);
        nextVals[k] = v;
        valsChanged = true;
        if (wasUnmodified) {
          nextSaved[k] = v;
          savedChanged = true;
        }
      }
      if (valsChanged) {
        valuesRef.current = nextVals;
        setValues(nextVals);
      }
      if (savedChanged) {
        savedValuesRef.current = nextSaved;
        setSavedValues(nextSaved);
      }
    }
  }, [extEvent?.seq]);

  const flushLiveTune = async (): Promise<boolean> => {
    if (inFlightRef.current || !canTune) return true;
    const keys = Object.keys(pendingPatchRef.current);
    if (keys.length === 0) return true;

    const patch = { ...pendingPatchRef.current };
    pendingPatchRef.current = {};
    const seq = ++clientSeqRef.current;
    inFlightRef.current = true;
    let ok = true;
    try {
      const res = await adminPost<{ ok?: boolean; stale?: boolean; revision?: number }>(
        `${basePath}/tune`,
        { ...patch, clientSeq: seq },
      );
      if (!res.stale && typeof res.revision === 'number' && res.revision > stateRevRef.current) {
        stateRevRef.current = res.revision;
      }
    } catch (e) {
      ok = false;
      setMsg({ kind: 'err', text: t('ext.tuneErr', { msg: (e as Error).message }) });
    } finally {
      inFlightRef.current = false;
      if (Object.keys(pendingPatchRef.current).length > 0) {
        if (throttleTimerRef.current !== null) {
          window.clearTimeout(throttleTimerRef.current);
        }
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 80);
      }
    }
    return ok;
  };

  const updateField = (field: UnifiedFieldSpec, nextVal: unknown) => {
    if (field.readonly) return;
    setValues((prev) => ({ ...prev, [field.key]: nextVal }));
    if (fieldErrors[field.key]) {
      setFieldErrors((prev) => {
        const copy = { ...prev };
        delete copy[field.key];
        return copy;
      });
    }
    if (field.type === 'secret' && String(nextVal || '').trim() !== '') {
      setClearSecrets((prev) => ({ ...prev, [field.key]: false }));
    }
    if (field.live && canTune && field.type !== 'secret') {
      pendingPatchRef.current[field.key] = nextVal;
      if (throttleTimerRef.current === null) {
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 100);
      }
    }
  };

  useEffect(() => {
    const hasKeybinding = (schema?.fields || []).some((f) => f.type === 'keybinding');
    if (!hasKeybinding) {
      setOccupiedKeys(undefined);
      return;
    }
    let alive = true;
    adminGet<{ occupied?: Record<string, Array<{ source: string; owner: string; command?: string }>> }>(
      `/api/admin/store/keybindings?packageId=${encodeURIComponent(ext.pluginId)}`,
    )
      .then((res) => {
        if (alive) setOccupiedKeys(res.occupied || {});
      })
      .catch(() => {});
    return () => { alive = false; };
  }, [schema?.fields, ext.pluginId]);

  const resetDraft = async () => {
    setValues({ ...savedValues });
    setClearSecrets({});
    setFieldErrors({});
    setResetKey((k) => k + 1);
    if (canTune && schema) {
      const liveRestore: Record<string, unknown> = {};
      for (const f of schema.fields || []) {
        if (f.live && f.type !== 'secret' && f.key in savedValues) {
          liveRestore[f.key] = savedValues[f.key];
        }
      }
      pendingPatchRef.current = liveRestore;
      const ok = await flushLiveTune();
      if (!ok) return;
    }
    setMsg({ kind: 'ok', text: t('ext.resetOk') });
  };

  const saveConfig = async (overrideRev?: FileRevision) => {
    if (!canSave) return;
    setSaving(true);
    setMsg(null);
    setConflict(null);
    setFieldErrors({});
    try {
      const clearList = Object.entries(clearSecrets)
        .filter(([, on]) => on)
        .map(([k]) => k);
      const resp = await adminPost<{
        ok: boolean;
        path: string;
        fileRevision: FileRevision;
        reloadedCount?: number;
        reloadErrors?: string[];
      }>(`${basePath}/save`, {
        values,
        clearSecrets: clearList.length > 0 ? clearList : undefined,
        expectedRevision: overrideRev ?? rev,
      });
      const reloaded = await loadSchema({ silent: true });
      if (!reloaded) {
        const syncedVals: Record<string, unknown> = { ...valuesRef.current };
        for (const k of secretKeys) {
          syncedVals[k] = '';
        }
        setValues(syncedVals);
        valuesRef.current = syncedVals;
        setSavedValues({ ...syncedVals });
        savedValuesRef.current = { ...syncedVals };
        setClearSecrets({});
      }
      if (resp.fileRevision) {
        setRev(resp.fileRevision);
      }
      if (isOffline) {
        const synced = resp.reloadedCount ?? 0;
        setMsg({
          kind: 'ok',
          text: synced > 0
            ? t('ext.saveOkOfflineReloaded', { path: resp.path, count: synced })
            : t('ext.saveOkOffline', { path: resp.path }),
        });
      } else {
        const reloadInfo = resp.reloadErrors?.length
          ? t('ext.reloadWarn', { errs: resp.reloadErrors.join('; ') })
          : t('ext.reloadOk', { count: resp.reloadedCount ?? 1 });
        setMsg({ kind: 'ok', text: t('ext.saveOk', { path: resp.path, info: reloadInfo }) });
      }
    } catch (e) {
      const err = e as Error & {
        status?: number;
        body?: CASConflictPayload & { fieldErrors?: Record<string, string>; errors?: string[] };
      };
      if (err.status === 409 && err.body) {
        setConflict(err.body);
      } else {
        if (err.body?.fieldErrors) {
          setFieldErrors(err.body.fieldErrors);
        }
        const detail = err.body?.errors?.length ? err.body.errors.join('; ') : err.message;
        setMsg({ kind: 'err', text: t('ext.saveErr', { msg: detail }) });
      }
    } finally {
      setSaving(false);
    }
  };

  const runAction = async (act: ActionSpec) => {
    if (!canAction) return;
    setRunningAction(act.id);
    setMsg(null);
    setFieldErrors({});
    try {
      const res = await adminPost<{
        ok: boolean;
        message: string;
        fieldErrors?: Record<string, string>;
        refreshSchema?: boolean;
      }>(`${basePath}/action`, {
        actionId: act.id,
        draftValues: act.passDraftValues ? values : undefined,
      });
      if (res.fieldErrors) {
        setFieldErrors(res.fieldErrors);
      }
      if (res.refreshSchema) {
        await loadSchema({ silent: true });
      }
      setMsg({ kind: res.ok ? 'ok' : 'err', text: res.message || (res.ok ? t('ext.actionDone') : t('ext.actionFail')) });
    } catch (e) {
      const err = e as Error & { body?: { fieldErrors?: Record<string, string>; errors?: string[] } };
      if (err.body?.fieldErrors) {
        setFieldErrors(err.body.fieldErrors);
      }
      const detail = err.body?.errors?.length ? err.body.errors.join('; ') : err.message;
      setMsg({ kind: 'err', text: t('ext.actionErr', { msg: detail }) });
    } finally {
      setRunningAction('');
    }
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
      <div class={embedded ? 'banner err stack small' : 'card banner err stack'} role="alert" style={{ gap: '8px' }}>
        <div>{msg?.text || t('ext.loadEmpty')}</div>
        <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
          {loadErrCode !== 'offline_unsupported' && loadErrCode !== 'package_disabled' && (
            <button type="button" onClick={() => void loadSchema()}>{t('common.retry')}</button>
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

  const hasAnySecret = secretKeys.size > 0 || schema.configMode === '0600';

  return (
    <div class="stack">
      <div class={embedded ? 'stack' : 'card stack'} style={embedded ? { gap: '10px' } : undefined}>
        <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
          <div class="stack" style={{ gap: '4px' }}>
            {!embedded && (
              <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
                <h2 style={{ margin: 0 }}>{schema.displayName}</h2>
                <span class={isOffline ? 'badge' : 'badge ok'}>
                  {isOffline ? t('ext.modeOfflineBadge') : t('ext.modeLiveBadge')}
                </span>
              </div>
            )}
            {embedded && (
              <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                <span class={isOffline ? 'badge' : 'badge ok'}>
                  {isOffline ? t('ext.modeOfflineBadge') : t('ext.modeLiveBadge')}
                </span>
                {isPro && (
                  <span class="small muted">
                    {schema.resolvedConfigPath || schema.configFile || t('ext.liveOnly')}
                    {hasAnySecret && t('ext.secretProtect')}
                  </span>
                )}
              </div>
            )}
            {!embedded && isPro && (
              <div class="small muted">
                <code>{schema.pluginId}</code>
                {schema.resolvedConfigPath || schema.configFile
                  ? ` · ${schema.resolvedConfigPath || schema.configFile}`
                  : t('ext.liveOnly')}
                {hasAnySecret && t('ext.secretProtect')}
              </div>
            )}
          </div>
          <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
            {!embedded && onOpenBridgeSettings && (
              <div class="seg-group" role="tablist">
                <button type="button" role="tab" aria-selected="true" class="seg-btn active">
                  {t('store.tabDetailedSettings')}
                </button>
                <button type="button" role="tab" aria-selected="false" class="seg-btn" onClick={onOpenBridgeSettings}>
                  {t('store.tabBridgeAndShortcuts')}
                </button>
              </div>
            )}
            {isDirty && <span class="badge warn">{t('ext.dirty')}</span>}
            <button type="button" onClick={() => void resetDraft()} disabled={saving || !isDirty}>{t('ext.resetDraft')}</button>
            {canSave && (
              <button type="button" class="primary" onClick={() => void saveConfig()} disabled={saving}>
                {saving ? t('common.saving') : (isPro ? t('ext.saveBtn') : t('store.simpleOptSaveBtn'))}
              </button>
            )}
          </div>
        </div>

        {isOffline && liveAvailable && isDirty && onSwitchToLive && (
          <div class="banner info row between small" role="status" aria-live="polite" style={{ flexWrap: 'wrap', gap: '8px' }}>
            <span>{t('ext.modeLiveSwitchedBanner')}</span>
            <button type="button" class="small" onClick={onSwitchToLive}>{t('ext.switchLiveBtn')}</button>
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
          <div class="row" style={{ gap: '8px', paddingTop: '6px', borderTop: '1px solid var(--border)', flexWrap: 'wrap' }}>
            {schema.actions.map((act) => (
              <button
                key={act.id}
                type="button"
                class={act.variant === 'danger' ? 'danger' : act.variant === 'primary' ? 'primary' : ''}
                disabled={saving || runningAction !== ''}
                title={act.description}
                onClick={() => void runAction(act)}
              >
                {runningAction === act.id ? t('common.working') : act.label}
              </button>
            ))}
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

      {conflict && (
        <div class="card stack" role="alert" style={{ borderColor: 'var(--warn)' }}>
          <strong>{t('ext.casTitle')}</strong>
          <div class="small muted">{t('ext.casDesc')}</div>
          {conflict.secretsRedacted ? (
            <div class="banner small">{t('ext.casRedacted')}</div>
          ) : conflict.diskDiffFromExpected ? (
            <DiffView diff={conflict.diskDiffFromExpected} title={t('ext.casDiffTitle')} />
          ) : (
            <pre class="small" style={{ background: 'var(--diff-bg)', padding: '10px', borderRadius: '8px', overflow: 'auto', maxHeight: '180px' }}>
              {conflict.currentDiskText || t('ext.casEmptyDisk')}
            </pre>
          )}
          <div class="row">
            <button type="button" onClick={() => void loadSchema()}>{t('ext.casReload')}</button>
            <button type="button" class="primary" onClick={() => void saveConfig(conflict.actualRevision)}>
              {t('ext.casForce')}
            </button>
            <button
              type="button"
              onClick={() => {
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
                setMsg({
                  kind: 'ok',
                  text: secretKeys.size > 0
                    ? t('ext.casCopiedRedacted')
                    : t('ext.casCopied'),
                });
              }}
            >
              {t('ext.casCopy')}
            </button>
          </div>
        </div>
      )}

      <FormRenderer
        fields={schema.fields || []}
        groups={schema.groups || []}
        values={values}
        valueMode="typed"
        layout="grid"
        isPro={isPro}
        secretStates={schema.secretState}
        clearSecrets={clearSecrets}
        fieldErrors={fieldErrors}
        occupiedKeys={occupiedKeys}
        resetKey={resetKey}
        onChange={updateField}
        onToggleClearSecret={(k, nextClear) => {
          setClearSecrets((prev) => ({ ...prev, [k]: nextClear }));
          if (nextClear) {
            setValues((prev) => ({ ...prev, [k]: '' }));
          }
        }}
      />
    </div>
  );
}
