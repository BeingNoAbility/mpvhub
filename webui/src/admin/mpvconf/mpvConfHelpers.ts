import { isZhLocale, type MessageKey } from '../../i18n';
import type { CASConflictPayload, FileRevision } from '../../shared/types';
import type { LanguagePreset } from './LanguagePresetCard';

export type { LanguagePreset };

export interface ChoiceOption {
  value: string;
  label: string;
  labelEn?: string;
  supported: boolean;
  unsupportedReason?: string;
  unsupportedReasonEn?: string;
}

export interface EnrichedOption {
  key: string;
  group: string;
  tier: 'basic' | 'standard';
  labelZh: string;
  labelEn: string;
  description: string;
  descriptionEn?: string;
  aliases?: string[];
  control: 'select' | 'bool' | 'number' | 'string';
  default: string;
  recommended?: string;
  min?: number;
  max?: number;
  step?: number;
  choices?: ChoiceOption[];
  livePreview: boolean;
  restartRequired: boolean;
  supportedByMpv: boolean;
  mpvDefault?: string;
  source: 'default' | 'user' | 'plugin' | 'managed';
  sourceLocation?: string;
  userLocation?: string;
  pluginSource?: string;
  pluginValue?: string;
  effectiveValue: string;
  userValue?: string;
  managedValue?: string;
  userAfterAnchor?: boolean;
}

export interface SnapshotMeta {
  id: string;
  reason: string;
  createdAt: number;
}

export interface DryRunResult {
  ok: boolean;
  exitCode: number;
  issues?: { severity: string; file?: string; line?: number; message: string }[];
}

export interface PreviewStatus {
  active: boolean;
  mode: 'none' | 'external' | 'sandbox';
  instanceId?: string;
  expectedHwdec?: string;
  hwdecCurrent?: string;
  hwdecFallback: boolean;
  deltaDrops3s: number;
  estimatedVfFps: number;
  voConfigured?: string;
  paused: boolean;
  telemetryGray: boolean;
  timePos: number;
  modifiedProps?: string[];
}

export interface MpvConfResp {
  env: { configDir: string; mpvBin: string; mpvFound: boolean; configSource: string };
  capabilities?: { version: string; versionLine?: string; optionCount: number };
  catalog: EnrichedOption[];
  managedState: { globalOptions: Record<string, string> };
  mpvConfRevision: FileRevision;
  managedRevision: FileRevision;
  languagePresets?: LanguagePreset[];
  snapshots?: SnapshotMeta[];
  preview: PreviewStatus;
}

export interface DynamicOpt {
  name: string;
  type: string;
  rawSpec: string;
  default?: string;
  deprecated?: boolean;
}

export interface StagedMpvConf {
  mpvConfDiff: string;
  managedDiff: string;
  stagedManagedText: string;
  dryRun?: DryRunResult;
}

export type MpvConfConflict = CASConflictPayload & {
  conflictFile?: string;
  actualMpvConfRevision?: FileRevision;
  actualManagedRevision?: FileRevision;
  diskDiffFromExpected?: string;
};

export interface DraftDelta {
  added: Array<{ key: string; next: string }>;
  modified: Array<{ key: string; prev: string; next: string }>;
  removed: Array<{ key: string; prev: string }>;
  total: number;
}

export const EMPTY_PREVIEW: PreviewStatus = {
  active: false,
  mode: 'none',
  hwdecFallback: false,
  deltaDrops3s: 0,
  estimatedVfFps: 0,
  paused: false,
  telemetryGray: true,
  timePos: 0,
};

export const GROUPS: { id: string; labelKey: MessageKey }[] = [
  { id: 'all', labelKey: 'mpvconf.group.all' },
  { id: 'video', labelKey: 'mpvconf.group.video' },
  { id: 'hwdec', labelKey: 'mpvconf.group.hwdec' },
  { id: 'sub', labelKey: 'mpvconf.group.sub' },
  { id: 'audio', labelKey: 'mpvconf.group.audio' },
  { id: 'cache', labelKey: 'mpvconf.group.cache' },
  { id: 'ui', labelKey: 'mpvconf.group.ui' },
];

export function resolveDetectedMpvVersion(version?: string, versionLine?: string): string {
  const trimmed = (version || '').trim();
  if (trimmed) return trimmed;
  const m = /^mpv\s+([A-Za-z0-9._+-]+)/i.exec((versionLine || '').trim());
  return m?.[1] || '';
}

export function cleanDraftOptions(raw: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (v.trim() !== '') out[k] = v;
  }
  return out;
}

