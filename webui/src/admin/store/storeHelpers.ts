import { type MessageKey, pickLocalizedField, translate } from '../../i18n';
import {
  type ExtensionDecl,
  type FieldGroupSpec,
  type FileRevision,
  normalizeKeyToken,
  type PublicInstance,
  pickShaderPackageName,
  type ShaderEntry,
  type ShaderPreset,
  type UnifiedFieldSpec,
} from '../../shared/types';

export type StoreSubTab = 'catalog' | 'recipes' | 'installed' | 'taps';
export type PluginOptTab = 'ext' | 'settings' | 'shortcuts';
export type PackageL10n = { name?: string; summary?: string };

export interface StoreEnv {
  activeTapId?: string;
  previewOnly?: boolean;
  expired?: boolean;
  os?: string;
  arch?: string;
  mpvVersion?: string;
}

export interface BindingConflict {
  source: 'plugin' | 'user-input-conf';
  owner: string;
  key: string;
  command?: string;
}

export interface ResolvedPluginBinding {
  pluginId: string;
  source?: 'input-binding' | 'script-opt';
  optionKey?: string;
  scriptOptsName?: string;
  command: string;
  defaultKey: string;
  effectiveKey: string;
  disabled: boolean;
  overridden: boolean;
  mode: 'press' | 'hold';
  comment?: string;
  l10n?: Record<string, { comment?: string }>;
  conflicts?: BindingConflict[];
}

export interface KeybindingsResponse {
  packageId?: string;
  bindings: ResolvedPluginBinding[];
  occupied: Record<string, BindingConflict[]>;
  inputConfDiff?: string;
}

export interface ExtensionSpec {
  protocol: string;
  configFile?: string;
  configMode?: string;
  adminEntry?: { kind: 'binary' | 'python'; path: string };
}

export interface PackageManifest {
  schemaVersion?: number;
  id: string;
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
  conflicts?: string[];
  recommends?: string[];
  shaders?: ShaderEntry[];
  shaderPresets?: ShaderPreset[];
  scriptOptsName?: string;
  optionsSchema?: UnifiedFieldSpec[];
  inputBindings?: unknown[];
  capabilities?: string[];
  scanFindings?: Array<{ file: string; line?: number; rule: string; capability: string; snippet?: string }>;
  provenance?: {
    sourceRepo: string;
    sourceCommit: string;
    sourceTag?: string;
    builtBy: string;
    attestationUrl?: string;
  };
  extension?: ExtensionSpec;
  artifacts?: Array<{ os?: string; arch?: string; format?: string; url?: string; sha256?: string }>;
}

export interface LockedPackage {
  id: string;
  name?: string;
  l10n?: Record<string, PackageL10n>;
  version: string;
  sourceId?: string;
  status: 'enabled' | 'disabled';
  installReason: string;
  requiredBy?: string[];
  provides?: string[];
  capabilities?: string[];
  shaders?: ShaderEntry[];
  shaderPresets?: ShaderPreset[];
  files: Array<{ path: string; sha256: string; kind: string }>;
  scriptOptsName?: string;
  optionsSchema?: UnifiedFieldSpec[];
  inputBindings?: unknown[];
  extension?: ExtensionSpec;
}

export interface StorePlanRequest {
  tapId?: string;
  packages?: string[];
  recipeId?: string;
  shareCode?: string;
  upgradeAll?: boolean;
  removePackageId?: string;
  togglePackageId?: string;
  toggleEnabled?: boolean;
}

export interface ScriptOptsForm {
  packageId: string;
  scriptOptsName: string;
  confPath: string;
  fileRevision: FileRevision;
  hasSecrets?: boolean;
  groups?: FieldGroupSpec[];
  fields: (UnifiedFieldSpec & { value: string })[];
  liveUpdatedWindows?: number;
  secretSavedRequiresRestart?: boolean;
}

export interface PluginOptSession {
  form: ScriptOptsForm;
  kb: KeybindingsResponse | null;
  tab: PluginOptTab;
  openSeq: number;
}

export interface StoreProgress {
  step: string;
  detail: string;
}

interface ConfigurableLike {
  extension?: unknown;
  scriptOptsName?: string;
  optionsSchema?: unknown[];
  inputBindings?: unknown[];
}

