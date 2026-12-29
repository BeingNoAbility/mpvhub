export interface ExtensionCapabilities {
  adminSchema?: boolean;
  adminTune?: boolean;
  adminSave?: boolean;
  adminAction?: boolean;
  companionManifest?: boolean;
  companionState?: boolean;
  companionTune?: boolean;
  companionAction?: boolean;
  events?: boolean;
}

export interface ExtensionDecl {
  protocolVersion: string;
  pluginId: string;
  displayName: string;
  displayNameL10n?: Record<string, string>;
  configFile?: string;
  configMode?: '0600' | '0644';
  capabilities: ExtensionCapabilities;
  allowedCompanionRoutes?: string[];
}

export interface CompanionExtensionDecl {
  protocolVersion: string;
  pluginId: string;
  displayName: string;
  displayNameL10n?: Record<string, string>;
  companionManifest?: boolean;
  companionState?: boolean;
  companionTune?: boolean;
  companionAction?: boolean;
  events?: boolean;
  allowedCompanionRoutes?: string[];
}

function findLocaleEntry<T>(
  map: Record<string, T>,
  raw: string,
  norm: string,
  extract: (v: T | undefined) => string | undefined,
): string | undefined {
  const exact = extract(map[raw]);
  if (exact) return exact;
  for (const [k, v] of Object.entries(map)) {
    if (k.trim().toLowerCase().replace(/_/g, '-') === norm) {
      const val = extract(v);
      if (val) return val;
    }
  }
  const base = norm.split('-')[0];
  if (base) {
    const byBase = extract(map[base]);
    if (byBase) return byBase;
    for (const [k, v] of Object.entries(map)) {
      if (k.trim().toLowerCase() === base) {
        const val = extract(v);
        if (val) return val;
      }
    }
  }
  return undefined;
}

function findMatchingLocaleValue<T>(
  map: Record<string, T>,
  pred: (normKey: string) => boolean,
  extract: (v: T | undefined) => string | undefined,
): string | undefined {
  for (const [k, v] of Object.entries(map)) {
    if (pred(k.trim().toLowerCase().replace(/_/g, '-'))) {
      const val = extract(v);
      if (val) return val;
    }
  }
  return undefined;
}

export function lookupLocaleMapValue<T>(
  map: Record<string, T> | undefined,
  locale: string,
  extract: (v: T | undefined) => string | undefined,
  skipEnglish = false,
): string | undefined {
  if (!map) return undefined;
  const raw = (locale || '').trim();
  const norm = raw.toLowerCase().replace(/_/g, '-');
  if (!norm || (skipEnglish && (norm === 'en' || norm.startsWith('en-')))) return undefined;
  const direct = findLocaleEntry(map, raw, norm, extract);
  if (direct) return direct;
  if (norm.startsWith('zh')) {
    const zhVal = extract(map['zh-CN']) ?? findMatchingLocaleValue(map, (k) => k.startsWith('zh'), extract);
    if (zhVal) return zhVal;
  }
  const base = norm.split('-')[0];
  if (!base) return undefined;
  return findMatchingLocaleValue(map, (k) => k.split('-')[0] === base, extract);
}

export function pickExtDisplayName(
  ext: { displayName: string; displayNameL10n?: Record<string, string> },
  locale: string,
): string {
  return lookupLocaleMapValue(ext.displayNameL10n, locale, (v) => v || undefined) ?? ext.displayName;
}

export function pickShaderPackageName(
  pkg: { packageId: string; name?: string; l10n?: Record<string, { name?: string; summary?: string }> },
  locale: string,
): string {
  const fallback = pkg.name?.trim() ? pkg.name : pkg.packageId;
  return lookupLocaleMapValue(pkg.l10n, locale, (v) => v?.name || undefined, true) ?? fallback;
}

export function handleTabListKeyDown(
  e: KeyboardEvent,
  ids: readonly string[],
  currentId: string,
  onSelect: (id: string) => void,
): void {
  if (ids.length < 2) return;
  const idx = ids.indexOf(currentId);
  if (idx < 0) return;
  let nextIdx = -1;
  if (e.key === 'ArrowRight') nextIdx = (idx + 1) % ids.length;
  else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + ids.length) % ids.length;
  else if (e.key === 'Home') nextIdx = 0;
  else if (e.key === 'End') nextIdx = ids.length - 1;
  if (nextIdx < 0) return;
  e.preventDefault();
  const nextId = ids[nextIdx];
  if (nextId === undefined) return;
  onSelect(nextId);
  const listEl = (e.currentTarget as HTMLElement | null)?.closest?.('[role="tablist"]');
  const tabs = listEl?.querySelectorAll<HTMLElement>('[role="tab"]');
  tabs?.[nextIdx]?.focus();
}

