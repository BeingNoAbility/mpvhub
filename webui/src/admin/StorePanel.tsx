import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { useI18n } from '../i18n';
import type { PublicInstance } from '../shared/types';
import { adminGet, adminPost } from './api';
import type { ExtEventSignal } from './ExtPanel';
import { PluginOptionsModal } from './store/PluginOptionsModal';
import { StoreCatalogTab } from './store/StoreCatalogTab';
import { type PendingPlanState, type PlanResponse, StoreChangePlanModal } from './store/StoreChangePlanModal';
import { StoreHeaderCard, type StoreIndexResponse } from './store/StoreHeaderCard';
import { fetchPluginOptSession, StoreInstalledTab } from './store/StoreInstalledTab';
import { type RecipeSpec, StoreRecipesTab } from './store/StoreRecipesTab';
import { StoreTapsTab } from './store/StoreTapsTab';
import * as S from './store/storeHelpers';
import { useUiMode } from './uiMode';

export { hasConfigurableOptions, type StoreProgress } from './store/storeHelpers';

export interface StorePanelProps {
  storeProgress?: S.StoreProgress | null;
  storeVersion?: number;
  mpvVersion?: string;
  instances?: PublicInstance[];
  activeInstance?: PublicInstance | null;
  lastExtEvent?: ExtEventSignal | null;
  initialConfigPkg?: { pkgId: string; tab?: S.PluginOptTab; seq: number } | null;
  onClearInitialConfigPkg?: () => void;
  onOpenSettings?: () => void;
  onApplyOptions?: (opts: Record<string, string>, reason: string) => void;
}

function StoreTabContent(p: {
  effectiveSubTab: S.StoreSubTab;
  isPro: boolean;
  data: StoreIndexResponse | null;
  tapId: string;
  packages: S.PackageManifest[];
  rawRecipes: RecipeSpec[];
  lockedMap: Record<string, S.LockedPackage>;
  installedList: S.LockedPackage[];
  pkgById: Record<string, S.PackageManifest>;
  env: S.StoreEnv;
  category: string;
  query: string;
  loading: boolean;
  busy: boolean;
  errMsg: string;
  shaderActiveMap: Record<string, string>;
  optSession: S.PluginOptSession | null;
  pendingPlan: PendingPlanState | null;
  instances: PublicInstance[];
  activeInstance: PublicInstance | null;
  lastExtEvent?: ExtEventSignal | null;
  storeProgress?: S.StoreProgress | null;
  onCategoryChange: (c: string) => void;
  onQueryChange: (q: string) => void;
  onBusyChange: (b: boolean) => void;
  onErr: (msg: string) => void;
  onOk: (msg: string) => void;
  onSetMessages: (err: string, ok: string) => void;
  onShaderActiveMapChange: (m: Record<string, string>) => void;
  onSessionChange: (next: S.PluginOptSession | null) => void;
  onConfigure: (pkgId: string, tab?: S.PluginOptTab) => void;
  onTogglePackage: (pkgId: string, enabled: boolean, displayLabel?: string) => void;
  onRequestPlan: (req: S.StorePlanRequest, title: string) => void;
  onApplyOptions?: (opts: Record<string, string>, reason: string) => void;
  onSwitchTap: (id: string) => void;
  onReloadIndex: (nextTap: string) => Promise<void>;
  onClosePlan: () => void;
  onConfirmPlan: () => void;
}) {
  return (
    <>
      {p.effectiveSubTab === 'catalog' && (
        <StoreCatalogTab
          packages={p.packages}
          lockedMap={p.lockedMap}
          env={p.env}
          mpvVersion={p.env.mpvVersion}
          category={p.category}
          query={p.query}
          loading={p.loading}
          busy={p.busy}
          onCategoryChange={p.onCategoryChange}
          onQueryChange={p.onQueryChange}
          onConfigure={p.onConfigure}
          onRequestPlan={p.onRequestPlan}
        />
      )}

      {p.effectiveSubTab === 'recipes' && (
        <StoreRecipesTab
          rawRecipes={p.rawRecipes}
          pkgById={p.pkgById}
          env={p.env}
          busy={p.busy}
          onBusyChange={p.onBusyChange}
          onError={p.onErr}
          onRequestPlan={p.onRequestPlan}
          onApplyOptions={p.onApplyOptions}
        />
      )}

      {p.effectiveSubTab === 'installed' && (
        <div class="stack" role="tabpanel">
          <StoreInstalledTab
            installedList={p.installedList}
            pkgById={p.pkgById}
            env={p.env}
            shaderActiveMap={p.shaderActiveMap}
            busy={p.busy}
            onBusyChange={p.onBusyChange}
            onSetMessages={p.onSetMessages}
            onShaderActiveMapChange={p.onShaderActiveMapChange}
            onConfigure={p.onConfigure}
            onTogglePackage={p.onTogglePackage}
            onRequestPlan={p.onRequestPlan}
          />
          {p.optSession && (
            <PluginOptionsModal
              session={p.optSession}
              lockedPkg={p.lockedMap[p.optSession.form.packageId]}
              pkgById={p.pkgById}
              tapId={p.tapId}
              instances={p.instances}
              activeInstance={p.activeInstance}
              lastExtEvent={p.lastExtEvent}
              busy={p.busy}
              onSessionChange={p.onSessionChange}
              onReload={p.onConfigure}
              onBusyChange={p.onBusyChange}
              onSetMessages={p.onSetMessages}
            />
          )}
        </div>
      )}

      {p.isPro && p.effectiveSubTab === 'taps' && (
        <StoreTapsTab
          taps={p.data?.taps || []}
          tapId={p.tapId}
          busy={p.busy}
          onBusyChange={p.onBusyChange}
          onError={p.onErr}
          onOk={p.onOk}
          onSwitchTap={p.onSwitchTap}
          onReloadIndex={p.onReloadIndex}
        />
      )}

      {p.pendingPlan && (
        <StoreChangePlanModal
          pendingPlan={p.pendingPlan}
          pkgById={p.pkgById}
          busy={p.busy}
          errMsg={p.errMsg}
          storeProgress={p.storeProgress}
          onClose={p.onClosePlan}
          onConfirm={p.onConfirmPlan}
        />
      )}
    </>
  );
}

