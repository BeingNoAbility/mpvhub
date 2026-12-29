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

function splitMpvKeyParts(raw: string): { modParts: string[]; last: string } | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  if (trimmed === '+') return { modParts: [], last: '+' };
  if (trimmed.endsWith('++')) {
    const prefix = trimmed.slice(0, -2);
    const modParts = prefix
      ? prefix
          .split('+')
          .map((s) => s.trim())
          .filter(Boolean)
      : [];
    return { modParts, last: '+' };
  }
  const parts = trimmed.split('+').map((s) => s.trim());
  const last = parts[parts.length - 1] || '';
  if (!last) return null;
  const modParts = parts.slice(0, -1).filter(Boolean);
  return { modParts, last };
}

export function normalizeKeyToken(k: string): string {
  const parsed = splitMpvKeyParts(k);
  if (!parsed) return k.trim().toLowerCase();
  const modSet = new Set<string>();
  for (const m of parsed.modParts) {
    modSet.add(m.toLowerCase());
  }
  let last = parsed.last;
  if (/^[A-Z]$/.test(last)) {
    modSet.add('shift');
    last = last.toLowerCase();
  } else {
    last = last.toLowerCase();
  }
  if (modSet.size === 0) return last;
  const mods = Array.from(modSet).sort();
  return [...mods, last].join('+');
}

const MOD_DISPLAY_ORDER: Record<string, number> = {
  ctrl: 0,
  alt: 1,
  shift: 2,
  meta: 3,
};

const MOD_DISPLAY_NAME: Record<string, string> = {
  ctrl: 'Ctrl',
  alt: 'Alt',
  shift: 'Shift',
  meta: 'Meta',
};

/**
 * Formats an mpv key token for friendly UI display:
 * - Expands single uppercase letters into explicit Shift+ (e.g. "D" -> "Shift+D", "Alt+J" -> "Alt+Shift+J")
 * - Normalizes "Shift+d" -> "Shift+D", "Alt+Shift+j" -> "Alt+Shift+J"
 * - Keeps unshifted lowercase letters lowercase ("j", "Alt+j") so users can distinguish j vs Shift+J at a glance
 */
export function formatMpvKeyDisplay(k: string): string {
  const raw = k.trim();
  if (!raw) return '';
  const parsed = splitMpvKeyParts(raw);
  if (!parsed) return raw;
  const modSet = new Set<string>();
  for (const m of parsed.modParts) {
    modSet.add(m.toLowerCase());
  }
  let last = parsed.last;
  if (/^[A-Z]$/.test(last)) {
    modSet.add('shift');
  } else if (/^[a-z]$/.test(last) && modSet.has('shift')) {
    last = last.toUpperCase();
  }
  const mods = Array.from(modSet)
    .sort((a, b) => {
      const oa = MOD_DISPLAY_ORDER[a] ?? 99;
      const ob = MOD_DISPLAY_ORDER[b] ?? 99;
      return oa !== ob ? oa - ob : a.localeCompare(b);
    })
    .map((m) => MOD_DISPLAY_NAME[m] || m.charAt(0).toUpperCase() + m.slice(1));
  return mods.length > 0 ? `${mods.join('+')}+${last}` : last;
}

/**
 * Returns true only when the normalized display representation adds real meaning
 * beyond trivial letter-casing differences (e.g. "Alt+C" -> "Alt+Shift+C", "D" -> "Shift+D",
 * or reordered modifiers), avoiding redundant badges next to inputs like "Alt+Shift+c".
 */
export function shouldShowKeyDisplayHint(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return false;
  const display = formatMpvKeyDisplay(trimmed);
  return Boolean(display) && display.toLowerCase() !== trimmed.toLowerCase();
}

const MODIFIER_ONLY_KEYS = new Set([
  'Control',
  'Alt',
  'Shift',
  'Meta',
  'CapsLock',
  'NumLock',
  'ScrollLock',
  'AltGraph',
  'OS',
  'Fn',
  'Super',
  'Hyper',
]);

const CODE_PUNCT_FALLBACK: Record<string, string> = {
  Minus: '-',
  Equal: '=',
  BracketLeft: '[',
  BracketRight: ']',
  Backslash: '\\',
  Quote: "'",
  Backquote: '`',
  Comma: ',',
  Period: '.',
  Slash: '/',
};

const SPECIAL_MPV_KEYS: Record<string, string> = {
  ' ': 'SPACE',
  ArrowRight: 'RIGHT',
  ArrowLeft: 'LEFT',
  ArrowUp: 'UP',
  ArrowDown: 'DOWN',
  Enter: 'ENTER',
  Tab: 'TAB',
  Backspace: 'BS',
  Delete: 'DEL',
  Home: 'HOME',
  End: 'END',
  PageUp: 'PGUP',
  PageDown: 'PGDWN',
  Insert: 'INS',
};

function resolvePrintableMpvKey(ev: KeyboardEvent): { key: string; shiftedPunctuation: boolean } | null {
  if (ev.key === ';') return null;
  if (ev.key === '#') return { key: 'SHARP', shiftedPunctuation: ev.shiftKey };
  if (/^[a-zA-Z]$/.test(ev.key)) return { key: ev.key.toLowerCase(), shiftedPunctuation: false };
  if (/^[0-9]$/.test(ev.key)) return { key: ev.key, shiftedPunctuation: false };
  return { key: ev.key, shiftedPunctuation: ev.shiftKey };
}

function resolveCodeFallbackMpvKey(code: string): string | null {
  if (code.startsWith('Key') && code.length === 4) return code.slice(3).toLowerCase();
  if (code.startsWith('Digit') && code.length === 6) return code.slice(5);
  if (code === 'Space') return 'SPACE';
  return CODE_PUNCT_FALLBACK[code] ?? null;
}

function resolveBaseMpvKey(ev: KeyboardEvent): { key: string; shiftedPunctuation: boolean } | null {
  const special = SPECIAL_MPV_KEYS[ev.key];
  if (special) return { key: special, shiftedPunctuation: false };
  if (/^F([1-9]|1[0-2])$/.test(ev.key)) return { key: ev.key, shiftedPunctuation: false };
  if (ev.key.length === 1 && ev.key >= '!' && ev.key <= '~') return resolvePrintableMpvKey(ev);
  if (ev.altKey || ev.ctrlKey || ev.metaKey) {
    const fallbackKey = resolveCodeFallbackMpvKey(ev.code || '');
    return fallbackKey ? { key: fallbackKey, shiftedPunctuation: false } : null;
  }
  return null;
}

export function eventToMpvKey(ev: KeyboardEvent): string | null {
  if (ev.key === 'Escape') return '__CANCEL__';
  if (MODIFIER_ONLY_KEYS.has(ev.key)) return null;
  const resolved = resolveBaseMpvKey(ev);
  if (!resolved) return null;

  const mods: string[] = [];
  if (ev.ctrlKey) mods.push('Ctrl');
  if (ev.altKey) mods.push('Alt');
  if (ev.shiftKey && !resolved.shiftedPunctuation) mods.push('Shift');
  if (ev.metaKey) mods.push('Meta');
  return mods.length > 0 ? `${mods.join('+')}+${resolved.key}` : resolved.key;
}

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
  if (!ts) return '';
  const d = new Date(ts * 1000);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}