export interface PublicInstance {
  instanceId: string;
  role: string;
  mpvPid: number;
  mediaTitle: string;
  displayName: string;
  extensions?: ExtensionDecl[];
  startedAt: number;
}

export interface CompanionPublicInstance {
  instanceId: string;
  mpvPid: number;
  mediaTitle: string;
  displayName: string;
  extensions?: CompanionExtensionDecl[];
  startedAt: number;
}

export interface FileRevision {
  path: string;
  exists: boolean;
  mtimeUnixMilli: number;
  sha256: string;
}

export interface CASConflictPayload {
  expectedRevision: FileRevision;
  actualRevision: FileRevision;
  currentDiskText: string;
  diskDiffFromExpected?: string;
  secretsRedacted?: boolean;
}

export interface SecretFieldState {
  configured: boolean;
  source?: 'file' | 'env';
  maskedHint?: string;
}

export interface OptionChoiceL10n {
  label?: string;
}

export interface OptionChoice {
  value: string | number;
  label: string;
  l10n?: Record<string, OptionChoiceL10n>;
}

export function normalizeOptionChoice(opt: string | OptionChoice): OptionChoice {
  if (typeof opt === 'string') {
    return { value: opt, label: opt };
  }
  return { value: opt.value, label: opt.label || String(opt.value), l10n: opt.l10n };
}

export interface FieldL10n {
  label?: string;
  description?: string;
  placeholder?: string;
}

export interface FieldGroupL10n {
  label?: string;
  description?: string;
}

export interface FieldGroupSpec {
  id: string;
  label: string;
  description?: string;
  collapsible?: boolean;
  l10n?: Record<string, FieldGroupL10n>;
}

export interface UnifiedFieldSpec {
  key: string;
  group?: string;
  label: string;
  description?: string;
  placeholder?: string;
  type: string; // bool | number | range | string | secret | color | select | tags | keybinding
  default?: unknown;
  min?: number;
  max?: number;
  step?: number;
  unit?: string;
  live?: boolean;
  readonly?: boolean;
  options?: (string | OptionChoice)[];
  l10n?: Record<string, FieldL10n>;
  source?: string;
  secretState?: SecretFieldState;
}

export interface ShaderWhen {
  minHeight?: number;
  maxHeight?: number;
}

export interface ShaderEntry {
  path: string;
  stage: string;
  order?: number;
  when?: ShaderWhen;
}

export interface ShaderPreset {
  id: string;
  label: string;
  l10n?: Record<string, { label?: string }>;
  default?: boolean;
  when?: ShaderWhen;
  shaders: ShaderEntry[];
}

export interface ShaderPackageSummary {
  packageId: string;
  name?: string;
  l10n?: Record<string, { name?: string; summary?: string }>;
  activePreset: string;
  hasPresets: boolean;
  hasWhen?: boolean;
  presets?: ShaderPreset[];
}

export type CompanionShaderPackage = ShaderPackageSummary;

export interface EmptyStateAction {
  label: string;
  switchToTabId?: string;
  targetId?: string;
  actionId?: string;
}

export interface EmptyState {
  kind?: 'empty' | 'unlinked' | 'ambiguous';
  title?: string;
  message: string;
  action?: EmptyStateAction;
}

export type RichTextStyle =
  'bold' | 'italic' | 'underline' | 'strike' | 'code' | 'quote' | 'masked' | 'muted' | 'color' | 'size';

export interface RichTextNode {
  kind: 'text' | 'link' | 'image' | 'styled';
  text?: string;
  url?: string;
  alt?: string;
  style?: RichTextStyle | string;
  value?: string;
  children?: RichTextNode[];
}

export interface RichText {
  nodes: RichTextNode[];
}

export {
  eventToMpvKey,
  formatMpvKeyDisplay,
  getMpvKeyWarning,
  MPV_QUICK_PICK_KEYS,
  type MpvKeyWarningCode,
  type MpvQuickPickKey,
  normalizeKeyToken,
  shouldShowKeyDisplayHint,
} from './mpvKeys';

export function formatTime(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '00:00';
  const s = Math.floor(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  const mm = String(m).padStart(2, '0');
  const rr = String(r).padStart(2, '0');
  return h > 0 ? `${h}:${mm}:${rr}` : `${mm}:${rr}`;
}

export function formatUnixTs(ts: number): string {
  if (!Number.isFinite(ts) || !ts) return '';
  const ms = Math.abs(ts) >= 1e11 ? ts : ts * 1000;
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return '';
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}