export function formatChoiceLabel(c: ChoiceOption, locale: string, isSimple: boolean): string {
  const full = isZhLocale(locale) ? c.label || c.labelEn || c.value : c.labelEn || c.label || c.value;
  if (!isSimple) return full;
  const m = full.match(/\(([^)]+)\)/);
  if (m?.[1]) {
    return m[1].replace(/\s*\/\s*libplacebo/i, '').trim();
  }
  return full;
}

export function resolveFallbackValue(opt: EnrichedOption): string {
  return opt.userAfterAnchor && opt.userValue
    ? opt.userValue
    : opt.pluginValue || opt.userValue || opt.mpvDefault || opt.default || '';
}

export function computeDraftDelta(
  committed: Record<string, string>,
  cleanDraft: Record<string, string>,
): DraftDelta {
  const added: Array<{ key: string; next: string }> = [];
  const modified: Array<{ key: string; prev: string; next: string }> = [];
  const removed: Array<{ key: string; prev: string }> = [];
  const allKeys = Array.from(new Set([...Object.keys(committed), ...Object.keys(cleanDraft)])).sort();
  for (const k of allKeys) {
    const committedVal = committed[k];
    const draftVal = cleanDraft[k];
    if (committedVal === undefined && draftVal !== undefined) {
      added.push({ key: k, next: draftVal });
    } else if (committedVal !== undefined && draftVal === undefined) {
      removed.push({ key: k, prev: committedVal });
    } else if (committedVal !== undefined && draftVal !== undefined && committedVal !== draftVal) {
      modified.push({ key: k, prev: committedVal, next: draftVal });
    }
  }
  return { added, modified, removed, total: added.length + modified.length + removed.length };
}

export function copyTextWithFallback(text: string, onDone: () => void): void {
  const fallbackCopy = () => {
    const ta = document.createElement('textarea');
    ta.value = text;
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
    onDone();
  };
  if (navigator.clipboard?.writeText) {
    void navigator.clipboard.writeText(text).then(onDone).catch(fallbackCopy);
    return;
  }
  fallbackCopy();
}

export interface OptionCardMeta {
  hasDraft: boolean;
  curVal: string;
  hasUserVal: boolean;
  isPluginEffective: boolean;
  postAnchorDiffers: boolean;
  userLoc: string;
  sourceLabel: string;
  sourceClass: string;
  sliderVal: number;
  primaryLabel: string;
  desc: string;
  choices: ChoiceOption[];
  useSegSelect: boolean;
  controlInputId: string;
  hasDirectInput: boolean;
}

export function updateDynamicDraftOption(
  prev: Record<string, string>,
  name: string,
  val: string,
): Record<string, string> {
  const next = { ...prev };
  if (!val.trim()) delete next[name];
  else next[name] = val;
  return next;
}

export function collectRevertPreviewPatches(
  prevDraft: Record<string, string>,
  committed: Record<string, string>,
  catalogByKey: Record<string, EnrichedOption>,
): Array<[string, string]> {
  const patches: Array<[string, string]> = [];
  for (const key of new Set([...Object.keys(prevDraft), ...Object.keys(committed)])) {
    if (prevDraft[key] === committed[key]) continue;
    const opt = catalogByKey[key];
    if (!opt?.livePreview) continue;
    const committedVal = committed[key];
    const targetVal = committedVal !== undefined ? committedVal : resolveFallbackValue(opt);
    if (targetVal !== '') patches.push([key, targetVal]);
  }
  return patches;
}

export function filterMpvCatalog(
  catalog: EnrichedOption[],
  effectiveTier: 'basic' | 'standard' | 'all',
  group: string,
  query: string,
  isPro: boolean,
  modifiedOnly: boolean,
  draft: Record<string, string>,
): EnrichedOption[] {
  const q = query.trim().toLowerCase();
  return catalog.filter((opt) => {
    if (!isPro && !opt.supportedByMpv) return false;
    if (q === '' && effectiveTier === 'basic' && opt.tier !== 'basic') return false;
    if (group !== 'all' && opt.group !== group) return false;
    if (isPro && modifiedOnly && !(opt.key in draft)) return false;
    if (q === '') return true;
    return (
      opt.key.toLowerCase().includes(q) ||
      opt.labelZh.toLowerCase().includes(q) ||
      opt.labelEn.toLowerCase().includes(q) ||
      (opt.aliases || []).some((a) => a.toLowerCase().includes(q))
    );
  });
}

