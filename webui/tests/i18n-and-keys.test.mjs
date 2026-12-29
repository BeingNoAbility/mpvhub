import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test, { after, before } from 'node:test';
import { cleanupWebuiHarness, loadWebuiHarness, walkFiles, webuiDir } from './helpers/test-env.mjs';

let mod = null;

before(async () => {
  mod = await loadWebuiHarness();
});

after(() => {
  cleanupWebuiHarness();
});

test('pickExtDisplayName resolves exact, case-insensitive, base prefix, zh-* variants, and fallback', () => {
  const { pickExtDisplayName } = mod;
  const ext = {
    displayName: 'Fallback Extension',
    displayNameL10n: {
      zh: '中文通用',
      'zh-CN': '简体扩展',
      'zh-TW': '繁體擴展',
      ja: '日本語拡張',
    },
  };
  assert.equal(pickExtDisplayName(ext, 'zh-CN'), '简体扩展');
  assert.equal(pickExtDisplayName(ext, 'zh-cn'), '简体扩展');
  assert.equal(pickExtDisplayName(ext, 'ZH-tw'), '繁體擴展');
  assert.equal(pickExtDisplayName(ext, 'zh-HK'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'zh-Hans'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'zh'), '中文通用');
  assert.equal(pickExtDisplayName(ext, 'ja-JP'), '日本語拡張');
  assert.equal(pickExtDisplayName(ext, 'en'), 'Fallback Extension');
  assert.equal(pickExtDisplayName({ displayName: 'Plain' }, 'zh-CN'), 'Plain');

  const zhOnlyExt = {
    displayName: 'Remote Media Browser',
    displayNameL10n: { 'zh-CN': '手机远程选片' },
  };
  for (const tag of ['zh', 'zh-CN', 'zh-Hans', 'zh-SG', 'zh-TW', 'zh-HK', 'ZH-tw', 'zh_CN']) {
    assert.equal(pickExtDisplayName(zhOnlyExt, tag), '手机远程选片', `Failed for tag ${tag}`);
  }
  assert.equal(pickExtDisplayName(zhOnlyExt, 'en'), 'Remote Media Browser');
});

test('pickShaderPackageName & pickLocalizedField resolve exact locale first then generalized zh* fallback', () => {
  const { pickShaderPackageName, pickLocalizedField, isZhLocale, matchSupportedLocale } = mod;

  for (const tag of ['zh', 'zh-CN', 'zh-Hans', 'zh-SG', 'zh-TW', 'zh-HK', 'ZH-HK']) {
    assert.equal(isZhLocale(tag), true, `isZhLocale(${tag})`);
    assert.equal(matchSupportedLocale(tag), 'zh-CN', `matchSupportedLocale(${tag})`);
  }
  assert.equal(isZhLocale('en'), false);
  assert.equal(isZhLocale('en-US'), false);
  assert.equal(isZhLocale('ja'), false);

  const shaderPkg = {
    packageId: 'mpvhub/anime4k',
    name: 'Anime4K',
    l10n: {
      'zh-CN': { name: 'Anime4K 动漫超分' },
      'zh-TW': { name: 'Anime4K 動漫超分' },
    },
  };
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-TW'), 'Anime4K 動漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'ZH-tw'), 'Anime4K 動漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-CN'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-HK'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-Hans'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh-SG'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'zh'), 'Anime4K 动漫超分');
  assert.equal(pickShaderPackageName(shaderPkg, 'en'), 'Anime4K');
  assert.equal(pickShaderPackageName(shaderPkg, 'en-US'), 'Anime4K');
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr', name: 'AMD FSR' }, 'zh-CN'), 'AMD FSR');
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr' }, 'zh-CN'), 'mpvhub/fsr');
  assert.equal(pickShaderPackageName({ packageId: 'mpvhub/fsr' }, 'en'), 'mpvhub/fsr');

  const l10nMap = { 'zh-CN': { label: '画质增强' }, 'zh-TW': { label: '畫質增強' } };
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-TW'), '畫質增強');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-HK'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh-Hans'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'zh'), '画质增强');
  assert.equal(pickLocalizedField('Quality', l10nMap, 'label', 'en'), 'Quality');
});

