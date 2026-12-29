import { useCallback, useEffect, useRef } from 'preact/hooks';
import { type MessageKey, type TemplateVars, useI18n } from '../../i18n';
import type { CASConflictPayload, FileRevision, UnifiedFieldSpec } from '../../shared/types';
import { adminGet, adminPost } from '../api';
import {
  type ActionSpec,
  applyExtStatePatch,
  buildInitialExtValues,
  buildLiveRestorePatch,
  type ExtActionResp,
  type ExtEventSignal,
  type ExtSaveResp,
  type ExtSchemaResp,
  type ExtTuneResp,
  extractExtErrorDetail,
  formatExtSaveOkMessage,
  formatOfflineLoadError,
  stripSecretValues,
} from './ExtPanelModals';

export function useExtLiveTune(
  basePath: string,
  canTune: boolean,
  stateRevRef: { current: number },
  onMsg: (msg: { kind: 'ok' | 'err'; text: string }) => void,
) {
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;
  const clientSeqRef = useRef(Date.now());
  const pendingPatchRef = useRef<Record<string, unknown>>({});
  const throttleTimerRef = useRef<number | null>(null);
  const inFlightRef = useRef(false);

  const flushLiveTune = useCallback(async (): Promise<boolean> => {
    if (inFlightRef.current || !canTune || Object.keys(pendingPatchRef.current).length === 0) return true;
    const patch = { ...pendingPatchRef.current };
    pendingPatchRef.current = {};
    const seq = ++clientSeqRef.current;
    inFlightRef.current = true;
    let ok = true;
    try {
      const res = await adminPost<ExtTuneResp>(`${basePath}/tune`, { ...patch, clientSeq: seq });
      if (!res.stale && typeof res.revision === 'number' && res.revision > stateRevRef.current) {
        stateRevRef.current = res.revision;
      }
    } catch (e) {
      ok = false;
      onMsg({ kind: 'err', text: tRef.current('ext.tuneErr', { msg: (e as Error).message }) });
    } finally {
      inFlightRef.current = false;
      if (Object.keys(pendingPatchRef.current).length > 0) {
        if (throttleTimerRef.current !== null) window.clearTimeout(throttleTimerRef.current);
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 80);
      }
    }
    return ok;
  }, [basePath, canTune, stateRevRef, onMsg]);

  const queueLivePatch = useCallback(
    (key: string, nextVal: unknown) => {
      pendingPatchRef.current[key] = nextVal;
      if (throttleTimerRef.current === null) {
        throttleTimerRef.current = window.setTimeout(() => {
          throttleTimerRef.current = null;
          void flushLiveTune();
        }, 100);
      }
    },
    [flushLiveTune],
  );

  const clearPendingTune = useCallback(() => {
    if (throttleTimerRef.current !== null) {
      window.clearTimeout(throttleTimerRef.current);
      throttleTimerRef.current = null;
    }
    pendingPatchRef.current = {};
  }, []);

  return { pendingPatchRef, inFlightRef, flushLiveTune, queueLivePatch, clearPendingTune };
}

function handleIncomingExtEvent(opts: {
  extEvent: ExtEventSignal;
  isOffline: boolean;
  instanceId: string;
  pluginId: string;
  secretKeys: Set<string>;
  handledExtEventSeqRef: { current: number };
  isDirtyRef: { current: boolean };
  inFlightRef: { current: boolean };
  stateRevRef: { current: number };
  valuesRef: { current: Record<string, unknown> };
  savedValuesRef: { current: Record<string, unknown> };
  pendingPatchRef: { current: Record<string, unknown> };
  onLoadSchemaSilent: () => void;
  onValues: (next: Record<string, unknown>) => void;
  onSavedValues: (next: Record<string, unknown>) => void;
}) {
  const { extEvent } = opts;
  if (opts.isOffline || extEvent.seq <= opts.handledExtEventSeqRef.current) return;
  opts.handledExtEventSeqRef.current = extEvent.seq;
  if (extEvent.windowId !== opts.instanceId || extEvent.pluginId !== opts.pluginId) return;
  if (extEvent.kind === 'schema') {
    if (!opts.isDirtyRef.current) opts.onLoadSchemaSilent();
    return;
  }
  if (extEvent.kind !== 'state' || !extEvent.patch || opts.inFlightRef.current) return;
  if (extEvent.revision !== undefined && extEvent.revision < opts.stateRevRef.current) return;
  if (extEvent.revision !== undefined) opts.stateRevRef.current = extEvent.revision;
  const { nextVals, nextSaved, valsChanged, savedChanged } = applyExtStatePatch(
    opts.valuesRef.current,
    opts.savedValuesRef.current,
    extEvent.patch,
    opts.secretKeys,
    opts.pendingPatchRef.current,
  );
  if (valsChanged) {
    opts.valuesRef.current = nextVals;
    opts.onValues(nextVals);
  }
  if (savedChanged) {
    opts.savedValuesRef.current = nextSaved;
    opts.onSavedValues(nextSaved);
  }
}

