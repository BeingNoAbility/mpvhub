import { useEffect, useMemo, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import { pickLocalizedField, translate, useI18n } from '../i18n';
import { useUiMode } from './uiMode';
import { CategoryIcon, IconShield } from '../shared/Icons';
import { ToggleSwitch } from '../shared/Controls';
import {
  normalizeOptionChoice,
  type CASConflictPayload,
  type FileRevision,
  type OptionChoice,
  type SecretFieldState,
} from '../shared/types';

const CATEGORY_ORDER: Record<string, number> = {
  ui: 0,
  extension: 1,
  script: 2,
  shader: 3,
  font: 4,
};

function recipeMoodClass(id: string): string {
  if (id.includes('anime')) return 'mood-anime';
  if (id.includes('cinema') || id.includes('hdr')) return 'mood-cinema';
  if (id.includes('laptop') || id.includes('eco')) return 'mood-laptop';
  if (id.includes('minimal') || id.includes('modern')) return 'mood-minimal';
  if (id.includes('language')) return 'mood-language';
  if (id.includes('bedtime') || id.includes('cozy')) return 'mood-bedtime';
  return 'mood-essentials';
}

interface TrustedKey {
  keyId: string;
  publicKeyHex: string;
  notAfter?: number;
  revoked?: boolean;
}

interface TapConfig {
  id: string;
  name: string;
  indexUrl: string;
  mirrors?: string[];
  publicKeys?: TrustedKey[];
  allowUnsigned?: boolean;
  official?: boolean;
}

interface PackageL10n {
  name?: string;
  summary?: string;
}

interface RecipeL10n {
  name?: string;
  description?: string;
}

interface OptionL10n {
  label?: string;
  description?: string;
}

interface ExtensionSpec {
  protocol: string;
  configFile?: string;
  configMode?: string;
}

interface ShaderEntry {
  path: string;
  stage: string;
  order?: number;
}

interface ArtifactSpec {
  os?: string;
  arch?: string;
  url?: string;
  sha256?: string;
}

interface PackageManifest {
  schemaVersion?: number;
  id: string;
  namespace: string;
  slug: string;
  name: string;
  summary: string;
  l10n?: Record<string, PackageL10n>;
  category: 'ui' | 'script' | 'shader' | 'extension' | 'font';
  version: string;
  homepage?: string;
  license?: string;
  minMpvVersion?: string;
  minMpvhubVersion?: string;
  provides?: string[];
  requires?: string[];
  recommends?: string[];
  shaders?: ShaderEntry[];
  scriptOptsName?: string;
  riskBadges?: string[];
  extension?: ExtensionSpec;
  artifacts?: ArtifactSpec[];
}

interface RecipeSpec {
  id: string;
  name: string;
  description: string;
  l10n?: Record<string, RecipeL10n>;
  packages: string[];
  options?: Record<string, string>;
  osOptions?: Record<string, Record<string, string>>;
}

interface OwnedFile {
  path: string;
  sha256: string;
  kind: string;
}

interface LockedPackage {
  id: string;
  version: string;
  sourceId?: string;
  status: 'enabled' | 'disabled';
  installReason: string;
  requiredBy?: string[];
  provides?: string[];
  files: OwnedFile[];
  scriptOptsName?: string;
  extension?: ExtensionSpec;
}

interface Lockfile {
  version: number;
  packages: Record<string, LockedPackage>;
}

interface StoreIndexResponse {
  tap: TapConfig;
  taps: TapConfig[];
  index: {
    serial: number;
    packages: PackageManifest[];
    recipes: RecipeSpec[];
  };
  verifiedKeyId?: string;
  unsigned?: boolean;
  expired: boolean;
  freezeWarning?: string;
  mirrorUsed?: string;
  fromCache?: boolean;
  staleCache?: boolean;
  cachedAt?: number;
  previewOnly: boolean;
  securityError?: string;
  fetchError?: string;
  stateWarning?: string;
  lockfile: Lockfile;
  os: string;
  arch: string;
  configDir: string;
}

interface ChangeAction {
  kind: 'install' | 'upgrade' | 'enable' | 'disable' | 'remove';
  packageId: string;
  version?: string;
  oldVersion?: string;
  reason: string;
  slot?: string;
  riskBadges?: string[];
  gatekeeperNotice?: string;
}

interface ChangePlan {
  actions: ChangeAction[];
  recipeId?: string;
  managedOptions?: Record<string, string>;
  warnings?: string[];
  recommendations?: string[];
  riskBadges?: string[];
  hasNativeBinary: boolean;
}

interface PlanResponse {
  plan: ChangePlan;
  expired?: boolean;
  freezeWarning?: string;
  previewOnly?: boolean;
  managedDiff?: string;
  inputConfDiff?: string;
}

interface ScriptOptField {
  key: string;
  label: string;
  description?: string;
  placeholder?: string;
  type: string; // bool | number | range | string | secret | color | select
  value: string;
  default?: string;
  source: string;
  options?: (string | OptionChoice)[];
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  secretState?: SecretFieldState;
  l10n?: Record<string, OptionL10n>;
}

interface ScriptOptsForm {
  packageId: string;
  scriptOptsName: string;
  confPath: string;
  fileRevision: FileRevision;
  hasSecrets?: boolean;
  fields: ScriptOptField[];
}

export interface StoreProgress {
  step: string;
  detail: string;
}

function hasInstallableArtifact(pkg: PackageManifest, osName?: string, archName?: string): boolean {
  const arts = pkg.artifacts || [];
  if (arts.length === 0) return false;
  return arts.some((a) => {
    const osMatch = !a.os || a.os === 'any' || !osName || a.os === osName;
    const archMatch = !a.arch || a.arch === 'any' || !archName || a.arch === archName;
    return osMatch && archMatch && Boolean(a.url && a.sha256);
  });
}

function pickPkgText(pkg: PackageManifest, locale: string): { name: string; summary: string } {
  return {
    name: pickLocalizedField(pkg.name, pkg.l10n, 'name', locale),
    summary: pickLocalizedField(pkg.summary, pkg.l10n, 'summary', locale),
  };
}

function pickRecipeText(rec: RecipeSpec, locale: string): { name: string; description: string } {
  return {
    name: pickLocalizedField(rec.name, rec.l10n, 'name', locale),
    description: pickLocalizedField(rec.description, rec.l10n, 'description', locale),
  };
}

function pickOptText(f: ScriptOptField, locale: string): { label: string; description?: string } {
  return {
    label: pickLocalizedField(f.label, f.l10n, 'label', locale),
    description: f.description ? pickLocalizedField(f.description, f.l10n, 'description', locale) : undefined,
  };
}

function isNewerSemVer(candidate: string, installed: string): boolean {
  const parse = (v: string) => {
    const [core] = v.trim().replace(/^v/, '').split('+');
    const [nums, pre] = core.split('-');
    const parts = nums.split('.').map((n) => parseInt(n, 10) || 0);
    return { maj: parts[0] || 0, min: parts[1] || 0, pat: parts[2] || 0, pre: pre || '' };
  };
  const a = parse(candidate);
  const b = parse(installed);
  if (a.maj !== b.maj) return a.maj > b.maj;
  if (a.min !== b.min) return a.min > b.min;
  if (a.pat !== b.pat) return a.pat > b.pat;
  if (a.pre === b.pre) return false;
  if (!a.pre && b.pre) return true;
  if (a.pre && !b.pre) return false;
  return a.pre > b.pre;
}

function normalizeColorHex(v: string): string {
  const s = v.trim();
  if (/^#[0-9a-fA-F]{6}$/.test(s)) return s;
  if (/^#[0-9a-fA-F]{8}$/.test(s)) return s.slice(0, 7);
  return '#ffffff';
}

function riskLabel(badge: string): { text: string; cls: string } {
  switch (badge) {
    case 'native-binary':
      return { text: translate('store.riskBinary'), cls: 'badge err' };
    case 'native-lib':
      return { text: translate('store.riskLib'), cls: 'badge warn' };
    case 'subprocess-network':
      return { text: translate('store.riskSubproc'), cls: 'badge warn' };
    default:
      return { text: translate('store.riskPure'), cls: 'badge ok' };
  }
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

function formatCacheAge(cachedAtSec?: number): string {
  if (!cachedAtSec) return '';
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - cachedAtSec);
  if (diff < 60) return translate('store.ageSec', { n: diff });
  const mins = Math.floor(diff / 60);
  if (mins < 60) return translate('store.ageMin', { n: mins });
  const hrs = Math.floor(mins / 60);
  return translate('store.ageHr', { n: hrs });
}

export default function StorePanel({
  storeProgress,
  storeVersion,
  onOpenSettings,
  onApplyOptions,
}: {
  storeProgress?: StoreProgress | null;
  storeVersion?: number;
  onOpenSettings?: () => void;
  onApplyOptions?: (opts: Record<string, string>, reason: string) => void;
}) {
  const { locale, t } = useI18n();
  const { isSimple, isPro } = useUiMode();
  const [subTab, setSubTab] = useState<'catalog' | 'recipes' | 'installed' | 'taps'>('catalog');
  const [tapId, setTapId] = useState<string>('official');
  const [data, setData] = useState<StoreIndexResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [okMsg, setOkMsg] = useState('');

  // 2KB Share code state
  const [exportedCode, setExportedCode] = useState('');
  const [exportedBytes, setExportedBytes] = useState(0);
  const [shareCopied, setShareCopied] = useState(false);
  const [importCode, setImportCode] = useState('');

  // Catalog filter
  const [category, setCategory] = useState<string>('all');
  const [query, setQuery] = useState('');

  // Atomic ChangePlan modal
  const [pendingPlan, setPendingPlan] = useState<{
    req: { tapId?: string; packages?: string[]; recipeId?: string; shareCode?: string; upgradeAll?: boolean; removePackageId?: string; togglePackageId?: string; toggleEnabled?: boolean };
    resp: PlanResponse;
    title: string;
  } | null>(null);

  // L1/L2 script-opts editor
  const [optForm, setOptForm] = useState<ScriptOptsForm | null>(null);
  const [optDraft, setOptDraft] = useState<Record<string, string>>({});
  const [optClearSecrets, setOptClearSecrets] = useState<Record<string, boolean>>({});
  const [newOptKey, setNewOptKey] = useState('');
  const [newOptVal, setNewOptVal] = useState('');
  const [optConflict, setOptConflict] = useState<{
    diskDiff: string;
    actualRevision: FileRevision;
    secretsRedacted?: boolean;
  } | null>(null);

  // Add Tap form
  const [tapForm, setTapForm] = useState({
    id: '',
    name: '',
    indexUrl: '',
    keyId: '',
    publicKeyHex: '',
    allowUnsigned: false,
  });

  const loadIndex = async (targetTap = tapId, forceRefresh = false) => {
    setLoading(true);
    setErrMsg('');
    try {
      const qs = `tap=${encodeURIComponent(targetTap)}${forceRefresh ? '&refresh=1' : ''}`;
      const res = await adminGet<StoreIndexResponse>(`/api/admin/store/index?${qs}`);
      setData(res);
    } catch (e) {
      setErrMsg((e as Error).message || t('store.loadErr'));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadIndex(tapId);
  }, [tapId, storeVersion]);

  const packages = data?.index?.packages || [];
  const recipes = data?.index?.recipes || [];
  const lockedMap = data?.lockfile?.packages || {};
  const installedList = useMemo(
    () => Object.values(lockedMap).sort((a, b) => a.id.localeCompare(b.id)),
    [lockedMap],
  );

  const pkgById = useMemo(() => {
    const m: Record<string, PackageManifest> = {};
    for (const p of packages) m[p.id] = p;
    return m;
  }, [packages]);

  const upgradeableIds = useMemo(() => {
    if (!data || data.previewOnly) return [];
    return installedList
      .filter((lp) => {
        if (lp.status !== 'enabled') return false;
        if (lp.sourceId && data.tap?.id && lp.sourceId !== data.tap.id) return false;
        const p = pkgById[lp.id];
        return Boolean(p && isNewerSemVer(p.version, lp.version) && hasInstallableArtifact(p, data.os, data.arch));
      })
      .map((lp) => lp.id);
  }, [data, installedList, pkgById]);

  const filteredPackages = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = packages.filter((p) => {
      if (category !== 'all' && p.category !== category) return false;
      if (!q) return true;
      const loc = pickPkgText(p, locale);
      const hay = `${p.id} ${p.name} ${loc.name} ${p.summary} ${loc.summary} ${(p.provides || []).join(' ')}`.toLowerCase();
      return hay.includes(q);
    });
    // Consumer-friendly neutral sort: installable now -> category (UI -> Extensions -> Scripts -> Shaders -> Fonts) -> OSC/first-party -> id
    const availRank = (p: PackageManifest) => {
      if (!data?.previewOnly && hasInstallableArtifact(p, data?.os, data?.arch)) return 0;
      if (p.artifacts && p.artifacts.length > 0) return 1;
      return 2;
    };
    const catRank = (p: PackageManifest) => CATEGORY_ORDER[p.category] ?? 5;
    const subRank = (p: PackageManifest) => {
      if ((p.provides || []).includes('slot:osc')) return 0;
      if (p.namespace === 'mpvhub') return 1;
      return 2;
    };
    return [...list].sort((a, b) => (
      availRank(a) - availRank(b)
      || catRank(a) - catRank(b)
      || subRank(a) - subRank(b)
      || a.id.localeCompare(b.id)
    ));
  }, [packages, category, query, locale, data?.previewOnly, data?.os, data?.arch]);

  const effectiveSubTab = isSimple && subTab === 'taps' ? 'catalog' : subTab;

  const requestPlan = async (
    req: { tapId?: string; packages?: string[]; recipeId?: string; shareCode?: string; upgradeAll?: boolean; removePackageId?: string; togglePackageId?: string; toggleEnabled?: boolean },
    title: string,
  ) => {
    setBusy(true);
    setErrMsg('');
    setOkMsg('');
    try {
      const resp = await adminPost<PlanResponse>('/api/admin/store/plan', { tapId, ...req });
      setPendingPlan({ req: { tapId, ...req }, resp, title });
    } catch (e) {
      setErrMsg((e as Error).message || t('store.planErr'));
    } finally {
      setBusy(false);
    }
  };

  const confirmApply = async () => {
    if (!pendingPlan) return;
    setBusy(true);
    setErrMsg('');
    setOkMsg('');
    try {
      await adminPost('/api/admin/store/apply', pendingPlan.req);
      setOkMsg(t('store.applyDone', { title: pendingPlan.title }));
      setPendingPlan(null);
      await loadIndex(tapId);
    } catch (e) {
      setErrMsg((e as Error).message || t('store.applyErr'));
    } finally {
      setBusy(false);
    }
  };

  const togglePackage = (pkgId: string, enabled: boolean) => {
    void requestPlan(
      { togglePackageId: pkgId, toggleEnabled: enabled },
      `${enabled ? t('store.actionEnable') : t('store.actionDisable')} ${pkgId}`,
    );
  };

  const hydrateOptForm = (form: ScriptOptsForm) => {
    setOptForm(form);
    const draft: Record<string, string> = {};
    for (const f of form.fields || []) {
      draft[f.key] = f.type === 'secret' ? '' : (f.value ?? f.default ?? '');
    }
    setOptDraft(draft);
    setOptClearSecrets({});
    setOptConflict(null);
  };

  const openScriptOpts = async (pkgId: string) => {
    setBusy(true);
    setErrMsg('');
    setOptConflict(null);
    try {
      const form = await adminGet<ScriptOptsForm>(
        `/api/admin/store/script-opts?packageId=${encodeURIComponent(pkgId)}&tap=${encodeURIComponent(tapId)}`,
      );
      hydrateOptForm(form);
      setSubTab('installed');
    } catch (e) {
      setErrMsg((e as Error).message || t('store.optLoadErr'));
    } finally {
      setBusy(false);
    }
  };

  const saveScriptOpts = async (overrideRev?: FileRevision) => {
    if (!optForm) return;
    setBusy(true);
    setErrMsg('');
    setOkMsg('');
    try {
      const clearList = Object.entries(optClearSecrets)
        .filter(([, on]) => on)
        .map(([k]) => k);
      const next = await adminPost<ScriptOptsForm>('/api/admin/store/script-opts', {
        packageId: optForm.packageId,
        tapId,
        scriptOptsName: optForm.scriptOptsName,
        updates: optDraft,
        clearSecrets: clearList.length > 0 ? clearList : undefined,
        expectedRevision: overrideRev || optForm.fileRevision,
      });
      hydrateOptForm(next);
      setOkMsg(t('store.optSaveOk', {
        name: next.scriptOptsName,
        sec: next.hasSecrets ? t('store.optSaveSec') : '',
      }));
    } catch (e: unknown) {
      const err = e as { status?: number; message?: string; body?: CASConflictPayload };
      if (err.status === 409 && err.body?.actualRevision) {
        setOptConflict({
          diskDiff: err.body.diskDiffFromExpected || '',
          actualRevision: err.body.actualRevision,
          secretsRedacted: err.body.secretsRedacted,
        });
      } else {
        setErrMsg(err.message || t('store.optSaveErr'));
      }
    } finally {
      setBusy(false);
    }
  };

  const addTap = async () => {
    setBusy(true);
    setErrMsg('');
    setOkMsg('');
    try {
      const publicKeys = tapForm.keyId.trim() && tapForm.publicKeyHex.trim()
        ? [{ keyId: tapForm.keyId.trim(), publicKeyHex: tapForm.publicKeyHex.trim() }]
        : [];
      await adminPost('/api/admin/store/taps', {
        action: 'add',
        tap: {
          id: tapForm.id.trim(),
          name: tapForm.name.trim() || tapForm.id.trim(),
          indexUrl: tapForm.indexUrl.trim(),
          publicKeys,
          allowUnsigned: tapForm.allowUnsigned,
        },
      });
      setOkMsg(t('store.tapAdded', { id: tapForm.id.trim() }));
      setTapForm({ id: '', name: '', indexUrl: '', keyId: '', publicKeyHex: '', allowUnsigned: false });
      await loadIndex(tapId);
    } catch (e) {
      setErrMsg((e as Error).message || t('store.tapAddErr'));
    } finally {
      setBusy(false);
    }
  };

  const removeTap = async (id: string) => {
    setBusy(true);
    setErrMsg('');
    try {
      await adminPost('/api/admin/store/taps', { action: 'remove', id });
      const nextTap = tapId === id ? 'official' : tapId;
      if (tapId === id) setTapId('official');
      await loadIndex(nextTap);
    } catch (e) {
      setErrMsg((e as Error).message || t('store.tapRemoveErr'));
    } finally {
      setBusy(false);
    }
  };

  const exportShareCode = async () => {
    setBusy(true);
    setErrMsg('');
    setShareCopied(false);
    try {
      const res = await adminGet<{ code: string; byteLen: number }>('/api/admin/store/share/export');
      setExportedCode(res.code);
      setExportedBytes(res.byteLen);
    } catch (e) {
      setErrMsg((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const copyShareCode = () => {
    if (!exportedCode) return;
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(exportedCode).then(() => {
        setShareCopied(true);
        window.setTimeout(() => setShareCopied(false), 1800);
      });
      return;
    }
    const ta = document.createElement('textarea');
    ta.value = exportedCode;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    setShareCopied(true);
    window.setTimeout(() => setShareCopied(false), 1800);
  };

  return (
    <div class="stack">
      <div class="card stack">
        <div class="row between">
          <div>
            <h2 style={{ margin: '0 0 4px' }}>{isPro ? t('store.title') : t('store.simpleTitle')}</h2>
            <div class="small muted">
              {isPro ? t('store.proSubtitle') : t('store.simpleSubtitle')}
            </div>
          </div>
          <div class="row">
            {upgradeableIds.length > 0 && (
              <button
                class="primary"
                disabled={busy || Boolean(data?.expired)}
                onClick={() => void requestPlan({ upgradeAll: true }, t('store.btnUpgradeAll', { count: upgradeableIds.length }))}
              >
                {t('store.btnUpgradeAll', { count: upgradeableIds.length })}
              </button>
            )}
            {isPro && (
              <select
                style={{ width: 'auto', minWidth: '170px' }}
                value={tapId}
                onChange={(e) => setTapId((e.target as HTMLSelectElement).value)}
              >
                {(data?.taps || [{ id: 'official', name: 'mpvhub Official Registry' }]).map((tItem) => (
                  <option key={tItem.id} value={tItem.id}>{tItem.name}</option>
                ))}
              </select>
            )}
            <button disabled={loading || busy} onClick={() => void loadIndex(tapId, true)}>{t('common.refresh')}</button>
          </div>
        </div>

        {(data?.verifiedKeyId || data?.unsigned || (data?.previewOnly && !data.securityError) || (isPro && data?.os)) && (
          <div class="row" style={{ flexWrap: 'wrap' }}>
            {data?.verifiedKeyId && (
              <span class="badge ok">
                <IconShield size={12} />
                {isPro ? `Ed25519 (${data.verifiedKeyId} · #${data.index.serial})` : t('store.verifiedSimple')}
              </span>
            )}
            {data?.fromCache && (
              <span class={data.staleCache ? 'badge warn' : 'badge'}>
                {data.staleCache
                  ? t('store.staleCacheBadge')
                  : data.cachedAt
                    ? t('store.cacheBadgeAge', { age: formatCacheAge(data.cachedAt) })
                    : t('store.cacheBadge')}
              </span>
            )}
            {!data?.fromCache && !data?.previewOnly && isPro && (
              <span class="badge">{t('store.liveBadge')}</span>
            )}
            {data?.unsigned && <span class="badge warn">{t('store.unsignedBanner')}</span>}
            {data?.previewOnly && !data.securityError && (
              <>
                <span class="badge warn">{t('store.previewBanner')}</span>
                {onOpenSettings && (
                  <button type="button" class="small" onClick={onOpenSettings}>
                    {t('store.openNetSettings')}
                  </button>
                )}
              </>
            )}
            {isPro && data?.os && <span class="badge">{data.os}/{data.arch}</span>}
          </div>
        )}

        {data?.securityError && (
          <div class="banner err">{data.securityError}</div>
        )}
        {data?.expired && data.freezeWarning && (
          <div class="banner">{data.freezeWarning}</div>
        )}
        {data?.stateWarning && (
          <div class="banner">{data.stateWarning}</div>
        )}
        {errMsg && <div class="banner err">{errMsg}</div>}
        {okMsg && <div class="banner ok">{okMsg}</div>}

        <div class="row" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px', flexWrap: 'wrap' }}>
          <div class="seg-group">
            <button type="button" class={`seg-btn ${effectiveSubTab === 'catalog' ? 'active' : ''}`} onClick={() => setSubTab('catalog')}>
              {isPro ? t('store.tabCatalog', { count: packages.length }) : t('store.simpleTabCatalog', { count: packages.length })}
            </button>
            <button type="button" class={`seg-btn ${effectiveSubTab === 'recipes' ? 'active' : ''}`} onClick={() => setSubTab('recipes')}>
              {isPro ? t('store.tabRecipes', { count: recipes.length }) : t('store.simpleTabRecipes', { count: recipes.length })}
            </button>
            <button type="button" class={`seg-btn ${effectiveSubTab === 'installed' ? 'active' : ''}`} onClick={() => setSubTab('installed')}>
              {isPro ? t('store.tabInstalled', { count: installedList.length }) : t('store.simpleTabInstalled', { count: installedList.length })}
            </button>
            {isPro && (
              <button type="button" class={`seg-btn ${effectiveSubTab === 'taps' ? 'active' : ''}`} onClick={() => setSubTab('taps')}>
                {t('store.tabTaps', { count: data?.taps?.length || 1 })}
              </button>
            )}
          </div>
        </div>
      </div>

      {/* Sub-tab 1: Catalog */}
      {effectiveSubTab === 'catalog' && (
        <div class="stack">
          <div class="card row between" style={{ flexWrap: 'wrap', gap: '8px', padding: '12px 16px' }}>
            <div class="row" style={{ flexWrap: 'wrap', gap: '6px' }}>
              {[
                ['all', t('store.catAll')],
                ['ui', t('store.catUi')],
                ['extension', isPro ? t('store.catExt') : t('store.simpleCatExt')],
                ['script', isPro ? t('store.catScript') : t('store.simpleCatScript')],
                ['shader', isPro ? t('store.catShader') : t('store.simpleCatShader')],
                ['font', t('store.catFont')],
              ].filter(([k]) => k === 'all' || packages.some((p) => p.category === k)).map(([k, label]) => (
                <button
                  key={k}
                  type="button"
                  class={category === k ? 'primary' : 'ghost'}
                  style={{ padding: '5px 10px', fontSize: '12.5px' }}
                  onClick={() => setCategory(k)}
                >
                  {label}
                </button>
              ))}
            </div>
            <input
              type="search"
              placeholder={isPro ? t('store.searchPlaceholder') : t('store.simpleSearchPlaceholder')}
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
              style={{ maxWidth: '260px' }}
            />
          </div>

          {loading ? (
            <div class="card muted">{t('store.loadingIndex')}</div>
          ) : (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(310px, 1fr))', gap: '12px' }}>
              {filteredPackages.map((pkg) => {
                const locked = lockedMap[pkg.id];
                const sameTap = !locked?.sourceId || !data?.tap?.id || locked.sourceId === data.tap.id;
                const canUpgrade = Boolean(locked && sameTap && isNewerSemVer(pkg.version, locked.version));
                const hasAnyArt = Boolean(pkg.artifacts && pkg.artifacts.length > 0);
                const installable = !data?.previewOnly && hasInstallableArtifact(pkg, data?.os, data?.arch);
                const unavailableLabel = data?.previewOnly
                  ? t('store.offlinePreview')
                  : !hasAnyArt
                    ? t('store.pendingRelease')
                    : t('store.unsupportedPlatform', { os: data?.os || 'os', arch: data?.arch || 'arch' });
                const loc = pickPkgText(pkg, locale);
                // Keep Simple-mode browsing grid calm (full helper/network disclosure ALWAYS shown in Install Confirm Modal!)
                const highRiskBadges = (pkg.riskBadges || []).filter((b) => b !== 'pure-script');
                return (
                  <div key={pkg.id} class="card stack" style={{ justifyContent: 'space-between', gap: '12px' }}>
                    <div class="stack" style={{ gap: '8px' }}>
                      <div class="row between" style={{ flexWrap: 'nowrap', alignItems: 'flex-start', gap: '10px' }}>
                        <div class="row" style={{ gap: '10px', flexWrap: 'nowrap', minWidth: 0 }}>
                          <CategoryIcon category={pkg.category} size={16} />
                          <div style={{ minWidth: 0 }}>
                            <strong style={{ display: 'block', lineHeight: 1.3 }}>{loc.name}</strong>
                            {isPro && (
                              <div class="small muted">
                                <code>{pkg.id}</code>{pkg.license ? ` · ${pkg.license}` : ''}
                              </div>
                            )}
                          </div>
                        </div>
                        <span class="small muted" style={{ whiteSpace: 'nowrap', flexShrink: 0 }}>v{pkg.version}</span>
                      </div>
                      <div class="small muted" style={{ color: 'var(--text)', opacity: 0.86 }}>{loc.summary}</div>
                      {isPro && (highRiskBadges.length > 0 || pkg.extension || (pkg.provides?.length || 0) > 0 || (pkg.shaders?.length || 0) > 0) && (
                        <div class="row" style={{ gap: '5px', flexWrap: 'wrap' }}>
                          {highRiskBadges.map((b) => {
                            const r = riskLabel(b);
                            return <span key={b} class={r.cls}>{r.text}</span>;
                          })}
                          {pkg.extension && <span class="badge accent">L3 {pkg.extension.protocol}</span>}
                          {(pkg.provides || []).map((slot) => (
                            <span key={slot} class="badge">{slot}</span>
                          ))}
                          {(pkg.shaders || []).map((sh) => (
                            <span key={sh.path} class="badge">{sh.stage}</span>
                          ))}
                        </div>
                      )}
                      {isPro && pkg.requires && pkg.requires.length > 0 && (
                        <div class="small muted">{t('store.requires', { list: pkg.requires.join(', ') })}</div>
                      )}
                      {isPro && pkg.recommends && pkg.recommends.length > 0 && (
                        <div class="small muted">{t('store.recommends', { list: pkg.recommends.join(', ') })}</div>
                      )}
                    </div>

                    <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
                      {locked ? (
                        <span class={locked.status === 'enabled' ? 'badge ok' : 'badge warn'}>
                          {locked.status === 'enabled'
                            ? t('store.installedBadge', { ver: locked.version })
                            : t('store.disabledBadge', { ver: locked.version })}
                        </span>
                      ) : (
                        <span class="small muted">{t('store.notInstalled')}</span>
                      )}
                      <div class="row" style={{ gap: '6px' }}>
                        {locked && (
                          <button disabled={busy} onClick={() => void openScriptOpts(pkg.id)}>{t('store.btnConfig')}</button>
                        )}
                        {(!locked || canUpgrade) && (
                          installable ? (
                            <button
                              class="primary"
                              disabled={busy || Boolean(data?.expired)}
                              onClick={() => void requestPlan({ packages: [pkg.id] }, `${canUpgrade ? t('store.btnUpgrade') : t('store.btnInstall')} ${loc.name}`)}
                            >
                              {canUpgrade ? t('store.btnUpgrade') : t('store.btnInstall')}
                            </button>
                          ) : (
                            <>
                              <span class="badge">{unavailableLabel}</span>
                              {pkg.homepage && (
                                <a
                                  href={pkg.homepage}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  class="small"
                                  style={{ color: 'var(--accent)', textDecoration: 'none' }}
                                >
                                  {t('store.viewUpstream')} ↗
                                </a>
                              )}
                            </>
                          )
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Sub-tab 2: Recipes & 2KB Share Code */}
      {effectiveSubTab === 'recipes' && (
        <div class="stack">
          {isPro && (
            <div class="card stack">
              <div class="row between" style={{ flexWrap: 'wrap', gap: '8px' }}>
                <div>
                  <strong>{t('store.shareTitle')}</strong>
                  <div class="small muted">{t('store.shareDesc')}</div>
                </div>
                <button disabled={busy} onClick={() => void exportShareCode()}>{t('store.shareExportBtn')}</button>
              </div>
              {exportedCode && (
                <div class="stack" style={{ gap: '4px' }}>
                  <span class="small muted">{t('store.shareExported', { bytes: exportedBytes })}</span>
                  <div class="row" style={{ gap: '8px' }}>
                    <input
                      type="text"
                      readOnly
                      value={exportedCode}
                      onClick={(e) => (e.target as HTMLInputElement).select()}
                      style={{ flex: 1, fontFamily: 'monospace', fontSize: '12px' }}
                    />
                    <button type="button" onClick={copyShareCode}>
                      {shareCopied ? t('common.copied') : t('common.copy')}
                    </button>
                  </div>
                </div>
              )}
              <div class="row" style={{ gap: '8px', flexWrap: 'wrap' }}>
                <input
                  type="text"
                  placeholder={t('store.shareImportPlaceholder')}
                  value={importCode}
                  onInput={(e) => setImportCode((e.target as HTMLInputElement).value)}
                  style={{ flex: 1, minWidth: '240px', fontFamily: 'monospace', fontSize: '12px' }}
                />
                <button
                  class="primary"
                  disabled={busy || !importCode.trim() || Boolean(data?.expired)}
                  onClick={() => void requestPlan({ shareCode: importCode.trim() }, t('store.shareTitle'))}
                >
                  {t('store.shareImportBtn')}
                </button>
              </div>
            </div>
          )}

          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(min(100%, 340px), 1fr))', gap: '12px' }}>
            {recipes.map((rec) => {
              const loc = pickRecipeText(rec, locale);
              const osOpts = rec.osOptions?.[data?.os || 'linux'] || {};
              const mergedOpts = { ...(rec.options || {}), ...osOpts };
              const optEntries = Object.entries(mergedOpts);
              const recipeReady = !data?.previewOnly && rec.packages.every((pid) => {
                const p = pkgById[pid];
                return Boolean(p && hasInstallableArtifact(p, data?.os, data?.arch));
              });
              return (
                <div key={rec.id} class="card recipe-card stack" style={{ justifyContent: 'space-between' }}>
                  <div class={`recipe-ribbon ${recipeMoodClass(rec.id)}`} aria-hidden="true" />
                  <div class="stack" style={{ gap: '10px' }}>
                    <div class="row between">
                      <h3 style={{ margin: 0 }}>{loc.name}</h3>
                      {isPro && <span class="badge">{rec.id}</span>}
                    </div>
                    <div class="small muted">{loc.description}</div>
                    <div>
                      <div class="small muted" style={{ marginBottom: '5px' }}>
                        {isPro ? t('store.recipeIncludes') : t('store.simpleRecipeIncludes')}
                      </div>
                      <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                        {rec.packages.map((pid) => {
                          const p = pkgById[pid];
                          const label = (!isPro && p) ? pickPkgText(p, locale).name : pid;
                          return <span key={pid} class="badge">{label}</span>;
                        })}
                      </div>
                    </div>
                    {optEntries.length > 0 && (
                      isPro ? (
                        <div>
                          <div class="small muted" style={{ marginBottom: '4px' }}>
                            {t('store.recipeOpts', { os: data?.os || 'linux' })}
                          </div>
                          <div class="small" style={{ background: 'var(--panel-inset)', borderRadius: '8px', padding: '8px 10px', fontFamily: 'monospace' }}>
                            {optEntries.map(([k, v]) => (
                              <div key={k}>{k}={v}</div>
                            ))}
                          </div>
                        </div>
                      ) : (
                        <details class="disclosure">
                          <summary>▸ {t('store.simpleRecipeToggleOpts', { count: optEntries.length })}</summary>
                          <div class="small" style={{ background: 'var(--panel-inset)', borderRadius: '8px', padding: '8px 10px', fontFamily: 'monospace', marginTop: '6px' }}>
                            {optEntries.map(([k, v]) => (
                              <div key={k}>{k}={v}</div>
                            ))}
                          </div>
                        </details>
                      )
                    )}
                  </div>
                  <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
                    <span class="small muted">{isPro ? t('store.recipeSafety') : t('store.simpleRecipeSafety')}</span>
                    {recipeReady ? (
                      <button
                        class="primary"
                        disabled={busy || Boolean(data?.expired)}
                        onClick={() => void requestPlan({ recipeId: rec.id }, loc.name)}
                      >
                        {isPro ? t('store.recipeApply') : t('store.simpleRecipeApply')}
                      </button>
                    ) : (
                      <div class="row" style={{ gap: '6px' }}>
                        {onApplyOptions && optEntries.length > 0 && (
                          <button
                            type="button"
                            class="small"
                            disabled={busy}
                            onClick={() => onApplyOptions(mergedOpts, `recipe-opts:${rec.id}`)}
                          >
                            {isPro ? t('store.recipeApplyOptsOnly') : t('store.simpleRecipeApplyOptsOnly')}
                          </button>
                        )}
                        <span class="badge">
                          {data?.previewOnly
                            ? t('store.recipeOffline')
                            : t('store.recipeUnavailable', { os: data?.os || 'os', arch: data?.arch || 'arch' })}
                        </span>
                      </div>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      )}

      {/* Sub-tab 3: Installed & L1/L2 Script-Opts */}
      {effectiveSubTab === 'installed' && (
        <div class="stack">
          <div class="card stack">
            <h3 style={{ margin: 0 }}>{t('store.installedHeading', { count: installedList.length })}</h3>
            {installedList.length === 0 ? (
              <div class="muted small">{isPro ? t('store.installedEmpty') : t('store.simpleInstalledEmpty')}</div>
            ) : (
              installedList.map((lp) => {
                const pkgMeta = pkgById[lp.id];
                const displayLabel = (!isPro && pkgMeta) ? pickPkgText(pkgMeta, locale).name : lp.id;
                return (
                  <div key={lp.id} class="card inset row between">
                    <div class="stack" style={{ gap: '4px' }}>
                      <div class="row">
                        {pkgMeta && <CategoryIcon category={pkgMeta.category} size={15} />}
                        <strong>{displayLabel}</strong>
                        <span class="small muted">v{lp.version}</span>
                        <span class={lp.status === 'enabled' ? 'badge ok' : 'badge warn'}>
                          {lp.status === 'enabled' ? t('common.enabled') : t('common.disabled')}
                        </span>
                        {isPro && <span class="badge">{lp.installReason}</span>}
                        {isPro && lp.sourceId && <span class="badge">{lp.sourceId}</span>}
                        {isPro && lp.extension && <span class="badge ok">L3 {lp.extension.protocol}</span>}
                        {isPro && (lp.provides || []).map((s) => <span key={s} class="badge">{s}</span>)}
                      </div>
                      <div class="small muted">
                        {isPro ? t('store.ownedFiles', { count: lp.files?.length || 0 }) : ''}
                        {lp.requiredBy && lp.requiredBy.length > 0 ? t('store.requiredBy', { list: lp.requiredBy.join(', ') }) : ''}
                        {lp.extension ? t('store.liveExtHint') : ''}
                      </div>
                    </div>
                    <div class="row">
                      <button disabled={busy} onClick={() => void openScriptOpts(lp.id)}>
                        {isPro ? t('store.btnL1L2') : t('store.simpleBtnConfig')}
                      </button>
                      <button
                        disabled={busy}
                        onClick={() => void togglePackage(lp.id, lp.status !== 'enabled')}
                      >
                        {lp.status === 'enabled' ? t('store.actionDisable') : t('store.actionEnable')}
                      </button>
                      <button
                        class="danger"
                        disabled={busy}
                        onClick={() => void requestPlan({ removePackageId: lp.id }, `${t('store.actionRemove')} ${displayLabel}`)}
                      >
                        {t('store.actionRemove')}
                      </button>
                    </div>
                  </div>
                );
              })
            )}
          </div>

          {optForm && (
            <div class="card stack">
              <div class="row between">
                <div>
                  <h3 style={{ margin: 0 }}>{t('store.optTitle', { id: optForm.packageId })}</h3>
                  <div class="small muted">
                    {t('store.optSub', {
                      name: optForm.scriptOptsName,
                      sec: optForm.hasSecrets ? t('store.optSubSec') : '',
                    })}
                  </div>
                </div>
                <button onClick={() => { setOptForm(null); setOptConflict(null); }}>{t('common.close')}</button>
              </div>

              {lockedMap[optForm.packageId]?.extension?.configFile && (
                <div class="banner small">
                  {t('store.extConfigHint', { file: lockedMap[optForm.packageId].extension?.configFile || '' })}
                </div>
              )}

              {optConflict && (
                <div class="banner err stack">
                  <div><strong>{t('store.optCasTitle')}</strong>: {t('store.optCasSub')}</div>
                  {optConflict.secretsRedacted ? (
                    <div class="small">{t('store.optCasRedacted')}</div>
                  ) : (
                    <DiffView diff={optConflict.diskDiff} title={t('store.optCasDiff')} />
                  )}
                  <div class="row">
                    <button onClick={() => void openScriptOpts(optForm.packageId)}>{t('store.optCasReload')}</button>
                    <button class="primary" onClick={() => void saveScriptOpts(optConflict.actualRevision)}>
                      {t('store.optCasForce')}
                    </button>
                  </div>
                </div>
              )}

              <div class="stack">
                {(optForm.fields || []).map((f) => {
                  const val = optDraft[f.key] ?? '';
                  const txt = pickOptText(f, locale);
                  const normOpts = (f.options || []).map(normalizeOptionChoice);
                  const isClearing = Boolean(optClearSecrets[f.key]);
                  return (
                    <div key={f.key} class="row between" style={{ padding: '8px 0', borderBottom: '1px solid var(--border)', gap: '12px' }}>
                      <div style={{ flex: '1 1 260px' }}>
                        <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                          <strong>{txt.label}{f.unit ? ` (${f.unit})` : ''}</strong>
                          <code class="small muted">{f.key}</code>
                          <span class="badge">{f.source}</span>
                          {f.type === 'secret' && (
                            <span class={f.secretState?.configured ? 'badge ok' : 'badge'}>
                              {isClearing
                                ? t('ext.secretClearing')
                                : f.secretState?.configured
                                  ? `${t('ext.secretSet')}${f.secretState.maskedHint ? ` ${f.secretState.maskedHint}` : ''}`
                                  : t('ext.secretUnset')}
                            </span>
                          )}
                        </div>
                        {txt.description && <div class="small muted">{txt.description}</div>}
                      </div>
                      <div style={{ width: '260px' }}>
                        {f.type === 'bool' ? (
                          <ToggleSwitch
                            checked={val === 'yes' || val === 'true'}
                            labelOn={t('common.enabled')}
                            labelOff={t('common.disabled')}
                            ariaLabel={txt.label}
                            onChange={(on) => setOptDraft({ ...optDraft, [f.key]: on ? 'yes' : 'no' })}
                          />
                        ) : f.type === 'select' && normOpts.length > 0 ? (
                          <select
                            value={val}
                            onChange={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLSelectElement).value })}
                          >
                            {val && !normOpts.some((o) => String(o.value) === val) && (
                              <option value={val}>{t('store.optDiskVal', { val })}</option>
                            )}
                            {normOpts.map((opt) => (
                              <option key={String(opt.value)} value={String(opt.value)}>{opt.label}</option>
                            ))}
                          </select>
                        ) : f.type === 'range' ? (
                          <div class="row" style={{ gap: '8px' }}>
                            <input
                              type="range"
                              min={f.min ?? 0}
                              max={f.max ?? 100}
                              step={f.step ?? 1}
                              value={Number(val || f.default || f.min || 0)}
                              onInput={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value })}
                            />
                            <span class="badge">{val}{f.unit || ''}</span>
                          </div>
                        ) : f.type === 'number' ? (
                          <input
                            type="number"
                            step={f.step ?? 'any'}
                            min={f.min}
                            max={f.max}
                            placeholder={f.placeholder}
                            value={val}
                            onInput={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value })}
                          />
                        ) : f.type === 'color' ? (
                          <div class="row" style={{ gap: '6px' }}>
                            <input
                              type="color"
                              style={{ width: '42px', padding: '2px', height: '32px' }}
                              value={normalizeColorHex(val || f.default || '#ffffff')}
                              onInput={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value })}
                            />
                            <input
                              type="text"
                              placeholder={f.placeholder || '#RRGGBB'}
                              value={val}
                              onInput={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value })}
                            />
                          </div>
                        ) : f.type === 'secret' ? (
                          <div class="stack" style={{ gap: '6px' }}>
                            <input
                              type="password"
                              autoComplete="new-password"
                              disabled={isClearing}
                              placeholder={
                                isClearing
                                  ? t('ext.secretClearPlaceholder')
                                  : f.secretState?.configured
                                    ? t('ext.secretKeepPlaceholder')
                                    : (f.placeholder || t('ext.secretNewPlaceholder'))
                              }
                              value={val}
                              onInput={(e) => {
                                setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value });
                                if (isClearing) setOptClearSecrets({ ...optClearSecrets, [f.key]: false });
                              }}
                            />
                            {f.secretState?.configured && (
                              <button
                                type="button"
                                class={isClearing ? 'primary' : 'danger'}
                                onClick={() => {
                                  const next = !isClearing;
                                  setOptClearSecrets({ ...optClearSecrets, [f.key]: next });
                                  if (next) setOptDraft({ ...optDraft, [f.key]: '' });
                                }}
                              >
                                {isClearing ? t('ext.secretCancelClear') : t('ext.secretClearBtn')}
                              </button>
                            )}
                          </div>
                        ) : (
                          <input
                            type="text"
                            placeholder={f.placeholder}
                            value={val}
                            onInput={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLInputElement).value })}
                          />
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>

              {/* L0 Raw KV append (Pro only) */}
              {isPro && (
                <div class="row" style={{ paddingTop: '6px' }}>
                  <input
                    type="text"
                    placeholder={t('store.optRawKeyPlaceholder')}
                    value={newOptKey}
                    onInput={(e) => setNewOptKey((e.target as HTMLInputElement).value)}
                    style={{ maxWidth: '200px' }}
                  />
                  <input
                    type="text"
                    placeholder={t('store.optRawValPlaceholder')}
                    value={newOptVal}
                    onInput={(e) => setNewOptVal((e.target as HTMLInputElement).value)}
                    style={{ maxWidth: '200px' }}
                  />
                  <button
                    onClick={() => {
                      const k = newOptKey.trim();
                      if (!k) return;
                      setOptDraft({ ...optDraft, [k]: newOptVal.trim() });
                      if (!optForm.fields.some((f) => f.key === k)) {
                        setOptForm({
                          ...optForm,
                          fields: [...optForm.fields, { key: k, label: k, type: 'string', value: newOptVal.trim(), source: 'raw-kv' }],
                        });
                      }
                      setNewOptKey('');
                      setNewOptVal('');
                    }}
                  >
                    {t('store.optRawAdd')}
                  </button>
                </div>
              )}

              <div class="row between">
                <span class="small muted">{t('store.optFooterHint')}</span>
                <button class="primary" disabled={busy} onClick={() => void saveScriptOpts()}>
                  {t('store.optSaveBtn')}
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Sub-tab 4: Taps (Pro only) */}
      {isPro && effectiveSubTab === 'taps' && (
        <div class="stack">
          <div class="card stack">
            <h3 style={{ margin: 0 }}>{t('store.tapsHeading')}</h3>
            {(data?.taps || []).map((tapItem) => (
              <div key={tapItem.id} class="card inset row between">
                <div>
                  <div class="row">
                    <strong>{tapItem.name}</strong>
                    <code class="small muted">{tapItem.id}</code>
                    {tapItem.official && <span class="badge ok">{t('store.tapOfficial')}</span>}
                    {tapItem.allowUnsigned && <span class="badge warn">{t('store.tapUnsigned')}</span>}
                    {tapItem.publicKeys && tapItem.publicKeys.length > 0 && (
                      <span class="badge ok">{t('store.tapKeys', { count: tapItem.publicKeys.length })}</span>
                    )}
                  </div>
                  <div class="small muted">{tapItem.indexUrl}</div>
                </div>
                {!tapItem.official && (
                  <button class="danger" disabled={busy} onClick={() => void removeTap(tapItem.id)}>{t('store.tapRemove')}</button>
                )}
              </div>
            ))}
          </div>

          <div class="card stack">
            <h3 style={{ margin: 0 }}>{t('store.tapAddHeading')}</h3>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
              <input
                type="text"
                placeholder={t('store.tapIdPlaceholder')}
                value={tapForm.id}
                onInput={(e) => setTapForm({ ...tapForm, id: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder={t('store.tapNamePlaceholder')}
                value={tapForm.name}
                onInput={(e) => setTapForm({ ...tapForm, name: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder={t('store.tapUrlPlaceholder')}
                style={{ gridColumn: '1 / -1' }}
                value={tapForm.indexUrl}
                onInput={(e) => setTapForm({ ...tapForm, indexUrl: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder={t('store.tapKeyIdPlaceholder')}
                value={tapForm.keyId}
                onInput={(e) => setTapForm({ ...tapForm, keyId: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder={t('store.tapPubHexPlaceholder')}
                value={tapForm.publicKeyHex}
                onInput={(e) => setTapForm({ ...tapForm, publicKeyHex: (e.target as HTMLInputElement).value })}
              />
            </div>
            <label class="row small" style={{ cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={tapForm.allowUnsigned}
                onChange={(e) => setTapForm({ ...tapForm, allowUnsigned: (e.target as HTMLInputElement).checked })}
              />
              <span>{t('store.tapAllowUnsigned')}</span>
            </label>
            <div class="row">
              <button class="primary" disabled={busy || !tapForm.id.trim() || !tapForm.indexUrl.trim()} onClick={() => void addTap()}>
                {t('store.tapAddBtn')}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Single-Confirmation Atomic ChangePlan Modal */}
      {pendingPlan && (() => {
        const plan = pendingPlan.resp.plan;
        const isInstallOrUpgrade = plan.actions.some((a) => a.kind === 'install' || a.kind === 'upgrade');
        const hasHelperRisk = Boolean(
          plan.hasNativeBinary
          || (plan.riskBadges || []).some((b) => b !== 'pure-script')
          || plan.actions.some((a) => (a.riskBadges || []).some((b) => b !== 'pure-script')),
        );
        return (
          <div class="modal-backdrop">
            <div class="card modal-card stack" role="dialog" aria-modal="true">
              <div class="row between">
                <h3 style={{ margin: 0 }}>
                  {isPro
                    ? t('store.modalTitle', { title: pendingPlan.title })
                    : t('store.simpleModalTitle', { title: pendingPlan.title })}
                </h3>
                <button disabled={busy} onClick={() => { setPendingPlan(null); setErrMsg(''); }}>{t('common.cancel')}</button>
              </div>

              {!isPro && isInstallOrUpgrade && (
                <div class={hasHelperRisk ? 'banner info row small' : 'banner ok row small'} style={{ flexWrap: 'nowrap', alignItems: 'flex-start' }}>
                  <IconShield size={16} />
                  <span>{hasHelperRisk ? t('store.simpleModalHelperNotice') : t('store.simpleModalPureNotice')}</span>
                </div>
              )}

              {plan.warnings && plan.warnings.length > 0 && (
                <div class="banner stack" style={{ gap: '4px' }}>
                  {plan.warnings.map((w, i) => <div key={i}>{w}</div>)}
                </div>
              )}

              {plan.recommendations && plan.recommendations.length > 0 && (
                <div class="card inset small">
                  {t('store.modalRecommend', {
                    list: plan.recommendations.map((pid) => (!isPro && pkgById[pid] ? pickPkgText(pkgById[pid], locale).name : pid)).join(', '),
                  })}
                </div>
              )}

              <div class="stack" style={{ gap: '6px' }}>
                {plan.actions.map((act, i) => {
                  const a = actionLabel(act.kind);
                  const pkgMeta = pkgById[act.packageId];
                  const actLabel = (!isPro && pkgMeta) ? pickPkgText(pkgMeta, locale).name : act.packageId;
                  return (
                    <div key={`${act.packageId}-${i}`} class="card inset stack" style={{ gap: '4px', padding: '12px 14px' }}>
                      <div class="row between">
                        <div class="row">
                          <span class={a.cls}>{a.text}</span>
                          <strong>{actLabel}</strong>
                          {act.version && <span class="small muted">v{act.version}</span>}
                          {isPro && <span class="badge">{act.reason}</span>}
                        </div>
                        {isPro && (
                          <div class="row">
                            {(act.riskBadges || []).map((b) => {
                              const r = riskLabel(b);
                              return <span key={b} class={r.cls}>{r.text}</span>;
                            })}
                          </div>
                        )}
                      </div>
                      {act.gatekeeperNotice && (
                        <div class="small" style={{ color: 'var(--warn-text)' }}>{act.gatekeeperNotice}</div>
                      )}
                    </div>
                  );
                })}
              </div>

              {(pendingPlan.resp.managedDiff || pendingPlan.resp.inputConfDiff) && (
                isPro ? (
                  <>
                    {pendingPlan.resp.managedDiff && (
                      <DiffView diff={pendingPlan.resp.managedDiff} title={t('store.modalManagedDiff')} />
                    )}
                    {pendingPlan.resp.inputConfDiff && (
                      <DiffView diff={pendingPlan.resp.inputConfDiff} title={t('store.modalInputDiff')} />
                    )}
                  </>
                ) : (
                  <details class="disclosure">
                    <summary>▸ {t('mpvconf.showRawDiff')}</summary>
                    <div class="stack" style={{ marginTop: '8px' }}>
                      {pendingPlan.resp.managedDiff && (
                        <DiffView diff={pendingPlan.resp.managedDiff} title={t('store.modalManagedDiff')} />
                      )}
                      {pendingPlan.resp.inputConfDiff && (
                        <DiffView diff={pendingPlan.resp.inputConfDiff} title={t('store.modalInputDiff')} />
                      )}
                    </div>
                  </details>
                )
              )}

              {pendingPlan.resp.previewOnly && !pendingPlan.req.removePackageId && !pendingPlan.req.togglePackageId && (
                <div class="banner small">
                  {t('store.modalPreviewNotice')}
                </div>
              )}

              {busy && storeProgress && (
                <div class="small muted">{t('store.modalProgress', { step: storeProgress.step, detail: storeProgress.detail })}</div>
              )}

              {errMsg && (
                <div class="banner err small">{errMsg}</div>
              )}

              <div class="row between" style={{ paddingTop: '6px', borderTop: '1px solid var(--border)' }}>
                <span class="small muted">
                  {isPro ? t('store.modalFooterHint') : t('store.simpleModalFooter')}
                </span>
                <div class="row">
                  <button disabled={busy} onClick={() => { setPendingPlan(null); setErrMsg(''); }}>{t('common.cancel')}</button>
                  <button
                    class="primary"
                    disabled={busy || Boolean(pendingPlan.resp.expired) || (Boolean(pendingPlan.resp.previewOnly) && !pendingPlan.req.removePackageId && !pendingPlan.req.togglePackageId)}
                    onClick={() => void confirmApply()}
                  >
                    {busy ? t('common.working') : (isPro ? t('store.modalConfirm') : t('store.simpleModalConfirm'))}
                  </button>
                </div>
              </div>
            </div>
          </div>
        );
      })()}
    </div>
  );
}