function computeUpgradeableIds(
  data: StoreIndexResponse | null,
  installedList: S.LockedPackage[],
  pkgById: Record<string, S.PackageManifest>,
  mpvVersion?: string,
): string[] {
  if (!data || data.previewOnly) return [];
  return installedList
    .filter((lp) => {
      const pkgMeta = pkgById[lp.id];
      return (
        lp.status === 'enabled' &&
        (!lp.sourceId || !data.tap?.id || lp.sourceId === data.tap.id) &&
        Boolean(
          pkgMeta &&
            S.isNewerSemVer(pkgMeta.version, lp.version) &&
            S.hasInstallableArtifact(pkgMeta, data.os, data.arch) &&
            !S.isMpvTooOldForPackage(pkgMeta, mpvVersion),
        )
      );
    })
    .map((lp) => lp.id);
}

async function runStorePlanRequest(opts: {
  tapId: string;
  req: S.StorePlanRequest;
  title: string;
  planErrFallback: string;
  setBusy: (b: boolean) => void;
  setMessages: (err: string, ok: string) => void;
  setPendingPlan: (p: PendingPlanState) => void;
  setErrMsg: (msg: string) => void;
}) {
  opts.setBusy(true);
  opts.setMessages('', '');
  try {
    opts.setPendingPlan({
      req: { tapId: opts.tapId, ...opts.req },
      resp: await adminPost<PlanResponse>('/api/admin/store/plan', { tapId: opts.tapId, ...opts.req }),
      title: opts.title,
    });
  } catch (e) {
    opts.setErrMsg((e as Error).message || opts.planErrFallback);
  } finally {
    opts.setBusy(false);
  }
}

async function runStoreApplyConfirm(opts: {
  tapId: string;
  pendingPlan: PendingPlanState | null;
  applyDoneMsg: string;
  applyErrFallback: string;
  setBusy: (b: boolean) => void;
  setMessages: (err: string, ok: string) => void;
  setPendingPlan: (p: PendingPlanState | null) => void;
  setOkMsg: (msg: string) => void;
  setErrMsg: (msg: string) => void;
  loadIndex: (tap: string) => Promise<void>;
}) {
  if (!opts.pendingPlan) return;
  opts.setBusy(true);
  opts.setMessages('', '');
  try {
    await adminPost('/api/admin/store/apply', opts.pendingPlan.req);
    opts.setOkMsg(opts.applyDoneMsg);
    opts.setPendingPlan(null);
    await opts.loadIndex(opts.tapId);
  } catch (e) {
    opts.setErrMsg((e as Error).message || opts.applyErrFallback);
  } finally {
    opts.setBusy(false);
  }
}

