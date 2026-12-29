import { useCallback, useEffect, useRef, useState } from 'preact/hooks';
import { type MessageKey, type TemplateVars, useI18n } from '../../i18n';
import * as T from '../../shared/types';
import type { ExtEventSignal } from '../ExtPanel';
import { useUiMode } from '../uiMode';
import { makeOptState, type OptEditorState, ScriptOptsTab } from './PluginScriptOptsTab';
import { type KbDraftMap, ShortcutsTab, useKeyRecorder } from './PluginShortcutsTab';
import { postPluginKeybindings, postPluginScriptOpts } from './StoreInstalledTab';
import * as S from './storeHelpers';

type ExtPanelModule = typeof import('../ExtPanel');

let cachedExtPanel: ExtPanelModule['default'] | null = null;
let lastScrolledOpenSeq = 0;

export interface PluginOptionsModalProps {
  session: S.PluginOptSession;
  lockedPkg?: S.LockedPackage;
  pkgById: Record<string, S.PackageManifest>;
  tapId: string;
  instances: T.PublicInstance[];
  activeInstance: T.PublicInstance | null;
  lastExtEvent?: ExtEventSignal | null;
  busy: boolean;
  onSessionChange: (next: S.PluginOptSession | null) => void;
  onReload: (pkgId: string, tab: S.PluginOptTab) => void;
  onBusyChange: (busy: boolean) => void;
  onSetMessages: (err: string, ok: string) => void;
}

function useExtPanelLoader(hasExt: boolean) {
  const [ExtPanelComp, setExtPanelComp] = useState<ExtPanelModule['default'] | null>(() => cachedExtPanel);
  const [extLoadErr, setExtLoadErr] = useState('');
  const extLoadingRef = useRef(false);
  const loadExtPanel = useCallback(() => {
    if (ExtPanelComp || extLoadingRef.current) return;
    extLoadingRef.current = true;
    setExtLoadErr('');
    void import('../ExtPanel')
      .then((mod) => {
        extLoadingRef.current = false;
        cachedExtPanel = mod.default;
        setExtPanelComp(() => mod.default);
      })
      .catch((err) => {
        extLoadingRef.current = false;
        setExtLoadErr(err instanceof Error ? err.message : String(err || 'load_failed'));
      });
  }, [ExtPanelComp]);
  useEffect(() => {
    if (hasExt && !ExtPanelComp) loadExtPanel();
  }, [hasExt, ExtPanelComp, loadExtPanel]);
  return { ExtPanelComp, extLoadErr, loadExtPanel };
}