export function useExtPanelSync(opts: {
  basePath: string;
  isOffline: boolean;
  instanceId: string;
  pluginId: string;
  locale: string;
  liveAvailable: boolean;
  isDirty: boolean;
  secretKeys: Set<string>;
  extEvent?: ExtEventSignal | null;
  stateRevRef: { current: number };
  inFlightRef: { current: boolean };
  pendingPatchRef: { current: Record<string, unknown> };
  clearPendingTune: () => void;
  onSwitchToLive?: () => void;
  valuesRef: { current: Record<string, unknown> };
  savedValuesRef: { current: Record<string, unknown> };
  isDirtyRef: { current: boolean };
  setSchema: (s: ExtSchemaResp | null) => void;
  setValues: (v: Record<string, unknown>) => void;
  setSavedValues: (v: Record<string, unknown>) => void;
  setClearSecrets: (v: Record<string, boolean>) => void;
  setFieldErrors: (v: Record<string, string>) => void;
  setRev: (r: FileRevision | undefined) => void;
  setLoading: (v: boolean) => void;
  setMsg: (m: { kind: 'ok' | 'err'; text: string } | null) => void;
  setLoadErrCode: (c: string) => void;
  setConflict: (c: CASConflictPayload | null) => void;
}) {
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;
  const localeRef = useRef(opts.locale);
  localeRef.current = opts.locale;
  const latestExtEventSeqRef = useRef(opts.extEvent?.seq ?? 0);
  latestExtEventSeqRef.current = opts.extEvent?.seq ?? 0;
  const loadReqSeqRef = useRef(0);
  const prevLocaleRef = useRef(opts.locale);
  const handledExtEventSeqRef = useRef(opts.extEvent?.seq ?? 0);

  const {
    basePath,
    isOffline,
    instanceId,
    pluginId,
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
  } = opts;

  const hydrateFromSchema = useCallback(
    (data: ExtSchemaResp, hOpts?: { preserveDraft?: boolean }) => {
      const nextVals = buildInitialExtValues(data);
      setSchema(data);
      setSavedValues({ ...nextVals });
      savedValuesRef.current = { ...nextVals };
      setRev(data.fileRevision);
      if (hOpts?.preserveDraft && isDirtyRef.current) return;
      setValues(nextVals);
      valuesRef.current = nextVals;
      setClearSecrets({});
      setFieldErrors({});
    },
    [
      isDirtyRef,
      savedValuesRef,
      valuesRef,
      setSchema,
      setSavedValues,
      setRev,
      setValues,
      setClearSecrets,
      setFieldErrors,
    ],
  );

  const loadSchema = useCallback(
    async (lOpts?: { silent?: boolean; preserveDraft?: boolean }): Promise<boolean> => {
      const reqSeq = ++loadReqSeqRef.current;
      const silent = Boolean(lOpts?.silent);
      if (!silent) {
        setLoading(true);
        setMsg(null);
        setLoadErrCode('');
        setConflict(null);
      }
      try {
        const data = await adminGet<ExtSchemaResp>(`${basePath}/schema`);
        if (reqSeq !== loadReqSeqRef.current) return false;
        hydrateFromSchema(data, { preserveDraft: lOpts?.preserveDraft });
        return true;
      } catch (e) {
        if (reqSeq !== loadReqSeqRef.current) return false;
        if (!silent) {
          const err = e as Error & { body?: { code?: string; error?: string } };
          const code = err.body?.code || '';
          setLoadErrCode(code);
          setSchema(null);
          setMsg({
            kind: 'err',
            text: isOffline
              ? formatOfflineLoadError(code, err.body?.error || err.message, tRef.current)
              : tRef.current('ext.loadErr', { msg: err.message }),
          });
        }
        return false;
      } finally {
        if (reqSeq === loadReqSeqRef.current) setLoading(false);
      }
    },
    [basePath, isOffline, hydrateFromSchema, setLoading, setMsg, setLoadErrCode, setConflict, setSchema],
  );

  useEffect(() => {
    prevLocaleRef.current = localeRef.current;
    stateRevRef.current = 0;
    handledExtEventSeqRef.current = latestExtEventSeqRef.current;
    void loadSchema();
    return () => {
      loadReqSeqRef.current++;
      clearPendingTune();
    };
  }, [loadSchema, clearPendingTune, stateRevRef]);

  useEffect(() => {
    if (prevLocaleRef.current === locale) return;
    prevLocaleRef.current = locale;
    void loadSchema({ silent: true, preserveDraft: true });
  }, [locale, loadSchema]);

  useEffect(() => {
    if (isOffline && liveAvailable && !isDirty && onSwitchToLive) onSwitchToLive();
  }, [isOffline, liveAvailable, isDirty, onSwitchToLive]);

  useEffect(() => {
    if (!extEvent) return;
    handleIncomingExtEvent({
      extEvent,
      isOffline,
      instanceId,
      pluginId,
      secretKeys,
      handledExtEventSeqRef,
      isDirtyRef,
      inFlightRef,
      stateRevRef,
      valuesRef,
      savedValuesRef,
      pendingPatchRef,
      onLoadSchemaSilent: () => {
        void loadSchema({ silent: true });
      },
      onValues: setValues,
      onSavedValues: setSavedValues,
    });
  }, [
    extEvent,
    isOffline,
    instanceId,
    pluginId,
    secretKeys,
    loadSchema,
    isDirtyRef,
    inFlightRef,
    stateRevRef,
    valuesRef,
    savedValuesRef,
    pendingPatchRef,
    setValues,
    setSavedValues,
  ]);

  return { loadSchema };
}

