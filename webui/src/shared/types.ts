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

export function pickExtDisplayName(
  ext: { displayName: string; displayNameL10n?: Record<string, string> },
  locale: string,
): string {
  const l10n = ext.displayNameL10n;
  if (!l10n) return ext.displayName;
  const raw = (locale || '').trim();
  const norm = raw.toLowerCase().replace(/_/g, '-');
  if (!norm) return ext.displayName;
  const exact = l10n[raw];
  if (exact) return exact;
  for (const [k, v] of Object.entries(l10n)) {
    if (k.trim().toLowerCase().replace(/_/g, '-') === norm && v) return v;
  }
  const base = norm.split('-')[0];
  if (base) {
    if (l10n[base]) return l10n[base];
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase() === base && v) return v;
    }
  }
  if (norm.startsWith('zh')) {
    if (l10n['zh-CN']) return l10n['zh-CN'];
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase().startsWith('zh') && v) return v;
    }
  }
  if (base) {
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase().replace(/_/g, '-').split('-')[0] === base && v) return v;
    }
  }
  return ext.displayName;
}

export function pickShaderPackageName(
  pkg: { packageId: string; name?: string; l10n?: Record<string, { name?: string; summary?: string }> },
  locale: string,
): string {
  const fallback = (pkg.name && pkg.name.trim()) ? pkg.name : pkg.packageId;
  const l10n = pkg.l10n;
  if (!l10n) return fallback;
  const raw = (locale || '').trim();
  const norm = raw.toLowerCase().replace(/_/g, '-');
  if (!norm || norm === 'en' || norm.startsWith('en-')) return fallback;
  const exact = l10n[raw]?.name;
  if (exact) return exact;
  for (const [k, v] of Object.entries(l10n)) {
    if (k.trim().toLowerCase().replace(/_/g, '-') === norm && v?.name) return v.name;
  }
  const base = norm.split('-')[0];
  if (base) {
    const byBase = l10n[base]?.name;
    if (byBase) return byBase;
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase() === base && v?.name) return v.name;
    }
  }
  if (norm.startsWith('zh')) {
    if (l10n['zh-CN']?.name) return l10n['zh-CN'].name;
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase().startsWith('zh') && v?.name) return v.name;
    }
  }
  if (base) {
    for (const [k, v] of Object.entries(l10n)) {
      if (k.trim().toLowerCase().replace(/_/g, '-').split('-')[0] === base && v?.name) return v.name;
    }
  }
  return fallback;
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
  | 'bold'
  | 'italic'
  | 'underline'
  | 'strike'
  | 'code'
  | 'quote'
  | 'masked'
  | 'muted'
  | 'color'
  | 'size';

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
    const modParts = prefix ? prefix.split('+').map((s) => s.trim()).filter(Boolean) : [];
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
    .map((m) => MOD_DISPLAY_NAME[m] || (m.charAt(0).toUpperCase() + m.slice(1)));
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
  'Control', 'Alt', 'Shift', 'Meta', 'CapsLock', 'NumLock', 'ScrollLock',
  'AltGraph', 'OS', 'Fn', 'Super', 'Hyper',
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

export function eventToMpvKey(ev: KeyboardEvent): string | null {
  if (ev.key === 'Escape') return '__CANCEL__';
  if (MODIFIER_ONLY_KEYS.has(ev.key)) return null;
  const special: Record<string, string> = {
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
  const hasNonShiftMod = Boolean(ev.altKey || ev.ctrlKey || ev.metaKey);
  let key = special[ev.key] || '';
  let shiftedPunctuation = false;

  if (!key) {
    if (/^F([1-9]|1[0-2])$/.test(ev.key)) {
      key = ev.key;
    } else if (ev.key.length === 1 && ev.key >= '!' && ev.key <= '~') {
      // Prefer ev.key for printable ASCII so non-QWERTY layouts (AZERTY/Dvorak/QWERTZ)
      // and shifted punctuation (Shift+1 -> "!", Shift+/ -> "?", Shift+[ -> "{") record accurately.
      if (ev.key === ';') return null;
      if (ev.key === '#') {
        key = 'SHARP';
        if (ev.shiftKey) shiftedPunctuation = true;
      } else if (/^[a-zA-Z]$/.test(ev.key)) {
        key = ev.key.toLowerCase();
      } else if (/^[0-9]$/.test(ev.key)) {
        key = ev.key;
      } else {
        key = ev.key;
        if (ev.shiftKey) shiftedPunctuation = true;
      }
    } else if (hasNonShiftMod) {
      // macOS Option+key (e.g. Option+e -> "Dead", Option+a -> "å", Option+Space -> NBSP)
      // and Ctrl/Meta with non-Latin IME layouts fall back to physical ev.code.
      const code = ev.code || '';
      if (code.startsWith('Key') && code.length === 4) {
        key = code[3].toLowerCase();
      } else if (code.startsWith('Digit') && code.length === 6) {
        key = code[5];
      } else if (code === 'Space') {
        key = 'SPACE';
      } else if (CODE_PUNCT_FALLBACK[code]) {
        key = CODE_PUNCT_FALLBACK[code];
      } else {
        return null;
      }
    } else {
      return null;
    }
  }

  const mods: string[] = [];
  if (ev.ctrlKey) mods.push('Ctrl');
  if (ev.altKey) mods.push('Alt');
  if (ev.shiftKey && !shiftedPunctuation) mods.push('Shift');
  if (ev.metaKey) mods.push('Meta');
  return mods.length > 0 ? `${mods.join('+')}+${key}` : key;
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
