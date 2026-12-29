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