test('eventToMpvKey handles shifted punctuation, SHARP, macOS Option/Dead fallback, and non-QWERTY layouts', () => {
  const { eventToMpvKey } = mod;
  const mkEv = (props) => ({
    key: '',
    code: '',
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    metaKey: false,
    ...props,
  });

  assert.equal(eventToMpvKey(mkEv({ key: 'Escape', code: 'Escape' })), '__CANCEL__');
  assert.equal(eventToMpvKey(mkEv({ key: 'Shift', code: 'ShiftLeft', shiftKey: true })), null);
  assert.equal(eventToMpvKey(mkEv({ key: 'Control', code: 'ControlLeft', ctrlKey: true })), null);
  assert.equal(eventToMpvKey(mkEv({ key: 'Alt', code: 'AltLeft', altKey: true })), null);

  assert.equal(eventToMpvKey(mkEv({ key: '!', code: 'Digit1', shiftKey: true })), '!');
  assert.equal(eventToMpvKey(mkEv({ key: '@', code: 'Digit2', shiftKey: true })), '@');
  assert.equal(eventToMpvKey(mkEv({ key: '?', code: 'Slash', shiftKey: true })), '?');
  assert.equal(eventToMpvKey(mkEv({ key: '{', code: 'BracketLeft', shiftKey: true })), '{');
  assert.equal(eventToMpvKey(mkEv({ key: '?', code: 'Slash', ctrlKey: true, shiftKey: true })), 'Ctrl+?');

  assert.equal(eventToMpvKey(mkEv({ key: '#', code: 'Digit3', shiftKey: true })), 'SHARP');
  assert.equal(
    eventToMpvKey(mkEv({ key: '#', code: 'Digit3', ctrlKey: true, shiftKey: true })),
    'Ctrl+SHARP',
  );
  assert.equal(eventToMpvKey(mkEv({ key: '#', code: 'Backslash', shiftKey: false })), 'SHARP');
  assert.equal(eventToMpvKey(mkEv({ key: ';', code: 'Semicolon' })), null);

  assert.equal(eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE', altKey: true })), 'Alt+e');
  assert.equal(
    eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE', altKey: true, shiftKey: true })),
    'Alt+Shift+e',
  );
  assert.equal(eventToMpvKey(mkEv({ key: 'å', code: 'KeyA', altKey: true })), 'Alt+a');
  assert.equal(eventToMpvKey(mkEv({ key: '¡', code: 'Digit1', altKey: true })), 'Alt+1');
  assert.equal(eventToMpvKey(mkEv({ key: '\u00A0', code: 'Space', altKey: true })), 'Alt+SPACE');
  assert.equal(eventToMpvKey(mkEv({ key: 'Dead', code: 'KeyE' })), null);

  assert.equal(eventToMpvKey(mkEv({ key: 'a', code: 'KeyQ' })), 'a');
  assert.equal(eventToMpvKey(mkEv({ key: 'A', code: 'KeyQ', shiftKey: true })), 'Shift+a');
  assert.equal(eventToMpvKey(mkEv({ key: 'z', code: 'KeyW', ctrlKey: true })), 'Ctrl+z');

  assert.equal(eventToMpvKey(mkEv({ key: ' ', code: 'Space' })), 'SPACE');
  assert.equal(eventToMpvKey(mkEv({ key: 'ArrowRight', code: 'ArrowRight', ctrlKey: true })), 'Ctrl+RIGHT');
  assert.equal(eventToMpvKey(mkEv({ key: 'F10', code: 'F10' })), 'F10');

  // Shift+SPACE and Shift+<digit> silent Shift-strip bug prevention
  assert.equal(eventToMpvKey(mkEv({ key: ' ', code: 'Space', shiftKey: true })), 'SPACE');
  assert.equal(eventToMpvKey(mkEv({ key: ' ', code: 'Space', ctrlKey: true, shiftKey: true })), 'Ctrl+SPACE');
  assert.equal(
    eventToMpvKey(mkEv({ key: '\u00A0', code: 'Space', altKey: true, shiftKey: true })),
    'Alt+SPACE',
  );
  assert.equal(eventToMpvKey(mkEv({ key: '1', code: 'Digit1', shiftKey: true })), '1');
  assert.equal(eventToMpvKey(mkEv({ key: '0', code: 'Digit0', ctrlKey: true, shiftKey: true })), 'Ctrl+0');
  assert.equal(eventToMpvKey(mkEv({ key: '¡', code: 'Digit1', altKey: true, shiftKey: true })), 'Alt+1');

  // Numpad KP0..KP9, KP_ENTER, KP_DEC (ev.location === 3) and NumLock-off fallback
  assert.equal(eventToMpvKey(mkEv({ key: '0', code: 'Numpad0', location: 3 })), 'KP0');
  assert.equal(eventToMpvKey(mkEv({ key: '5', code: 'Numpad5', location: 3 })), 'KP5');
  assert.equal(eventToMpvKey(mkEv({ key: '9', code: 'Numpad9', location: 3, ctrlKey: true })), 'Ctrl+KP9');
  assert.equal(eventToMpvKey(mkEv({ key: '3', location: 3, shiftKey: true })), 'Shift+KP3');
  assert.equal(eventToMpvKey(mkEv({ key: 'Enter', code: 'NumpadEnter', location: 3 })), 'KP_ENTER');
  assert.equal(
    eventToMpvKey(mkEv({ key: 'Enter', code: 'NumpadEnter', location: 3, altKey: true })),
    'Alt+KP_ENTER',
  );
  assert.equal(eventToMpvKey(mkEv({ key: '.', code: 'NumpadDecimal', location: 3 })), 'KP_DEC');
  assert.equal(eventToMpvKey(mkEv({ key: ',', code: 'NumpadDecimal', location: 3 })), 'KP_DEC');
  assert.equal(eventToMpvKey(mkEv({ key: 'Decimal', location: 3 })), 'KP_DEC');
  assert.equal(eventToMpvKey(mkEv({ key: 'End', code: 'Numpad1', location: 3 })), 'END');
  assert.equal(eventToMpvKey(mkEv({ key: 'Delete', code: 'NumpadDecimal', location: 3 })), 'DEL');

  // Function keys F13..F24
  assert.equal(eventToMpvKey(mkEv({ key: 'F13', code: 'F13' })), 'F13');
  assert.equal(eventToMpvKey(mkEv({ key: 'F24', code: 'F24' })), 'F24');
  assert.equal(
    eventToMpvKey(mkEv({ key: 'F18', code: 'F18', ctrlKey: true, shiftKey: true })),
    'Ctrl+Shift+F18',
  );
  assert.equal(eventToMpvKey(mkEv({ key: 'F0', code: 'F0' })), null);
  assert.equal(eventToMpvKey(mkEv({ key: 'F25', code: 'F25' })), null);
});

test('normalizeKeyToken, getMpvKeyWarning, and MPV_QUICK_PICK_KEYS stay lockstep with pkg/inputconf', () => {
  const { normalizeKeyToken, formatMpvKeyDisplay, getMpvKeyWarning, MPV_QUICK_PICK_KEYS } = mod;

  // Multi-key chord splitting & literal '-' preservation
  assert.equal(normalizeKeyToken('g-T'), 'g-shift+t');
  assert.equal(normalizeKeyToken('g-Shift+t'), 'g-shift+t');
  assert.equal(normalizeKeyToken('g-T'), normalizeKeyToken('g-Shift+t'));
  assert.equal(normalizeKeyToken('Ctrl+-'), 'ctrl+-');
  assert.equal(normalizeKeyToken('-'), '-');
  assert.equal(normalizeKeyToken('g--'), 'g--');
  assert.equal(normalizeKeyToken('g-Ctrl+-'), 'g-ctrl+-');
  assert.equal(normalizeKeyToken('Ctrl+--a'), 'ctrl+--a');
  assert.equal(normalizeKeyToken('Ctrl+x-Ctrl+s'), 'ctrl+x-ctrl+s');
  assert.equal(normalizeKeyToken('+'), '+');
  assert.equal(normalizeKeyToken('Ctrl++'), 'ctrl++');
  assert.equal(normalizeKeyToken('Ctrl++-Shift+a'), 'ctrl++-shift+a');
  assert.equal(normalizeKeyToken('+-a'), '+-a');

  // Legacy aliases & SHARP canonicalization
  assert.equal(normalizeKeyToken('MOUSE_BTN0'), 'mbtn_left');
  assert.equal(normalizeKeyToken('MOUSE_BTN1'), 'mbtn_mid');
  assert.equal(normalizeKeyToken('MOUSE_BTN2'), 'mbtn_right');
  assert.equal(normalizeKeyToken('MOUSE_BTN0_DBL'), 'mbtn_left_dbl');
  assert.equal(normalizeKeyToken('MOUSE_BTN1_DBL'), 'mbtn_mid_dbl');
  assert.equal(normalizeKeyToken('MOUSE_BTN2_DBL'), 'mbtn_right_dbl');
  assert.equal(normalizeKeyToken('Ctrl+MOUSE_BTN0_DBL'), 'ctrl+mbtn_left_dbl');
  assert.equal(normalizeKeyToken('MOUSE_BTN3'), 'wheel_up');
  assert.equal(normalizeKeyToken('MOUSE_BTN4'), 'wheel_down');
  assert.equal(normalizeKeyToken('MOUSE_BTN5'), 'wheel_left');
  assert.equal(normalizeKeyToken('MOUSE_BTN6'), 'wheel_right');
  assert.equal(normalizeKeyToken('AXIS_UP'), 'wheel_up');
  assert.equal(normalizeKeyToken('AXIS_DOWN'), 'wheel_down');
  assert.equal(normalizeKeyToken('AXIS_LEFT'), 'wheel_left');
  assert.equal(normalizeKeyToken('AXIS_RIGHT'), 'wheel_right');
  assert.equal(normalizeKeyToken('Shift+AXIS_UP'), 'shift+wheel_up');
  assert.equal(normalizeKeyToken('#'), 'sharp');
  assert.equal(normalizeKeyToken('SHARP'), 'sharp');
  assert.equal(normalizeKeyToken('Ctrl+#'), 'ctrl+sharp');
  assert.equal(normalizeKeyToken('g-#'), 'g-sharp');

  // Display formatting for chords and SHARP
  assert.equal(formatMpvKeyDisplay('g-T'), 'g-Shift+T');
  assert.equal(formatMpvKeyDisplay('Ctrl+-'), 'Ctrl+-');
  assert.equal(formatMpvKeyDisplay('#'), 'SHARP');

  // getMpvKeyWarning flags Shift+SPACE and Shift+<digit> (including in chords/combos)
  assert.equal(getMpvKeyWarning('Shift+SPACE'), 'shift_space');
  assert.equal(getMpvKeyWarning('shift+space'), 'shift_space');
  assert.equal(getMpvKeyWarning('Ctrl+Shift+SPACE'), 'shift_space');
  assert.equal(getMpvKeyWarning('g-Shift+SPACE'), 'shift_space');
  assert.equal(getMpvKeyWarning('Shift+1'), 'shift_digit');
  assert.equal(getMpvKeyWarning('Alt+Shift+0'), 'shift_digit');
  assert.equal(getMpvKeyWarning('g-Shift+9'), 'shift_digit');
  assert.equal(getMpvKeyWarning('SPACE'), null);
  assert.equal(getMpvKeyWarning('Ctrl+SPACE'), null);
  assert.equal(getMpvKeyWarning('1'), null);
  assert.equal(getMpvKeyWarning('!'), null);
  assert.equal(getMpvKeyWarning('Shift+a'), null);
  assert.equal(getMpvKeyWarning('Shift+KP1'), null);
  assert.equal(getMpvKeyWarning('Shift+F13'), null);
  assert.equal(getMpvKeyWarning(''), null);

  // Quick-pick preset tokens exported for KeyRecorderControl
  assert.deepEqual(
    [...MPV_QUICK_PICK_KEYS],
    ['ESC', 'MBTN_LEFT_DBL', 'MBTN_RIGHT', 'WHEEL_UP', 'WHEEL_DOWN', 'PLAY', 'NEXT', 'PREV'],
  );
});

test('shouldShowKeyDisplayHint hides redundant casing and highlights expansions or modifier reorders', () => {
  const { shouldShowKeyDisplayHint } = mod;
  assert.equal(shouldShowKeyDisplayHint(''), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+c'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+Shift+c'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+Shift+C'), false);
  assert.equal(shouldShowKeyDisplayHint('Alt+C'), true);
  assert.equal(shouldShowKeyDisplayHint('D'), true);
  assert.equal(shouldShowKeyDisplayHint('Shift+Ctrl+a'), true);
  assert.equal(shouldShowKeyDisplayHint('g-T'), true);
  assert.equal(shouldShowKeyDisplayHint('#'), true);
});

test('EN/ZH i18n dictionaries maintain 100% key and placeholder parity with zero overlap or unused keys', () => {
  const { en, zhCN, adminEn, adminZhCN } = mod;
  const extractPlaceholders = (s) => [...String(s).matchAll(/\{([a-zA-Z0-9_]+)\}/g)].map((m) => m[1]).sort();

  const checkPair = (name, a, b) => {
    const keysA = Object.keys(a).sort();
    const keysB = Object.keys(b).sort();
    assert.deepEqual(keysA, keysB, `${name} key mismatch`);
    for (const k of keysA) {
      assert.ok(typeof a[k] === 'string' && a[k].length > 0, `${name} EN empty value for ${k}`);
      assert.ok(typeof b[k] === 'string' && b[k].length > 0, `${name} ZH empty value for ${k}`);
      assert.deepEqual(
        extractPlaceholders(a[k]),
        extractPlaceholders(b[k]),
        `${name} placeholder mismatch on key ${k}`,
      );
    }
  };

  checkPair('shared', en, zhCN);
  checkPair('admin', adminEn, adminZhCN);

  const sharedSet = new Set(Object.keys(en));
  for (const k of Object.keys(adminEn)) {
    assert.equal(sharedSet.has(k), false, `Duplicate i18n key across shared and admin catalogs: ${k}`);
  }

  const localeDir = path.join(webuiDir, 'src', 'i18n', 'locales');
  for (const f of fs.readdirSync(localeDir)) {
    const txt = fs.readFileSync(path.join(localeDir, f), 'utf8');
    assert.equal(txt.includes('写只保护'), false, `Typo '写只保护' found in ${f}`);
  }
  assert.ok(zhCN['ext.secretNewPlaceholder'].includes('只写保护'), 'Expected corrected 只写保护 in zh-CN');

  const nonLocaleSources = walkFiles(path.join(webuiDir, 'src'), /\.(ts|tsx)$/)
    .filter((f) => !f.startsWith(localeDir))
    .map((f) => fs.readFileSync(f, 'utf8'));

  const knownDynamicPrefixes = ['doctor.rule.'];
  const unusedKeys = [];
  for (const k of [...Object.keys(en), ...Object.keys(adminEn)]) {
    if (knownDynamicPrefixes.some((p) => k.startsWith(p))) continue;
    if (!nonLocaleSources.some((src) => src.includes(`'${k}'`) || src.includes(`"${k}"`))) {
      unusedKeys.push(k);
    }
  }
  assert.deepEqual(unusedKeys, [], `Unused i18n keys detected: ${unusedKeys.join(', ')}`);
});
