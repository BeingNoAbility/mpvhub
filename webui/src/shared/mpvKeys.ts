export const MPV_QUICK_PICK_KEYS = [
  'ESC',
  'MBTN_LEFT_DBL',
  'MBTN_RIGHT',
  'WHEEL_UP',
  'WHEEL_DOWN',
  'PLAY',
  'NEXT',
  'PREV',
] as const;

export type MpvQuickPickKey = (typeof MPV_QUICK_PICK_KEYS)[number];
export type MpvKeyWarningCode = 'shift_space' | 'shift_digit';

const LEGACY_KEY_ALIASES: Record<string, string> = {
  mouse_btn0: 'mbtn_left',
  mouse_btn1: 'mbtn_mid',
  mouse_btn2: 'mbtn_right',
  mouse_btn0_dbl: 'mbtn_left_dbl',
  mouse_btn1_dbl: 'mbtn_mid_dbl',
  mouse_btn2_dbl: 'mbtn_right_dbl',
  mouse_btn3: 'wheel_up',
  mouse_btn4: 'wheel_down',
  mouse_btn5: 'wheel_left',
  mouse_btn6: 'wheel_right',
  axis_up: 'wheel_up',
  axis_down: 'wheel_down',
  axis_left: 'wheel_left',
  axis_right: 'wheel_right',
  '#': 'sharp',
};

const MOD_DISPLAY_ORDER: Record<string, number> = { ctrl: 0, alt: 1, shift: 2, meta: 3 };
const MOD_DISPLAY_NAME: Record<string, string> = { ctrl: 'Ctrl', alt: 'Alt', shift: 'Shift', meta: 'Meta' };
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

function splitMpvChord(raw: string): string[] {
  const s = raw.trim();
  if (!s) return [];
  const steps: string[] = [];
  let cur = '';
  for (let i = 0; i < s.length; i++) {
    const ch = s[i];
    const trailingModPlus = cur.length >= 2 && cur.endsWith('+') && !cur.endsWith('++');
    if (ch === '-' && cur !== '' && !trailingModPlus && i + 1 < s.length) {
      steps.push(cur);
      cur = '';
    } else {
      cur += ch;
    }
  }
  if (cur) steps.push(cur);
  return steps;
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
  return last ? { modParts: parts.slice(0, -1).filter(Boolean), last } : null;
}

function normalizeSingleKeyToken(raw: string): string {
  const parsed = splitMpvKeyParts(raw);
  if (!parsed) return raw.trim().toLowerCase();
  const modSet = new Set(parsed.modParts.map((m) => m.toLowerCase()));
  let last = parsed.last;
  if (/^[A-Z]$/.test(last)) {
    modSet.add('shift');
    last = last.toLowerCase();
  } else {
    last = last.toLowerCase();
    last = LEGACY_KEY_ALIASES[last] ?? last;
  }
  return modSet.size === 0 ? last : [...Array.from(modSet).sort(), last].join('+');
}

export function normalizeKeyToken(k: string): string {
  return splitMpvChord(k).map(normalizeSingleKeyToken).join('-');
}

function formatSingleKeyDisplay(raw: string): string {
  const parsed = splitMpvKeyParts(raw);
  if (!parsed) return raw;
  const modSet = new Set(parsed.modParts.map((m) => m.toLowerCase()));
  let last = parsed.last === '#' ? 'SHARP' : parsed.last;
  if (/^[A-Z]$/.test(last)) modSet.add('shift');
  else if (/^[a-z]$/.test(last) && modSet.has('shift')) last = last.toUpperCase();
  const mods = Array.from(modSet)
    .sort((a, b) => (MOD_DISPLAY_ORDER[a] ?? 99) - (MOD_DISPLAY_ORDER[b] ?? 99) || a.localeCompare(b))
    .map((m) => MOD_DISPLAY_NAME[m] || m.charAt(0).toUpperCase() + m.slice(1));
  return mods.length > 0 ? `${mods.join('+')}+${last}` : last;
}

export function formatMpvKeyDisplay(k: string): string {
  return splitMpvChord(k).map(formatSingleKeyDisplay).join('-');
}

export function shouldShowKeyDisplayHint(raw: string): boolean {
  const trimmed = raw.trim();
  if (!trimmed) return false;
  const display = formatMpvKeyDisplay(trimmed);
  return Boolean(display) && display.toLowerCase() !== trimmed.toLowerCase();
}

export function getMpvKeyWarning(key: string): MpvKeyWarningCode | null {
  for (const step of splitMpvChord(key)) {
    const parsed = splitMpvKeyParts(step);
    if (!parsed?.modParts.some((m) => m.toLowerCase() === 'shift')) continue;
    const base = parsed.last.toLowerCase();
    if (base === 'space') return 'shift_space';
    if (/^[0-9]$/.test(base)) return 'shift_digit';
  }
  return null;
}

function resolveNumpadMpvKey(ev: KeyboardEvent): string | null {
  const code = ev.code || '';
  const isNumpad =
    ev.location === 3 || code === 'NumpadEnter' || code === 'NumpadDecimal' || /^Numpad[0-9]$/.test(code);
  if (!isNumpad) return null;
  if (/^[0-9]$/.test(ev.key)) return `KP${ev.key}`;
  if (ev.key === 'Enter' || code === 'NumpadEnter') return 'KP_ENTER';
  if (ev.key === '.' || ev.key === ',' || ev.key === 'Decimal') return 'KP_DEC';
  if (ev.altKey || ev.ctrlKey || ev.metaKey) {
    if (code === 'NumpadDecimal') return 'KP_DEC';
    const m = /^Numpad([0-9])$/.exec(code);
    if (m) return `KP${m[1]}`;
  }
  return null;
}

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
  const numpad = resolveNumpadMpvKey(ev);
  if (numpad) return { key: numpad, shiftedPunctuation: false };
  const special = SPECIAL_MPV_KEYS[ev.key];
  if (special) return { key: special, shiftedPunctuation: false };
  if (/^F([1-9]|1[0-9]|2[0-4])$/.test(ev.key)) return { key: ev.key, shiftedPunctuation: false };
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

  const shiftStripped = resolved.key === 'SPACE' || /^[0-9]$/.test(resolved.key);
  const mods: string[] = [];
  if (ev.ctrlKey) mods.push('Ctrl');
  if (ev.altKey) mods.push('Alt');
  if (ev.shiftKey && !resolved.shiftedPunctuation && !shiftStripped) mods.push('Shift');
  if (ev.metaKey) mods.push('Meta');
  return mods.length > 0 ? `${mods.join('+')}+${resolved.key}` : resolved.key;
}