function PluginOptionsHeader({
  extDisplayName,
  optForm,
  optTab,
  optTabs,
  isPro,
  onSelectTab,
  onClose,
}: {
  extDisplayName: string;
  optForm: S.ScriptOptsForm;
  optTab: S.PluginOptTab;
  optTabs: Array<{ id: S.PluginOptTab; label: string }>;
  isPro: boolean;
  onSelectTab: (tab: S.PluginOptTab) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const optTabIds = optTabs.map((item) => item.id);
  return (
    <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
      <div>
        <h3 style={{ margin: 0 }}>{t('store.optTitle', { id: extDisplayName })}</h3>
        {isPro && optTab !== 'ext' && (
          <div class="small muted">
            {t('store.optSub', {
              name: optForm.scriptOptsName,
              sec: optForm.hasSecrets ? t('store.optSubSec') : '',
            })}
          </div>
        )}
      </div>
      <div class="row" style={{ flexWrap: 'wrap', gap: '6px' }}>
        {optTabs.length > 1 && (
          <div class="seg-group" role="tablist">
            {optTabs.map((tabItem) => (
              <button
                key={tabItem.id}
                type="button"
                role="tab"
                aria-selected={optTab === tabItem.id ? 'true' : 'false'}
                class={`seg-btn ${optTab === tabItem.id ? 'active' : ''}`}
                onClick={() => onSelectTab(tabItem.id)}
                onKeyDown={(e) =>
                  T.handleTabListKeyDown(e, optTabIds, optTab, (id) => onSelectTab(id as S.PluginOptTab))
                }
              >
                {tabItem.label}
              </button>
            ))}
          </div>
        )}
        <button type="button" onClick={onClose}>
          {t('common.close')}
        </button>
      </div>
    </div>
  );
}

function ExtTabPanelBody({
  ExtPanelComp,
  extLoadErr,
  activeExtDecl,
  liveExt,
  useLiveMode,
  hasLiveExt,
  hasRunningWindows,
  lastExtEvent,
  hasScriptOptsTab,
  hasKbTab,
  onSwitchToLive,
  onSetTab,
  onRetryLoad,
}: {
  ExtPanelComp: ExtPanelModule['default'] | null;
  extLoadErr: string;
  activeExtDecl: T.ExtensionDecl;
  liveExt: { instanceId: string; ext: T.ExtensionDecl } | null;
  useLiveMode: boolean;
  hasLiveExt: boolean;
  hasRunningWindows: boolean;
  lastExtEvent?: ExtEventSignal | null;
  hasScriptOptsTab: boolean;
  hasKbTab: boolean;
  onSwitchToLive: () => void;
  onSetTab: (tab: S.PluginOptTab) => void;
  onRetryLoad: () => void;
}) {
  const { t } = useI18n();
  if (ExtPanelComp) {
    return (
      <ExtPanelComp
        instanceId={useLiveMode && liveExt ? liveExt.instanceId : 'offline'}
        ext={activeExtDecl}
        mode={useLiveMode && liveExt ? 'live' : 'offline'}
        embedded
        liveAvailable={hasLiveExt}
        hasRunningWindows={hasRunningWindows}
        extEvent={lastExtEvent}
        onSwitchToLive={onSwitchToLive}
        onOpenBridgeSettings={
          hasScriptOptsTab ? () => onSetTab('settings') : hasKbTab ? () => onSetTab('shortcuts') : undefined
        }
      />
    );
  }
  if (extLoadErr) {
    return (
      <div class="banner err row between small" role="alert" style={{ flexWrap: 'wrap', gap: '8px' }}>
        <span>{t('admin.panelLoadErr', { msg: extLoadErr })}</span>
        <button type="button" onClick={onRetryLoad}>
          {t('common.retry')}
        </button>
      </div>
    );
  }
  return (
    <div class="small muted" role="status" aria-live="polite">
      {t('admin.loadingExt')}
    </div>
  );
}

function usePluginOptionsLifecycle(opts: {
  session: S.PluginOptSession;
  instances: T.PublicInstance[];
  activeInstance: T.PublicInstance | null;
  hasExt: boolean;
  hasLiveExt: boolean;
  hasScriptOptsTab: boolean;
  extMode: 'live' | 'offline';
  optEditorRef: { current: HTMLDivElement | null };
  hydrateKb: (res: S.KeybindingsResponse | null) => void;
  setOptState: (next: OptEditorState) => void;
  setExtMode: (mode: 'live' | 'offline') => void;
  setRecordingCmd: (cmd: string | null) => void;
  onSessionChange: (next: S.PluginOptSession | null) => void;
}) {
  const {
    session,
    instances,
    activeInstance,
    hasExt,
    hasLiveExt,
    hasScriptOptsTab,
    extMode,
    optEditorRef,
    hydrateKb,
    setOptState,
    setExtMode,
    setRecordingCmd,
    onSessionChange,
  } = opts;
  const { form: optForm, kb: kbData, tab: optTab, openSeq } = session;
  const hydratedSeqRef = useRef(openSeq);
  const openSnapRef = useRef({ optForm, kbData, instances, activeInstance });
  openSnapRef.current = { optForm, kbData, instances, activeInstance };

  useEffect(() => {
    if (hydratedSeqRef.current !== openSeq) {
      hydratedSeqRef.current = openSeq;
      const snap = openSnapRef.current;
      setOptState(makeOptState(snap.optForm));
      hydrateKb(snap.kbData);
      setExtMode(
        S.findLiveExtension(snap.optForm.packageId, snap.instances, snap.activeInstance) ? 'live' : 'offline',
      );
    }
    if (openSeq === 0 || lastScrolledOpenSeq === openSeq) return;
    lastScrolledOpenSeq = openSeq;
    const raf = window.requestAnimationFrame(() => {
      optEditorRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' });
      optEditorRef.current?.focus({ preventScroll: true });
    });
    return () => window.cancelAnimationFrame(raf);
  }, [openSeq, hydrateKb, optEditorRef, setOptState, setExtMode]);

  const tabScope = `${optForm.packageId}:${optTab}`;
  const lastTabScopeRef = useRef(tabScope);
  useEffect(() => {
    if (lastTabScopeRef.current !== tabScope) {
      lastTabScopeRef.current = tabScope;
      setRecordingCmd(null);
    }
  }, [tabScope, setRecordingCmd]);

  useEffect(() => {
    if (extMode === 'live' && hasExt && !hasLiveExt) setExtMode('offline');
  }, [extMode, hasExt, hasLiveExt, setExtMode]);

  useEffect(() => {
    if (optTab === 'settings' && hasExt && !hasScriptOptsTab) onSessionChange({ ...session, tab: 'ext' });
  }, [optTab, hasExt, hasScriptOptsTab, session, onSessionChange]);
}

async function savePluginKeybindings(opts: {
  session: S.PluginOptSession;
  kbData: S.KeybindingsResponse | null;
  kbDraft: KbDraftMap;
  dryRun: boolean;
  resetAll: boolean;
  t: (key: MessageKey, vars?: TemplateVars) => string;
  onBusyChange: (busy: boolean) => void;
  onSetMessages: (err: string, ok: string) => void;
  onSessionChange: (next: S.PluginOptSession) => void;
  hydrateKb: (res: S.KeybindingsResponse | null) => void;
  setKbPreviewDiff: (diff: string | null) => void;
}) {
  if (!opts.kbData) return;
  opts.onBusyChange(true);
  opts.onSetMessages('', '');
  try {
    const res = await postPluginKeybindings(opts.kbData, opts.kbDraft, opts.dryRun, opts.resetAll);
    if (opts.dryRun) opts.setKbPreviewDiff(res.inputConfDiff || '');
    else {
      opts.onSessionChange({ ...opts.session, kb: res });
      opts.hydrateKb(res);
      opts.onSetMessages('', opts.t('store.kbSaved'));
    }
  } catch (e) {
    opts.onSetMessages((e as Error).message || opts.t('store.optSaveErr'), '');
  } finally {
    opts.onBusyChange(false);
  }
}

async function savePluginScriptOpts(opts: {
  session: S.PluginOptSession;
  tapId: string;
  optState: OptEditorState;
  isPro: boolean;
  overrideRev?: T.FileRevision;
  t: (key: MessageKey, vars?: TemplateVars) => string;
  onBusyChange: (busy: boolean) => void;
  onSetMessages: (err: string, ok: string) => void;
  onSessionChange: (next: S.PluginOptSession) => void;
  setOptState: (next: OptEditorState | ((prev: OptEditorState) => OptEditorState)) => void;
}) {
  opts.onBusyChange(true);
  opts.onSetMessages('', '');
  try {
    const res = await postPluginScriptOpts({
      optForm: opts.session.form,
      tapId: opts.tapId,
      optDraft: opts.optState.draft,
      optSavedDraft: opts.optState.saved,
      optClearSecrets: opts.optState.clearSecrets,
      isPro: opts.isPro,
      overrideRev: opts.overrideRev,
    });
    if (res.conflict) opts.setOptState((s) => ({ ...s, conflict: res.conflict || null }));
    else if (res.next) {
      opts.onSessionChange({ ...opts.session, form: res.next });
      opts.setOptState(makeOptState(res.next));
      opts.onSetMessages('', res.okMsg || '');
    } else if (res.noChanges) opts.onSetMessages('', res.okMsg || '');
  } catch (e) {
    opts.onSetMessages((e as Error).message || opts.t('store.optSaveErr'), '');
  } finally {
    opts.onBusyChange(false);
  }
}

export function PluginOptionsModal(p: PluginOptionsModalProps) {
  const { locale, t } = useI18n();
  const { isPro } = useUiMode();
  const { session, onSessionChange } = p;
  const { form: optForm, kb: kbData, tab: optTab } = session;
  const hasExt = Boolean(p.lockedPkg?.extension);
  const { ExtPanelComp, extLoadErr, loadExtPanel } = useExtPanelLoader(hasExt);
  const [extMode, setExtMode] = useState<'live' | 'offline'>(() =>
    S.findLiveExtension(optForm.packageId, p.instances, p.activeInstance) ? 'live' : 'offline',
  );
  const [optState, setOptState] = useState<OptEditorState>(() => makeOptState(optForm));
  const [kbDraft, setKbDraft] = useState<KbDraftMap>(() => S.buildKbDraft(kbData));
  const [recordingCmd, setRecordingCmd] = useState<string | null>(null);
  const [kbPreviewDiff, setKbPreviewDiff] = useState<string | null>(null);
  const optEditorRef = useRef<HTMLDivElement | null>(null);

  const liveExt = hasExt ? S.findLiveExtension(optForm.packageId, p.instances, p.activeInstance) : null;
  const hasLiveExt = Boolean(liveExt);
  const extDisplayName = S.pickLockedName(
    p.lockedPkg,
    p.pkgById[optForm.packageId],
    optForm.packageId,
    locale,
  );
  const hasScriptOptsTab =
    (optForm.fields || []).length > 0 &&
    (!hasExt || isPro || !S.isSameExtensionConf(p.lockedPkg, optForm.scriptOptsName));
  const hasKbTab = Boolean(kbData && (kbData.bindings || []).length > 0);
  const useLiveMode = Boolean(liveExt && extMode === 'live');
  const activeExtDecl =
    (useLiveMode ? liveExt?.ext : null) ||
    S.buildOfflineExtensionDecl(p.lockedPkg, optForm.packageId, extDisplayName);

  const hydrateKb = useCallback((res: S.KeybindingsResponse | null) => {
    setKbDraft(S.buildKbDraft(res));
    setRecordingCmd(null);
    setKbPreviewDiff(null);
  }, []);

  usePluginOptionsLifecycle({
    session,
    instances: p.instances,
    activeInstance: p.activeInstance,
    hasExt,
    hasLiveExt,
    hasScriptOptsTab,
    extMode,
    optEditorRef,
    hydrateKb,
    setOptState,
    setExtMode,
    setRecordingCmd,
    onSessionChange,
  });

  useKeyRecorder(
    recordingCmd,
    (cmd, key) => {
      setKbDraft((prev) => ({ ...prev, [cmd]: { key, disabled: false } }));
      setKbPreviewDiff(null);
      setRecordingCmd(null);
    },
    () => setRecordingCmd(null),
  );

  const optTabs: Array<{ id: S.PluginOptTab; label: string }> = [
    ...(hasExt ? [{ id: 'ext' as const, label: t('store.tabDetailedSettings') }] : []),
    ...(hasScriptOptsTab
      ? [
          {
            id: 'settings' as const,
            label: hasExt ? t('store.tabBridgeAndShortcuts') : t('store.tabSettings'),
          },
        ]
      : []),
    ...(hasKbTab && kbData
      ? [{ id: 'shortcuts' as const, label: t('store.tabShortcuts', { count: kbData.bindings.length }) }]
      : []),
  ];
  const setTab = (tab: S.PluginOptTab) => onSessionChange({ ...session, tab });

  return (
    <div ref={optEditorRef} tabIndex={-1} class="card stack" style={{ outline: 'none' }}>
      <PluginOptionsHeader
        extDisplayName={extDisplayName}
        optForm={optForm}
        optTab={optTab}
        optTabs={optTabs}
        isPro={isPro}
        onSelectTab={setTab}
        onClose={() => onSessionChange(null)}
      />

      {optTab === 'ext' && activeExtDecl && (
        <ExtTabPanelBody
          ExtPanelComp={ExtPanelComp}
          extLoadErr={extLoadErr}
          activeExtDecl={activeExtDecl}
          liveExt={liveExt}
          useLiveMode={useLiveMode}
          hasLiveExt={hasLiveExt}
          hasRunningWindows={p.instances.length > 0}
          lastExtEvent={p.lastExtEvent}
          hasScriptOptsTab={hasScriptOptsTab}
          hasKbTab={hasKbTab}
          onSwitchToLive={() => setExtMode('live')}
          onSetTab={setTab}
          onRetryLoad={loadExtPanel}
        />
      )}

      {optTab === 'settings' && (
        <ScriptOptsTab
          form={optForm}
          state={optState}
          occupied={kbData?.occupied}
          busy={p.busy}
          onDraft={(k, val) => setOptState((s) => ({ ...s, draft: { ...s.draft, [k]: val } }))}
          onClearSecret={(k, next) =>
            setOptState((s) => ({
              ...s,
              clearSecrets: { ...s.clearSecrets, [k]: next },
              draft: next ? { ...s.draft, [k]: '' } : s.draft,
            }))
          }
          onRawAdd={(k, val) => {
            setOptState((s) => ({ ...s, draft: { ...s.draft, [k]: val } }));
            if (!optForm.fields.some((f) => f.key === k)) {
              onSessionChange({
                ...session,
                form: {
                  ...optForm,
                  fields: [
                    ...optForm.fields,
                    { key: k, label: k, type: 'string', value: val, source: 'raw-kv' },
                  ],
                },
              });
            }
          }}
          onReload={() => p.onReload(optForm.packageId, 'settings')}
          onSave={(overrideRev) =>
            void savePluginScriptOpts({
              session,
              tapId: p.tapId,
              optState,
              isPro,
              overrideRev,
              t,
              onBusyChange: p.onBusyChange,
              onSetMessages: p.onSetMessages,
              onSessionChange,
              setOptState,
            })
          }
        />
      )}

      {optTab === 'shortcuts' && kbData && (
        <ShortcutsTab
          kb={kbData}
          draft={kbDraft}
          recordingCmd={recordingCmd}
          previewDiff={kbPreviewDiff}
          pkgById={p.pkgById}
          busy={p.busy}
          onSet={(cmd, next) => {
            setKbDraft((prev) => ({ ...prev, [cmd]: next }));
            setKbPreviewDiff(null);
          }}
          onRecord={setRecordingCmd}
          onSubmit={(dryRun, resetAll = false) =>
            void savePluginKeybindings({
              session,
              kbData,
              kbDraft,
              dryRun,
              resetAll,
              t,
              onBusyChange: p.onBusyChange,
              onSetMessages: p.onSetMessages,
              onSessionChange,
              hydrateKb,
              setKbPreviewDiff,
            })
          }
        />
      )}
    </div>
  );
}