function useStorePanelData(opts: {
  tapId: string;
  storeVersion?: number;
  isPro: boolean;
  initialConfigPkg?: { pkgId: string; tab?: S.PluginOptTab; seq: number } | null;
  onClearInitialConfigPkg?: () => void;
  tRef: { current: (key: 'store.loadErr' | 'store.optLoadErr') => string };
  setTapId: (id: string) => void;
  setSubTab: (tab: S.StoreSubTab) => void;
  setBusy: (b: boolean) => void;
  setErrMsg: (msg: string) => void;
}) {
  const {
    tapId,
    storeVersion,
    isPro,
    initialConfigPkg,
    onClearInitialConfigPkg,
    tRef,
    setTapId,
    setSubTab,
    setBusy,
    setErrMsg,
  } = opts;
  const [data, setData] = useState<StoreIndexResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [optSession, setOptSession] = useState<S.PluginOptSession | null>(null);
  const [shaderActiveMap, setShaderActiveMap] = useState<Record<string, string>>({});

  const optSeqRef = useRef(0);
  optSeqRef.current = optSession?.openSeq || 0;
  const lockedMap = data?.lockfile?.packages || {};
  const lockedMapRef = useRef(lockedMap);
  lockedMapRef.current = lockedMap;

  const loadIndex = useCallback(
    async (targetTap: string, forceRefresh = false) => {
      setLoading(true);
      setErrMsg('');
      try {
        const qs = `tap=${encodeURIComponent(targetTap)}${forceRefresh ? '&refresh=1' : ''}`;
        const res = await adminGet<StoreIndexResponse>(`/api/admin/store/index?${qs}`);
        setData(res);
        setShaderActiveMap(res.shaderPresets || {});
        if (res.tap?.id && res.tap.id !== targetTap) setTapId(res.tap.id);
      } catch (e) {
        setErrMsg((e as Error).message || tRef.current('store.loadErr'));
      } finally {
        setLoading(false);
      }
    },
    [setErrMsg, setTapId, tRef],
  );

  useEffect(() => {
    S.writeStoredTapId(tapId);
  }, [tapId]);
  useEffect(() => {
    void storeVersion;
    void loadIndex(tapId);
  }, [tapId, storeVersion, loadIndex]);

  const openScriptOpts = useCallback(
    async (pkgId: string, preferredTab?: S.PluginOptTab) => {
      setBusy(true);
      setErrMsg('');
      try {
        const nextSeq = optSeqRef.current + 1;
        const res = await fetchPluginOptSession(
          pkgId,
          tapId,
          lockedMapRef.current[pkgId],
          isPro,
          preferredTab,
          nextSeq,
          tRef.current('store.optLoadErr'),
        );
        if (!res.session) {
          setErrMsg(res.error || tRef.current('store.optLoadErr'));
          return;
        }
        setOptSession(res.session);
        setSubTab('installed');
      } catch (e) {
        setErrMsg((e as Error).message || tRef.current('store.optLoadErr'));
      } finally {
        setBusy(false);
      }
    },
    [tapId, isPro, setBusy, setErrMsg, setSubTab, tRef],
  );

  useEffect(() => {
    if (!initialConfigPkg || loading || !data) return;
    void openScriptOpts(initialConfigPkg.pkgId, initialConfigPkg.tab);
    onClearInitialConfigPkg?.();
  }, [initialConfigPkg, loading, data, openScriptOpts, onClearInitialConfigPkg]);

  return {
    data,
    loading,
    lockedMap,
    optSession,
    setOptSession,
    shaderActiveMap,
    setShaderActiveMap,
    loadIndex,
    openScriptOpts,
  };
}