export interface ExtPanelActionsOpts {
  basePath: string;
  isOffline: boolean;
  canTune: boolean;
  canSave: boolean;
  canAction: boolean;
  schema: ExtSchemaResp | null;
  values: Record<string, unknown>;
  savedValues: Record<string, unknown>;
  clearSecrets: Record<string, boolean>;
  fieldErrors: Record<string, string>;
  rev: FileRevision | undefined;
  secretKeys: Set<string>;
  valuesRef: { current: Record<string, unknown> };
  savedValuesRef: { current: Record<string, unknown> };
  pendingPatchRef: { current: Record<string, unknown> };
  flushLiveTune: () => Promise<boolean>;
  queueLivePatch: (key: string, nextVal: unknown) => void;
  loadSchema: (opts?: { silent?: boolean; preserveDraft?: boolean }) => Promise<boolean>;
  t: (key: MessageKey, vars?: TemplateVars) => string;
  setValues: (
    next: Record<string, unknown> | ((prev: Record<string, unknown>) => Record<string, unknown>),
  ) => void;
  setSavedValues: (v: Record<string, unknown>) => void;
  setClearSecrets: (
    next: Record<string, boolean> | ((prev: Record<string, boolean>) => Record<string, boolean>),
  ) => void;
  setFieldErrors: (
    next: Record<string, string> | ((prev: Record<string, string>) => Record<string, string>),
  ) => void;
  setResetKey: (updater: (k: number) => number) => void;
  setRev: (r: FileRevision | undefined) => void;
  setSaving: (v: boolean) => void;
  setRunningAction: (id: string) => void;
  setMsg: (m: { kind: 'ok' | 'err'; text: string } | null) => void;
  setConflict: (c: CASConflictPayload | null) => void;
}

