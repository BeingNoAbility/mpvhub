import { useEffect, useMemo, useState } from 'preact/hooks';
import { adminGet, adminPost } from './api';
import { DiffView } from './DiffView';
import {
  normalizeOptionChoice,
  type CASConflictPayload,
  type FileRevision,
  type OptionChoice,
  type SecretFieldState,
} from '../shared/types';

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
  artifacts?: unknown[];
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

function pickPkgText(pkg: PackageManifest): { name: string; summary: string } {
  const loc = pkg.l10n?.['zh-CN'] || pkg.l10n?.['zh'];
  return {
    name: loc?.name || pkg.name,
    summary: loc?.summary || pkg.summary,
  };
}

function pickRecipeText(rec: RecipeSpec): { name: string; description: string } {
  const loc = rec.l10n?.['zh-CN'] || rec.l10n?.['zh'];
  return {
    name: loc?.name || rec.name,
    description: loc?.description || rec.description,
  };
}

function pickOptText(f: ScriptOptField): { label: string; description?: string } {
  const loc = f.l10n?.['zh-CN'] || f.l10n?.['zh'];
  return {
    label: loc?.label || f.label,
    description: loc?.description || f.description,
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
      return { text: '含原生二进制', cls: 'badge err' };
    case 'native-lib':
      return { text: '含原生动态库', cls: 'badge warn' };
    case 'subprocess-network':
      return { text: '子进程/网络', cls: 'badge warn' };
    default:
      return { text: '纯脚本/着色器', cls: 'badge ok' };
  }
}

function actionLabel(kind: ChangeAction['kind']): { text: string; cls: string } {
  switch (kind) {
    case 'install':
      return { text: '安装', cls: 'badge ok' };
    case 'upgrade':
      return { text: '升级', cls: 'badge ok' };
    case 'enable':
      return { text: '启用', cls: 'badge ok' };
    case 'disable':
      return { text: '停用', cls: 'badge warn' };
    case 'remove':
      return { text: '卸载', cls: 'badge err' };
  }
}