export function StorePanel(p: StorePanelProps) {
  const {
    instances = [],
    activeInstance = null,
    initialConfigPkg,
    onClearInitialConfigPkg,
    storeVersion,
  } = p;
  const { locale, t } = useI18n();
  const { isSimple, isPro } = useUiMode();
  const [subTab, setSubTab] = useState<S.StoreSubTab>('catalog');
  const [tapId, setTapId] = useState<string>(S.readStoredTapId);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [okMsg, setOkMsg] = useState('');
  const [category, setCategory] = useState<string>('all');
  const [query, setQuery] = useState('');
  const [pendingPlan, setPendingPlan] = useState<PendingPlanState | null>(null);

  const tRef = useRef(t);
  tRef.current = t;

  const {
    data,
    loading,
    lockedMap,
    optSession,
    setOptSession,
    shaderActiveMap,
    setShaderActiveMap,
    loadIndex,
    openScriptOpts,
  } = useStorePanelData({
    tapId,
    storeVersion,
    isPro,
    initialConfigPkg,
    onClearInitialConfigPkg,
    tRef,
    setTapId,
    setSubTab,
    setBusy,
    setErrMsg,
  });

  const packages = data?.index?.packages || [];
  const rawRecipes = data?.index?.recipes || [];
  const installedList = useMemo(
    () => Object.values(lockedMap).sort((a, b) => a.id.localeCompare(b.id)),
    [lockedMap],
  );
  const pkgById = useMemo(() => Object.fromEntries(packages.map((pkg) => [pkg.id, pkg])), [packages]);
  const detectedMpvVersion = p.mpvVersion || data?.mpvVersion || undefined;
  const upgradeableIds = useMemo(
    () => computeUpgradeableIds(data, installedList, pkgById, detectedMpvVersion),
    [data, installedList, pkgById, detectedMpvVersion],
  );

  const effectiveSubTab: S.StoreSubTab = isSimple && subTab === 'taps' ? 'catalog' : subTab;
  const env: S.StoreEnv = {
    activeTapId: data?.tap?.id,
    previewOnly: data?.previewOnly,
    expired: data?.expired,
    os: data?.os,
    arch: data?.arch,
    mpvVersion: detectedMpvVersion,
  };
  const setMessages = (err: string, ok: string) => {
    setErrMsg(err);
    setOkMsg(ok);
  };

  const requestPlan = (req: S.StorePlanRequest, title: string) =>
    void runStorePlanRequest({
      tapId,
      req,
      title,
      planErrFallback: t('store.planErr'),
      setBusy,
      setMessages,
      setPendingPlan,
      setErrMsg,
    });

  const confirmApply = () =>
    void runStoreApplyConfirm({
      tapId,
      pendingPlan,
      applyDoneMsg: pendingPlan ? t('store.applyDone', { title: pendingPlan.title }) : '',
      applyErrFallback: t('store.applyErr'),
      setBusy,
      setMessages,
      setPendingPlan,
      setOkMsg,
      setErrMsg,
      loadIndex,
    });

  const togglePackage = (pkgId: string, enabled: boolean, displayLabel?: string) => {
    const pkgMeta = !isPro ? pkgById[pkgId] : undefined;
    const label = displayLabel || (pkgMeta ? S.pickPkgText(pkgMeta, locale).name : pkgId);
    void requestPlan({ togglePackageId: pkgId, toggleEnabled: enabled }, label);
  };
  const onPlan = (req: S.StorePlanRequest, title: string) => void requestPlan(req, title);
  const onConfig = (pkgId: string, tab?: S.PluginOptTab) => void openScriptOpts(pkgId, tab);

  return (
    <div class="stack">
      <StoreHeaderCard
        data={data}
        tapId={tapId}
        subTab={effectiveSubTab}
        loading={loading}
        busy={busy}
        errMsg={errMsg}
        okMsg={okMsg}
        counts={{
          packages: packages.length,
          recipes: rawRecipes.length,
          installed: installedList.length,
          upgradeable: upgradeableIds.length,
        }}
        onSelectTap={setTapId}
        onRefresh={() => void loadIndex(tapId, true)}
        onUpgradeAll={() =>
          onPlan({ upgradeAll: true }, t('store.upgradeAllTarget', { count: upgradeableIds.length }))
        }
        onOpenSettings={p.onOpenSettings}
        onSelectSubTab={setSubTab}
      />
      <StoreTabContent
        effectiveSubTab={effectiveSubTab}
        isPro={isPro}
        data={data}
        tapId={tapId}
        packages={packages}
        rawRecipes={rawRecipes}
        lockedMap={lockedMap}
        installedList={installedList}
        pkgById={pkgById}
        env={env}
        category={category}
        query={query}
        loading={loading}
        busy={busy}
        errMsg={errMsg}
        shaderActiveMap={shaderActiveMap}
        optSession={optSession}
        pendingPlan={pendingPlan}
        instances={instances}
        activeInstance={activeInstance}
        lastExtEvent={p.lastExtEvent}
        storeProgress={p.storeProgress}
        onCategoryChange={setCategory}
        onQueryChange={setQuery}
        onBusyChange={setBusy}
        onErr={setErrMsg}
        onOk={setOkMsg}
        onSetMessages={setMessages}
        onShaderActiveMapChange={setShaderActiveMap}
        onSessionChange={setOptSession}
        onConfigure={onConfig}
        onTogglePackage={togglePackage}
        onRequestPlan={onPlan}
        onApplyOptions={p.onApplyOptions}
        onSwitchTap={setTapId}
        onReloadIndex={(nextTap) => loadIndex(nextTap)}
        onClosePlan={() => {
          setPendingPlan(null);
          setErrMsg('');
        }}
        onConfirmPlan={() => void confirmApply()}
      />
    </div>
  );
}

export default StorePanel;