export function hasConfigurableOptions(
  lp: ConfigurableLike & { files?: Array<{ kind?: string }> },
  pkgMeta?: ConfigurableLike & { category?: string },
): boolean {
  if (lp.extension || pkgMeta?.extension) return true;
  if (lp.scriptOptsName || pkgMeta?.scriptOptsName) return true;
  if (
    (lp.optionsSchema && lp.optionsSchema.length > 0) ||
    (pkgMeta?.optionsSchema && pkgMeta.optionsSchema.length > 0)
  ) {
    return true;
  }
  if (
    (lp.inputBindings && lp.inputBindings.length > 0) ||
    (pkgMeta?.inputBindings && pkgMeta.inputBindings.length > 0)
  ) {
    return true;
  }
  const isPureAsset =
    pkgMeta?.category === 'shader' ||
    pkgMeta?.category === 'font' ||
    Boolean(
      lp.files &&
        lp.files.length > 0 &&
        lp.files.every((f) => f.kind === 'shader' || f.kind === 'font' || f.kind === 'doc'),
    );
  return !isPureAsset;
}

const STORE_TAP_STORAGE_KEY = 'mpvhub_store_tap_v1';

export function readStoredTapId(): string {
  try {
    const saved = window.sessionStorage.getItem(STORE_TAP_STORAGE_KEY);
    if (saved?.trim()) return saved.trim();
  } catch {
    /* ignore */
  }
  return 'official';
}

export function writeStoredTapId(tapId: string): void {
  try {
    window.sessionStorage.setItem(STORE_TAP_STORAGE_KEY, tapId);
  } catch {
    /* ignore */
  }
}

export function hasInstallableArtifact(pkg: PackageManifest, osName?: string, archName?: string): boolean {
  const arts = pkg.artifacts || [];
  if (arts.length === 0) return false;
  return arts.some((a) => {
    const osMatch = !a.os || a.os === 'any' || !osName || a.os === osName;
    const archMatch = !a.arch || a.arch === 'any' || !archName || a.arch === archName;
    return osMatch && archMatch && Boolean(a.url && a.sha256);
  });
}

export function pickPkgText(pkg: PackageManifest, locale: string): { name: string; summary: string } {
  return {
    name: pickLocalizedField(pkg.name, pkg.l10n, 'name', locale),
    summary: pickLocalizedField(pkg.summary, pkg.l10n, 'summary', locale),
  };
}

export function pickLockedName(
  lp: LockedPackage | undefined,
  pkgMeta: PackageManifest | undefined,
  fallbackId: string,
  locale: string,
): string {
  if (pkgMeta) return pickPkgText(pkgMeta, locale).name;
  if (lp?.name || lp?.l10n) {
    return pickShaderPackageName({ packageId: lp.id, name: lp.name, l10n: lp.l10n }, locale);
  }
  return fallbackId;
}

const CAPABILITY_BADGES: Record<string, { key: MessageKey; cls: string }> = {
  'native-binary': { key: 'store.capNativeBinary', cls: 'badge err' },
  'dynamic-code': { key: 'store.capDynamicCode', cls: 'badge err' },
  subprocess: { key: 'store.capSubprocess', cls: 'badge warn' },
  network: { key: 'store.capNetwork', cls: 'badge warn' },
  'fs-write': { key: 'store.capFsWrite', cls: 'badge warn' },
};

export function capabilityLabel(cap: string): { text: string; cls: string } {
  const badge = CAPABILITY_BADGES[cap];
  return badge ? { text: translate(badge.key), cls: badge.cls } : { text: cap, cls: 'badge' };
}

export function formatCacheAge(cachedAtSec?: number): string {
  if (!cachedAtSec) return '';
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - cachedAtSec);
  if (diff < 60) return translate('store.ageSec', { n: diff });
  const mins = Math.floor(diff / 60);
  return mins < 60
    ? translate('store.ageMin', { n: mins })
    : translate('store.ageHr', { n: Math.floor(mins / 60) });
}

export function cleanBindingLabel(b: ResolvedPluginBinding, locale: string): string {
  const raw = pickLocalizedField(b.comment || b.command, b.l10n, 'comment', locale);
  return raw
    .replace(/^!\s*/, '')
    .replace(/^menu:\s*/i, '')
    .trim();
}

const parseLooseSemVer = (raw: string): [number, number, number] | null => {
  const m = /^(\d+)\.(\d+)(?:\.(\d+))?/.exec(raw.trim().replace(/^v/i, ''));
  return m ? [Number(m[1]), Number(m[2]), Number(m[3] ?? 0)] : null;
};

export function compareSemVer(a: string, b: string): number {
  const pa = parseLooseSemVer(a);
  const pb = parseLooseSemVer(b);
  if (!pa || !pb) return 0;
  return Math.sign(pa[0] - pb[0] || pa[1] - pb[1] || pa[2] - pb[2]);
}