function resolveSourceBadge(opts: {
  opt: EnrichedOption;
  hasDraft: boolean;
  hasUserVal: boolean;
  isPluginEffective: boolean;
  shadowedByPostAnchor: boolean;
  postAnchorDiffers: boolean;
  userLoc: string;
  isPro: boolean;
  t: (key: MessageKey, params?: Record<string, string | number>) => string;
}): { sourceLabel: string; sourceClass: string } {
  const {
    opt,
    hasDraft,
    hasUserVal,
    isPluginEffective,
    shadowedByPostAnchor,
    postAnchorDiffers,
    userLoc,
    isPro,
    t,
  } = opts;
  if (postAnchorDiffers) {
    return {
      sourceLabel: isPro
        ? t('mpvconf.srcUserOverride', { loc: userLoc })
        : t('mpvconf.srcSimpleUserOverride'),
      sourceClass: 'badge warn',
    };
  }
  if (shadowedByPostAnchor) {
    return {
      sourceLabel: isPro ? t('mpvconf.srcUser', { loc: userLoc }).trim() : t('mpvconf.srcSimpleUser'),
      sourceClass: 'badge warn',
    };
  }
  if (hasDraft) {
    return {
      sourceLabel: isPro ? t('mpvconf.srcManaged') : t('mpvconf.srcSimpleManaged'),
      sourceClass: 'badge ok',
    };
  }
  if (isPluginEffective) {
    return {
      sourceLabel: t('mpvconf.srcPlugin', { plugin: opt.pluginSource || 'plugin' }),
      sourceClass: 'badge accent',
    };
  }
  if (hasUserVal) {
    return {
      sourceLabel: isPro ? t('mpvconf.srcUser', { loc: userLoc }).trim() : t('mpvconf.srcSimpleUser'),
      sourceClass: 'badge warn',
    };
  }
  return { sourceLabel: t('mpvconf.srcDefault'), sourceClass: 'badge' };
}

export function resolveOptionCardMeta(
  opt: EnrichedOption,
  draft: Record<string, string>,
  cleanDraft: Record<string, string>,
  locale: string,
  isPro: boolean,
  isSimple: boolean,
  t: (key: MessageKey, params?: Record<string, string | number>) => string,
): OptionCardMeta {
  const isZh = isZhLocale(locale);
  const rawDraftVal = draft[opt.key];
  const hasDraft = cleanDraft[opt.key] !== undefined;
  const fallbackVal = resolveFallbackValue(opt);
  const curVal =
    rawDraftVal !== undefined ? rawDraftVal : opt.source === 'managed' ? fallbackVal : opt.effectiveValue;
  const hasUserVal = Boolean(opt.userValue);
  const hasPluginVal = Boolean(opt.pluginValue);
  const isPluginEffective =
    !hasDraft &&
    (opt.source === 'plugin' || (opt.source === 'managed' && !opt.userAfterAnchor && hasPluginVal));
  const shadowedByPostAnchor = Boolean(opt.userAfterAnchor && hasDraft && hasUserVal);
  const postAnchorDiffers = Boolean(shadowedByPostAnchor && cleanDraft[opt.key] !== opt.userValue);
  const userLoc = opt.userLocation || opt.sourceLocation || 'mpv.conf';
  const { sourceLabel, sourceClass } = resolveSourceBadge({
    opt,
    hasDraft,
    hasUserVal,
    isPluginEffective,
    shadowedByPostAnchor,
    postAnchorDiffers,
    userLoc,
    isPro,
    t,
  });
  const parsedNum = Number(curVal);
  const sliderVal = curVal !== '' && Number.isFinite(parsedNum) ? parsedNum : (opt.min ?? 0);
  const primaryLabel = isZh ? opt.labelZh : opt.labelEn;
  const desc = isZh ? opt.description : opt.descriptionEn || '';
  const choices = opt.choices || [];
  const useSegSelect =
    opt.control === 'select' &&
    choices.length >= 2 &&
    choices.length <= 3 &&
    choices.some((c) => c.value === curVal) &&
    choices.every((c) => formatChoiceLabel(c, locale, isSimple).length <= 14);
  const controlInputId = `mpvopt-${opt.key.replace(/[^a-zA-Z0-9_-]/g, '_')}`;
  const hasDirectInput =
    opt.control === 'number' || opt.control === 'string' || (opt.control === 'select' && !useSegSelect);
  return {
    hasDraft,
    curVal,
    hasUserVal,
    isPluginEffective,
    postAnchorDiffers,
    userLoc,
    sourceLabel,
    sourceClass,
    sliderVal,
    primaryLabel,
    desc,
    choices,
    useSegSelect,
    controlInputId,
    hasDirectInput,
  };
}