export default function StorePanel({
  storeProgress,
  storeVersion,
}: {
  storeProgress?: StoreProgress | null;
  storeVersion?: number;
}) {
  const [subTab, setSubTab] = useState<'catalog' | 'recipes' | 'installed' | 'taps'>('catalog');
  const [tapId, setTapId] = useState<string>('official');
  const [data, setData] = useState<StoreIndexResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [errMsg, setErrMsg] = useState('');
  const [okMsg, setOkMsg] = useState('');

  // Catalog filter
  const [category, setCategory] = useState<string>('all');
  const [query, setQuery] = useState('');

  // Atomic ChangePlan modal
  const [pendingPlan, setPendingPlan] = useState<{
    req: { tapId?: string; packages?: string[]; recipeId?: string; removePackageId?: string; togglePackageId?: string; toggleEnabled?: boolean };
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

  const loadIndex = async (targetTap = tapId) => {
    setLoading(true);
    setErrMsg('');
    try {
      const res = await adminGet<StoreIndexResponse>(`/api/admin/store/index?tap=${encodeURIComponent(targetTap)}`);
      setData(res);
    } catch (e) {
      setErrMsg((e as Error).message || '加载插件市场失败');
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

  const filteredPackages = useMemo(() => {
    const q = query.trim().toLowerCase();
    return packages.filter((p) => {
      if (category !== 'all' && p.category !== category) return false;
      if (!q) return true;
      const loc = pickPkgText(p);
      const hay = `${p.id} ${p.name} ${loc.name} ${p.summary} ${loc.summary} ${(p.provides || []).join(' ')}`.toLowerCase();
      return hay.includes(q);
    });
  }, [packages, category, query]);

  const requestPlan = async (
    req: { tapId?: string; packages?: string[]; recipeId?: string; removePackageId?: string; togglePackageId?: string; toggleEnabled?: boolean },
    title: string,
  ) => {
    setBusy(true);
    setErrMsg('');
    setOkMsg('');
    try {
      const resp = await adminPost<PlanResponse>('/api/admin/store/plan', { tapId, ...req });
      setPendingPlan({ req: { tapId, ...req }, resp, title });
    } catch (e) {
      setErrMsg((e as Error).message || '生成变更计划失败');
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
      setOkMsg(`已完成：${pendingPlan.title}`);
      setPendingPlan(null);
      await loadIndex(tapId);
    } catch (e) {
      setErrMsg((e as Error).message || '执行变更失败');
    } finally {
      setBusy(false);
    }
  };

  const togglePackage = (pkgId: string, enabled: boolean) => {
    void requestPlan(
      { togglePackageId: pkgId, toggleEnabled: enabled },
      `${enabled ? '启用' : '停用'} ${pkgId}`,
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
      setErrMsg((e as Error).message || '读取插件 script-opts 失败');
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
      setOkMsg(`已无损保存 script-opts/${next.scriptOptsName}.conf${next.hasSecrets ? '（0600 权限）' : ''}`);
    } catch (e: unknown) {
      const err = e as { status?: number; message?: string; body?: CASConflictPayload };
      if (err.status === 409 && err.body?.actualRevision) {
        setOptConflict({
          diskDiff: err.body.diskDiffFromExpected || '',
          actualRevision: err.body.actualRevision,
          secretsRedacted: err.body.secretsRedacted,
        });
      } else {
        setErrMsg(err.message || '保存 script-opts 失败');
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
      setOkMsg(`已添加软件源 ${tapForm.id.trim()}`);
      setTapForm({ id: '', name: '', indexUrl: '', keyId: '', publicKeyHex: '', allowUnsigned: false });
      await loadIndex(tapId);
    } catch (e) {
      setErrMsg((e as Error).message || '添加软件源失败');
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
      setErrMsg((e as Error).message || '删除软件源失败');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="stack">
      <div class="card stack">
        <div class="row between">
          <div>
            <h2 style={{ margin: 0 }}>Ed25519 签名插件与配方市场</h2>
            <div class="small muted">
              分离式防回滚/防冻结签名 · 虚拟槽位互斥 · 着色器管线阶段排序 · L1/L2 同构配置
            </div>
          </div>
          <div class="row">
            <select
              style={{ width: 'auto', minWidth: '170px' }}
              value={tapId}
              onChange={(e) => setTapId((e.target as HTMLSelectElement).value)}
            >
              {(data?.taps || [{ id: 'official', name: 'mpvhub Official Registry' }]).map((t) => (
                <option key={t.id} value={t.id}>{t.name}</option>
              ))}
            </select>
            <button disabled={loading || busy} onClick={() => void loadIndex(tapId)}>刷新索引</button>
          </div>
        </div>

        <div class="row">
          {data?.verifiedKeyId && (
            <span class="badge ok">Ed25519 已验签 ({data.verifiedKeyId} · #{data.index.serial})</span>
          )}
          {data?.unsigned && <span class="badge warn">未签名第三方源 (已显式允许)</span>}
          {data?.previewOnly && !data.securityError && (
            <span class="badge warn">离线精选预览（配置签名源或 Tap 后即可安装）</span>
          )}
          {data?.os && <span class="badge">平台：{data.os}/{data.arch}</span>}
          <span class="badge">已纳管：{installedList.length} 个包</span>
        </div>

        {data?.securityError && (
          <div class="banner err">安全拦截（防篡改/防回滚）：{data.securityError}</div>
        )}
        {data?.expired && data.freezeWarning && (
          <div class="banner">{data.freezeWarning}</div>
        )}
        {data?.stateWarning && (
          <div class="banner">{data.stateWarning}</div>
        )}
        {errMsg && <div class="banner err">{errMsg}</div>}
        {okMsg && <div class="banner" style={{ borderColor: 'rgba(60,208,112,0.45)', background: 'rgba(60,208,112,0.12)', color: '#8ef5b3' }}>{okMsg}</div>}

        <div class="row" style={{ borderTop: '1px solid var(--border)', paddingTop: '12px' }}>
          <button class={subTab === 'catalog' ? 'primary' : ''} onClick={() => setSubTab('catalog')}>
            精选插件与着色器 ({packages.length})
          </button>
          <button class={subTab === 'recipes' ? 'primary' : ''} onClick={() => setSubTab('recipes')}>
            开箱配方 ({recipes.length})
          </button>
          <button class={subTab === 'installed' ? 'primary' : ''} onClick={() => setSubTab('installed')}>
            已安装 &amp; L1/L2 配置 ({installedList.length})
          </button>
          <button class={subTab === 'taps' ? 'primary' : ''} onClick={() => setSubTab('taps')}>
            软件源 Taps ({data?.taps?.length || 1})
          </button>
        </div>
      </div>

      {/* Sub-tab 1: Catalog */}
      {subTab === 'catalog' && (
        <div class="stack">
          <div class="card row between">
            <div class="row">
              {[
                ['all', '全部'],
                ['extension', 'Studio 扩展'],
                ['ui', '现代界面'],
                ['script', '体验脚本'],
                ['shader', '画质着色器'],
                ['font', '字体包'],
              ].map(([k, label]) => (
                <button key={k} class={category === k ? 'primary' : ''} onClick={() => setCategory(k)}>
                  {label}
                </button>
              ))}
            </div>
            <input
              type="search"
              placeholder="搜索插件、着色器、槽位..."
              value={query}
              onInput={(e) => setQuery((e.target as HTMLInputElement).value)}
              style={{ maxWidth: '260px' }}
            />
          </div>

          {loading ? (
            <div class="card muted">正在加载并校验索引...</div>
          ) : (
            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(310px, 1fr))', gap: '12px' }}>
              {filteredPackages.map((pkg) => {
                const locked = lockedMap[pkg.id];
                const canUpgrade = Boolean(locked && isNewerSemVer(pkg.version, locked.version));
                const loc = pickPkgText(pkg);
                return (
                  <div key={pkg.id} class="card stack" style={{ justifyContent: 'space-between' }}>
                    <div class="stack" style={{ gap: '6px' }}>
                      <div class="row between">
                        <strong>{loc.name}</strong>
                        <span class="small muted">v{pkg.version}</span>
                      </div>
                      <div class="small muted">
                        <code>{pkg.id}</code>{pkg.license ? ` · ${pkg.license}` : ''}
                      </div>
                      <div class="small">{loc.summary}</div>
                      <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                        {(pkg.riskBadges && pkg.riskBadges.length > 0 ? pkg.riskBadges : ['pure-script']).map((b) => {
                          const r = riskLabel(b);
                          return <span key={b} class={r.cls}>{r.text}</span>;
                        })}
                        {(pkg.provides || []).map((slot) => (
                          <span key={slot} class="badge">{slot}</span>
                        ))}
                        {pkg.extension && <span class="badge ok">L3 {pkg.extension.protocol}</span>}
                        {(pkg.shaders || []).map((sh) => (
                          <span key={sh.path} class="badge">{sh.stage}</span>
                        ))}
                      </div>
                      {pkg.requires && pkg.requires.length > 0 && (
                        <div class="small muted">依赖：{pkg.requires.join(', ')}</div>
                      )}
                      {pkg.recommends && pkg.recommends.length > 0 && (
                        <div class="small muted">推荐搭配：{pkg.recommends.join(', ')}</div>
                      )}
                    </div>

                    <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
                      {locked ? (
                        <span class={locked.status === 'enabled' ? 'badge ok' : 'badge warn'}>
                          {locked.status === 'enabled' ? `已安装 v${locked.version}` : `已停用 v${locked.version}`}
                        </span>
                      ) : (
                        <span class="small muted">未安装</span>
                      )}
                      <div class="row" style={{ gap: '6px' }}>
                        {locked && (
                          <button disabled={busy} onClick={() => void openScriptOpts(pkg.id)}>配置</button>
                        )}
                        {(!locked || canUpgrade) && (
                          <button
                            class="primary"
                            disabled={busy || Boolean(data?.expired)}
                            onClick={() => void requestPlan({ packages: [pkg.id] }, `${canUpgrade ? '升级' : '安装'} ${loc.name}`)}
                          >
                            {canUpgrade ? '升级' : '安装'}
                          </button>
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

      {/* Sub-tab 2: Recipes */}
      {subTab === 'recipes' && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(min(100%, 340px), 1fr))', gap: '12px' }}>
          {recipes.map((rec) => {
            const loc = pickRecipeText(rec);
            const osOpts = rec.osOptions?.[data?.os || 'linux'] || {};
            const mergedOpts = { ...(rec.options || {}), ...osOpts };
            return (
              <div key={rec.id} class="card stack" style={{ justifyContent: 'space-between' }}>
                <div class="stack" style={{ gap: '8px' }}>
                  <div class="row between">
                    <h3 style={{ margin: 0 }}>{loc.name}</h3>
                    <span class="badge">{rec.id}</span>
                  </div>
                  <div class="small muted">{loc.description}</div>
                  <div>
                    <div class="small muted" style={{ marginBottom: '4px' }}>包含插件 / 着色器：</div>
                    <div class="row" style={{ gap: '6px', flexWrap: 'wrap' }}>
                      {rec.packages.map((pid) => (
                        <span key={pid} class="badge">{pid}</span>
                      ))}
                    </div>
                  </div>
                  {Object.keys(mergedOpts).length > 0 && (
                    <div>
                      <div class="small muted" style={{ marginBottom: '4px' }}>
                        托管参数（已按 {data?.os || 'linux'} 条件化）：
                      </div>
                      <div class="small" style={{ background: '#10141c', borderRadius: '6px', padding: '8px', fontFamily: 'monospace' }}>
                        {Object.entries(mergedOpts).map(([k, v]) => (
                          <div key={k}>{k}={v}</div>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
                <div class="row between" style={{ paddingTop: '8px', borderTop: '1px solid var(--border)' }}>
                  <span class="small muted">自动处理槽位互斥与配置快照</span>
                  <button
                    class="primary"
                    disabled={busy || Boolean(data?.expired)}
                    onClick={() => void requestPlan({ recipeId: rec.id }, `应用配方：${loc.name}`)}
                  >
                    预览配方安装计划
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Sub-tab 3: Installed & L1/L2 Script-Opts */}
      {subTab === 'installed' && (
        <div class="stack">
          <div class="card stack">
            <h3 style={{ margin: 0 }}>已纳管插件与着色器 ({installedList.length})</h3>
            {installedList.length === 0 ? (
              <div class="muted small">尚未通过 mpvhub 安装任何插件或着色器。</div>
            ) : (
              installedList.map((lp) => (
                <div key={lp.id} class="card row between" style={{ background: '#11151e' }}>
                  <div class="stack" style={{ gap: '4px' }}>
                    <div class="row">
                      <strong>{lp.id}</strong>
                      <span class="small muted">v{lp.version}</span>
                      <span class={lp.status === 'enabled' ? 'badge ok' : 'badge warn'}>
                        {lp.status === 'enabled' ? '已启用' : '已停用'}
                      </span>
                      <span class="badge">{lp.installReason}</span>
                      {lp.sourceId && <span class="badge">{lp.sourceId}</span>}
                      {lp.extension && <span class="badge ok">L3 {lp.extension.protocol}</span>}
                      {(lp.provides || []).map((s) => <span key={s} class="badge">{s}</span>)}
                    </div>
                    <div class="small muted">
                      拥有 {lp.files?.length || 0} 个文件
                      {lp.requiredBy && lp.requiredBy.length > 0 ? ` · 被依赖：${lp.requiredBy.join(', ')}` : ''}
                      {lp.extension ? ' · 启动 mpv 后可在左侧扩展面板实时调参' : ''}
                    </div>
                  </div>
                  <div class="row">
                    <button disabled={busy} onClick={() => void openScriptOpts(lp.id)}>L1/L2 配置</button>
                    <button
                      disabled={busy}
                      onClick={() => void togglePackage(lp.id, lp.status !== 'enabled')}
                    >
                      {lp.status === 'enabled' ? '停用' : '启用'}
                    </button>
                    <button
                      class="danger"
                      disabled={busy}
                      onClick={() => void requestPlan({ removePackageId: lp.id }, `卸载 ${lp.id}`)}
                    >
                      卸载
                    </button>
                  </div>
                </div>
              ))
            )}
          </div>

          {optForm && (
            <div class="card stack">
              <div class="row between">
                <div>
                  <h3 style={{ margin: 0 }}>插件配置：{optForm.packageId}</h3>
                  <div class="small muted">
                    文件：<code>script-opts/{optForm.scriptOptsName}.conf</code>（行级保真 · 保留 #RRGGBB 与注释 · CAS 乐观锁{optForm.hasSecrets ? ' · 0600 凭证保护' : ''}）
                  </div>
                </div>
                <button onClick={() => { setOptForm(null); setOptConflict(null); }}>关闭</button>
              </div>

              {lockedMap[optForm.packageId]?.extension?.configFile && (
                <div class="banner small">
                  该插件为运行期 <code>ext-v1</code> 扩展（主配置 <code>{lockedMap[optForm.packageId].extension?.configFile}</code>），推荐优先在左侧<strong>扩展面板</strong>中可视化配置与实时微调；在此保存共享 <code>.conf</code> 后也会自动广播重载。
                </div>
              )}

              {optConflict && (
                <div class="banner err stack">
                  <div><strong>检测到外部文件并发修改（CAS 409）</strong>：未清空你的当前草稿。</div>
                  {optConflict.secretsRedacted ? (
                    <div class="small">此配置含敏感字段，已自动脱敏隐藏磁盘 Diff。</div>
                  ) : (
                    <DiffView diff={optConflict.diskDiff} title="磁盘现状 vs 你的草稿" />
                  )}
                  <div class="row">
                    <button onClick={() => void openScriptOpts(optForm.packageId)}>放弃草稿并重载</button>
                    <button class="primary" onClick={() => void saveScriptOpts(optConflict.actualRevision)}>
                      基于最新磁盘态强制保存（自动建快照）
                    </button>
                  </div>
                </div>
              )}

              <div class="stack">
                {(optForm.fields || []).map((f) => {
                  const val = optDraft[f.key] ?? '';
                  const txt = pickOptText(f);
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
                                ? '待清空'
                                : f.secretState?.configured
                                  ? `已配置 ${f.secretState.maskedHint || ''}`
                                  : '未配置'}
                            </span>
                          )}
                        </div>
                        {txt.description && <div class="small muted">{txt.description}</div>}
                      </div>
                      <div style={{ width: '260px' }}>
                        {f.type === 'bool' ? (
                          <select
                            value={val === 'true' ? 'yes' : val === 'false' ? 'no' : (val || 'no')}
                            onChange={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLSelectElement).value })}
                          >
                            <option value="yes">yes (开启)</option>
                            <option value="no">no (关闭)</option>
                          </select>
                        ) : f.type === 'select' && normOpts.length > 0 ? (
                          <select
                            value={val}
                            onChange={(e) => setOptDraft({ ...optDraft, [f.key]: (e.target as HTMLSelectElement).value })}
                          >
                            {val && !normOpts.some((o) => String(o.value) === val) && (
                              <option value={val}>{val} (当前磁盘值)</option>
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
                                  ? '保存后将清空'
                                  : f.secretState?.configured
                                    ? '留空保留原值；输入新值覆盖'
                                    : (f.placeholder || '输入密钥（写只保护）')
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
                                {isClearing ? '取消清空' : '清空磁盘密钥'}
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

              {/* L0 Raw KV append */}
              <div class="row" style={{ paddingTop: '6px' }}>
                <input
                  type="text"
                  placeholder="新增自定义键 (L0 Raw KV)"
                  value={newOptKey}
                  onInput={(e) => setNewOptKey((e.target as HTMLInputElement).value)}
                  style={{ maxWidth: '200px' }}
                />
                <input
                  type="text"
                  placeholder="键值（支持 #RRGGBB）"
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
                  添加键
                </button>
              </div>

              <div class="row between">
                <span class="small muted">仅更新修改过的键，不破坏原文件注释与格式</span>
                <button class="primary" disabled={busy} onClick={() => void saveScriptOpts()}>
                  保存 script-opts
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Sub-tab 4: Taps */}
      {subTab === 'taps' && (
        <div class="stack">
          <div class="card stack">
            <h3 style={{ margin: 0 }}>已配置软件源 (Taps)</h3>
            {(data?.taps || []).map((t) => (
              <div key={t.id} class="card row between" style={{ background: '#11151e' }}>
                <div>
                  <div class="row">
                    <strong>{t.name}</strong>
                    <code class="small muted">{t.id}</code>
                    {t.official && <span class="badge ok">官方内置</span>}
                    {t.allowUnsigned && <span class="badge warn">允许未签名</span>}
                    {t.publicKeys && t.publicKeys.length > 0 && (
                      <span class="badge ok">{t.publicKeys.length} 把 Ed25519 公钥</span>
                    )}
                  </div>
                  <div class="small muted">{t.indexUrl}</div>
                </div>
                {!t.official && (
                  <button class="danger" disabled={busy} onClick={() => void removeTap(t.id)}>移除</button>
                )}
              </div>
            ))}
          </div>

          <div class="card stack">
            <h3 style={{ margin: 0 }}>添加第三方 Tap 源</h3>
            <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: '10px' }}>
              <input
                type="text"
                placeholder="Tap ID（小写字母/数字/短横线，如 community）"
                value={tapForm.id}
                onInput={(e) => setTapForm({ ...tapForm, id: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder="显示名称"
                value={tapForm.name}
                onInput={(e) => setTapForm({ ...tapForm, name: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder="HTTPS 索引基础地址（含 index.v1.json.gz & index.v1.sig.json）"
                style={{ gridColumn: '1 / -1' }}
                value={tapForm.indexUrl}
                onInput={(e) => setTapForm({ ...tapForm, indexUrl: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder="TOFU Ed25519 Key ID（如 tap-2026）"
                value={tapForm.keyId}
                onInput={(e) => setTapForm({ ...tapForm, keyId: (e.target as HTMLInputElement).value })}
              />
              <input
                type="text"
                placeholder="TOFU Ed25519 公钥 Hex（64 位十六进制）"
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
              <span>未提供公钥时，显式确认允许该第三方源跳过 Ed25519 验签（存在供应链风险）</span>
            </label>
            <div class="row">
              <button class="primary" disabled={busy || !tapForm.id.trim() || !tapForm.indexUrl.trim()} onClick={() => void addTap()}>
                添加 Tap 源
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Single-Confirmation Atomic ChangePlan Modal */}
      {pendingPlan && (
        <div
          style={{
            position: 'fixed',
            inset: 0,
            background: 'rgba(5, 8, 14, 0.78)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            padding: '16px',
            zIndex: 100,
          }}
        >
          <div class="card stack" style={{ maxWidth: '680px', width: '100%', maxHeight: '86vh', overflow: 'auto' }}>
            <div class="row between">
              <h3 style={{ margin: 0 }}>确认变更计划：{pendingPlan.title}</h3>
              <button disabled={busy} onClick={() => { setPendingPlan(null); setErrMsg(''); }}>取消</button>
            </div>

            {pendingPlan.resp.plan.warnings && pendingPlan.resp.plan.warnings.length > 0 && (
              <div class="banner stack" style={{ gap: '4px' }}>
                {pendingPlan.resp.plan.warnings.map((w, i) => <div key={i}>{w}</div>)}
              </div>
            )}

            {pendingPlan.resp.plan.recommendations && pendingPlan.resp.plan.recommendations.length > 0 && (
              <div class="card small" style={{ background: '#11151e' }}>
                推荐搭配安装（可选）：{pendingPlan.resp.plan.recommendations.join(', ')}
              </div>
            )}

            <div class="stack" style={{ gap: '6px' }}>
              {pendingPlan.resp.plan.actions.map((act, i) => {
                const a = actionLabel(act.kind);
                return (
                  <div key={`${act.packageId}-${i}`} class="card stack" style={{ background: '#11151e', gap: '4px' }}>
                    <div class="row between">
                      <div class="row">
                        <span class={a.cls}>{a.text}</span>
                        <strong>{act.packageId}</strong>
                        {act.version && <span class="small muted">v{act.version}</span>}
                        <span class="badge">{act.reason}</span>
                      </div>
                      <div class="row">
                        {(act.riskBadges || []).map((b) => {
                          const r = riskLabel(b);
                          return <span key={b} class={r.cls}>{r.text}</span>;
                        })}
                      </div>
                    </div>
                    {act.gatekeeperNotice && (
                      <div class="small" style={{ color: 'var(--warn)' }}>{act.gatekeeperNotice}</div>
                    )}
                  </div>
                );
              })}
            </div>

            {pendingPlan.resp.managedDiff && (
              <DiffView diff={pendingPlan.resp.managedDiff} title="managed.mpv.conf 变更预览" />
            )}

            {pendingPlan.resp.inputConfDiff && (
              <DiffView diff={pendingPlan.resp.inputConfDiff} title="input.conf 快捷键变更预览" />
            )}

            {pendingPlan.resp.previewOnly && !pendingPlan.req.removePackageId && !pendingPlan.req.togglePackageId && (
              <div class="banner small">
                当前处于离线精选预览模式（未连接到可用的 Ed25519 签名索引源），仅支持浏览变更计划。请先在「软件源 Taps」配置可访问的签名源后再执行安装。
              </div>
            )}

            {busy && storeProgress && (
              <div class="small muted">进度：[{storeProgress.step}] {storeProgress.detail}</div>
            )}

            {errMsg && (
              <div class="banner err small">{errMsg}</div>
            )}

            <div class="row between">
              <span class="small muted">
                执行前自动创建回滚快照并运行真实 mpv Dry-run 校验，任一步失败自动全量回滚。
              </span>
              <div class="row">
                <button disabled={busy} onClick={() => { setPendingPlan(null); setErrMsg(''); }}>取消</button>
                <button
                  class="primary"
                  disabled={busy || Boolean(pendingPlan.resp.expired) || (Boolean(pendingPlan.resp.previewOnly) && !pendingPlan.req.removePackageId && !pendingPlan.req.togglePackageId)}
                  onClick={() => void confirmApply()}
                >
                  {busy ? '执行中...' : '确认执行'}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