export function isMpvTooOldForPackage(pkg: PackageManifest, mpvVersion?: string): boolean {
  const minVer = pkg.minMpvVersion?.trim();
  const curVer = mpvVersion?.trim();
  return Boolean(minVer && curVer && compareSemVer(curVer, minVer) < 0);
}

export function isNewerSemVer(candidate: string, installed: string): boolean {
  const parse = (v: string) => {
    const core = v.trim().replace(/^v/, '').split('+')[0] ?? '';
    const [nums = '', pre = ''] = core.split('-');
    const [maj = 0, min = 0, pat = 0] = nums.split('.').map((n) => parseInt(n, 10) || 0);
    return { maj, min, pat, pre };
  };
  const a = parse(candidate);
  const b = parse(installed);
  if (a.maj !== b.maj) return a.maj > b.maj;
  if (a.min !== b.min) return a.min > b.min;
  if (a.pat !== b.pat) return a.pat > b.pat;
  if (a.pre === b.pre) return false;
  return !a.pre ? true : !b.pre ? false : a.pre > b.pre;
}

export function findLiveExtension(
  pkgId: string,
  instances: PublicInstance[],
  activeInstance: PublicInstance | null,
): { instanceId: string; ext: ExtensionDecl } | null {
  const ordered = activeInstance
    ? [activeInstance, ...instances.filter((i) => i.instanceId !== activeInstance.instanceId)]
    : instances;
  for (const inst of ordered) {
    const ext = (inst.extensions || []).find((e) => e.pluginId === pkgId && e.capabilities?.adminSchema);
    if (ext) return { instanceId: inst.instanceId, ext };
  }
  return null;
}

export function isSameExtensionConf(lp: LockedPackage | undefined, scriptOptsName: string): boolean {
  return Boolean(
    lp?.extension?.configFile &&
      scriptOptsName &&
      lp.extension.configFile === `script-opts/${scriptOptsName}.conf`,
  );
}

export function buildOfflineExtensionDecl(
  lp: LockedPackage | undefined,
  packageId: string,
  displayName: string,
): ExtensionDecl | null {
  if (!lp?.extension) return null;
  return {
    protocolVersion: lp.extension.protocol || 'ext-v1',
    pluginId: packageId,
    displayName,
    configFile: lp.extension.configFile,
    configMode: lp.extension.configMode === '0600' ? '0600' : '0644',
    capabilities: {
      adminSchema: true,
      adminSave: Boolean(lp.extension.configFile),
      adminAction: true,
      adminTune: false,
    },
  };
}

export function collectScriptOptsDelta(
  optForm: ScriptOptsForm,
  optDraft: Record<string, string>,
  optSavedDraft: Record<string, string>,
  optClearSecrets: Record<string, boolean>,
): { changedUpdates: Record<string, string>; clearList: string[] } {
  const clearList = Object.entries(optClearSecrets)
    .filter(([, on]) => on)
    .map(([k]) => k);
  const secretKeys = new Set((optForm.fields || []).filter((f) => f.type === 'secret').map((f) => f.key));
  const changedUpdates: Record<string, string> = {};
  for (const [k, v] of Object.entries(optDraft)) {
    if (secretKeys.has(k)) {
      if (v.trim() !== '') changedUpdates[k] = v;
    } else if (!Object.hasOwn(optSavedDraft, k) || optSavedDraft[k] !== v) {
      changedUpdates[k] = v;
    }
  }
  return { changedUpdates, clearList };
}

export function buildOptDraft(form: ScriptOptsForm): Record<string, string> {
  return Object.fromEntries(
    (form.fields || []).map((f) => [f.key, f.type === 'secret' ? '' : String(f.value ?? f.default ?? '')]),
  );
}

export function buildKbDraft(
  res: KeybindingsResponse | null,
): Record<string, { key: string; disabled: boolean }> {
  return Object.fromEntries(
    (res?.bindings || []).map((b) => [
      b.command,
      { key: b.effectiveKey || b.defaultKey, disabled: b.disabled },
    ]),
  );
}

export function collectKeybindingOverrides(
  kbData: KeybindingsResponse,
  kbDraft: Record<string, { key: string; disabled: boolean }>,
): Record<string, { key?: string; disabled?: boolean }> {
  const overrides: Record<string, { key?: string; disabled?: boolean }> = {};
  for (const b of kbData.bindings || []) {
    const d = kbDraft[b.command];
    if (!d) continue;
    if (d.disabled) overrides[b.command] = { disabled: true };
    else if (d.key.trim() && normalizeKeyToken(d.key) !== normalizeKeyToken(b.defaultKey)) {
      overrides[b.command] = { key: d.key.trim(), disabled: false };
    }
  }
  return overrides;
}