export async function performExtSave(opts: ExtPanelActionsOpts, overrideRev?: FileRevision): Promise<void> {
  if (!opts.canSave) return;
  opts.setSaving(true);
  opts.setMsg(null);
  opts.setConflict(null);
  opts.setFieldErrors({});
  try {
    const clearList = Object.entries(opts.clearSecrets)
      .filter(([, on]) => on)
      .map(([k]) => k);
    const resp = await adminPost<ExtSaveResp>(`${opts.basePath}/save`, {
      values: opts.values,
      clearSecrets: clearList.length > 0 ? clearList : undefined,
      expectedRevision: overrideRev ?? opts.rev,
    });
    if (!(await opts.loadSchema({ silent: true }))) {
      const syncedVals = stripSecretValues(opts.valuesRef.current, opts.secretKeys);
      opts.setValues(syncedVals);
      opts.valuesRef.current = syncedVals;
      opts.setSavedValues({ ...syncedVals });
      opts.savedValuesRef.current = { ...syncedVals };
      opts.setClearSecrets({});
    }
    if (resp.fileRevision) opts.setRev(resp.fileRevision);
    opts.setMsg({ kind: 'ok', text: formatExtSaveOkMessage(opts.isOffline, resp, opts.t) });
  } catch (e) {
    const err = e as Error & {
      status?: number;
      body?: CASConflictPayload & { fieldErrors?: Record<string, string>; errors?: string[] };
    };
    if (err.status === 409 && err.body) opts.setConflict(err.body);
    else {
      if (err.body?.fieldErrors) opts.setFieldErrors(err.body.fieldErrors);
      opts.setMsg({ kind: 'err', text: opts.t('ext.saveErr', { msg: extractExtErrorDetail(err) }) });
    }
  } finally {
    opts.setSaving(false);
  }
}

export async function performExtAction(opts: ExtPanelActionsOpts, act: ActionSpec): Promise<void> {
  if (!opts.canAction) return;
  opts.setRunningAction(act.id);
  opts.setMsg(null);
  opts.setFieldErrors({});
  try {
    const res = await adminPost<ExtActionResp>(`${opts.basePath}/action`, {
      actionId: act.id,
      draftValues: act.passDraftValues ? opts.values : undefined,
    });
    if (res.fieldErrors) opts.setFieldErrors(res.fieldErrors);
    if (res.refreshSchema) await opts.loadSchema({ silent: true });
    opts.setMsg({
      kind: res.ok ? 'ok' : 'err',
      text: res.message || (res.ok ? opts.t('ext.actionDone') : opts.t('ext.actionFail')),
    });
  } catch (e) {
    const err = e as Error & { body?: { fieldErrors?: Record<string, string>; errors?: string[] } };
    if (err.body?.fieldErrors) opts.setFieldErrors(err.body.fieldErrors);
    opts.setMsg({ kind: 'err', text: opts.t('ext.actionErr', { msg: extractExtErrorDetail(err) }) });
  } finally {
    opts.setRunningAction('');
  }
}

export function createExtFieldUpdater(opts: ExtPanelActionsOpts) {
  return (field: UnifiedFieldSpec, nextVal: unknown) => {
    if (field.readonly) return;
    opts.setValues((prev) => ({ ...prev, [field.key]: nextVal }));
    if (opts.fieldErrors[field.key]) {
      opts.setFieldErrors((prev) => {
        const copy = { ...prev };
        delete copy[field.key];
        return copy;
      });
    }
    if (field.type === 'secret' && String(nextVal || '').trim() !== '') {
      opts.setClearSecrets((prev) => ({ ...prev, [field.key]: false }));
    }
    if (field.live && opts.canTune && field.type !== 'secret') opts.queueLivePatch(field.key, nextVal);
  };
}

export async function performExtReset(opts: ExtPanelActionsOpts): Promise<void> {
  opts.setValues({ ...opts.savedValues });
  opts.setClearSecrets({});
  opts.setFieldErrors({});
  opts.setResetKey((k) => k + 1);
  if (opts.canTune && opts.schema) {
    opts.pendingPatchRef.current = buildLiveRestorePatch(opts.schema, opts.savedValues);
    if (!(await opts.flushLiveTune())) return;
  }
  opts.setMsg({ kind: 'ok', text: opts.t('ext.resetOk') });
}
