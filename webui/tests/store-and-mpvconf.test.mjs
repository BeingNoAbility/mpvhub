import assert from 'node:assert/strict';
import test, { after, before } from 'node:test';
import { cleanupWebuiHarness, findElements, flushEffects, loadWebuiHarness } from './helpers/test-env.mjs';

let mod = null;

before(async () => {
  mod = await loadWebuiHarness();
  mod.registerLocaleMessages('en', mod.adminEn);
  mod.registerLocaleMessages('zh-CN', mod.adminZhCN);
  await mod.setLocale('en', { silent: true, persistLocalStorage: false });
});

after(() => {
  cleanupWebuiHarness();
});

test('hasConfigurableOptions separates pure shader/font assets from configurable packages', () => {
  const { hasConfigurableOptions } = mod;

  assert.equal(hasConfigurableOptions({ files: [{ kind: 'shader' }] }, { category: 'shader' }), false);
  assert.equal(hasConfigurableOptions({ files: [{ kind: 'shader' }, { kind: 'doc' }] }, undefined), false);
  assert.equal(hasConfigurableOptions({ files: [{ kind: 'font' }] }, { category: 'font' }), false);

  assert.equal(
    hasConfigurableOptions({ extension: { protocol: 'ext-v1' }, files: [{ kind: 'shader' }] }),
    true,
  );
  assert.equal(hasConfigurableOptions({ scriptOptsName: 'my_script', files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ optionsSchema: [{ key: 'k' }], files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ inputBindings: [{ key: 'a' }], files: [{ kind: 'shader' }] }), true);
  assert.equal(hasConfigurableOptions({ files: [{ kind: 'script' }] }, { category: 'script' }), true);
});

test('storeHelpers compare SemVer, match artifacts, clean labels, and compute script-opts & keybinding deltas', () => {
  const {
    isNewerSemVer,
    hasInstallableArtifact,
    cleanBindingLabel,
    buildOptDraft,
    buildKbDraft,
    collectScriptOptsDelta,
    collectKeybindingOverrides,
    isSameExtensionConf,
  } = mod;

  assert.equal(isNewerSemVer('1.2.0', '1.1.9'), true);
  assert.equal(isNewerSemVer('v2.0.0', '2.0.0-rc.1'), true);
  assert.equal(isNewerSemVer('2.0.0-rc.1', '2.0.0'), false);
  assert.equal(isNewerSemVer('1.0.0', '1.0.0'), false);

  const pkg = {
    artifacts: [
      { os: 'windows', arch: 'amd64', url: 'https://example.com/win.zip', sha256: 'abc' },
      { os: 'linux', arch: 'arm64', url: '', sha256: '' },
    ],
  };
  assert.equal(hasInstallableArtifact(pkg, 'windows', 'amd64'), true);
  assert.equal(hasInstallableArtifact(pkg, 'linux', 'arm64'), false);
  assert.equal(hasInstallableArtifact({ artifacts: [] }, 'windows', 'amd64'), false);

  assert.equal(
    cleanBindingLabel({ command: 'script-binding foo', comment: '! menu: Open Panel' }, 'en'),
    'Open Panel',
  );
  assert.equal(
    isSameExtensionConf({ extension: { protocol: 'ext-v1', configFile: 'script-opts/foo.conf' } }, 'foo'),
    true,
  );
  assert.equal(
    isSameExtensionConf({ extension: { protocol: 'ext-v1', configFile: 'script-opts/foo.json' } }, 'foo'),
    false,
  );

  const optForm = {
    packageId: 'test/pkg',
    scriptOptsName: 'test_pkg',
    confPath: 'script-opts/test_pkg.conf',
    fields: [
      { key: 'quality', type: 'string', value: 'high' },
      { key: 'api_token', type: 'secret', value: 'redacted' },
    ],
  };
  const saved = buildOptDraft(optForm);
  assert.deepEqual(saved, { quality: 'high', api_token: '' });

  const delta = collectScriptOptsDelta(optForm, { quality: 'ultra', api_token: 'new-secret' }, saved, {
    api_token: false,
    old_secret: true,
  });
  assert.deepEqual(delta, {
    changedUpdates: { quality: 'ultra', api_token: 'new-secret' },
    clearList: ['old_secret'],
  });

  const kbData = {
    bindings: [
      { command: 'cmd-a', defaultKey: 'Ctrl+a', effectiveKey: 'Ctrl+a', disabled: false },
      { command: 'cmd-b', defaultKey: 'Alt+b', effectiveKey: 'Alt+x', disabled: false },
      { command: 'cmd-c', defaultKey: 'c', effectiveKey: 'c', disabled: true },
    ],
    occupied: {},
  };
  const kbDraft = buildKbDraft(kbData);
  assert.deepEqual(collectKeybindingOverrides(kbData, kbDraft), {
    'cmd-b': { key: 'Alt+x', disabled: false },
    'cmd-c': { disabled: true },
  });
});

test('mpvConfHelpers clean drafts, compute deltas, resolve post-anchor fallbacks, and filter catalogs', () => {
  const {
    cleanDraftOptions,
    computeDraftDelta,
    formatChoiceLabel,
    resolveFallbackValue,
    updateDynamicDraftOption,
    collectRevertPreviewPatches,
    filterMpvCatalog,
  } = mod;

  assert.deepEqual(cleanDraftOptions({ vo: 'gpu-next', hwdec: '  ', 'save-position-on-quit': 'yes' }), {
    vo: 'gpu-next',
    'save-position-on-quit': 'yes',
  });

  const delta = computeDraftDelta(
    { vo: 'gpu', hwdec: 'auto', volume: '80' },
    { vo: 'gpu-next', volume: '80', profile: 'high-quality' },
  );
  assert.deepEqual(delta, {
    added: [{ key: 'profile', next: 'high-quality' }],
    modified: [{ key: 'vo', prev: 'gpu', next: 'gpu-next' }],
    removed: [{ key: 'hwdec', prev: 'auto' }],
    total: 3,
  });

  assert.equal(
    formatChoiceLabel(
      { value: 'gpu-next', label: 'gpu-next (现代渲染 / libplacebo)', supported: true },
      'zh-CN',
      true,
    ),
    '现代渲染',
  );
  assert.equal(
    formatChoiceLabel(
      { value: 'gpu-next', label: 'gpu-next (现代渲染 / libplacebo)', supported: true },
      'zh-CN',
      false,
    ),
    'gpu-next (现代渲染 / libplacebo)',
  );

  // Post-anchor userValue takes precedence over pluginValue when reverting managed value
  assert.equal(
    resolveFallbackValue({
      key: 'vo',
      userAfterAnchor: true,
      userValue: 'gpu',
      pluginValue: 'gpu-next',
      mpvDefault: 'auto',
      default: 'auto',
    }),
    'gpu',
  );
  assert.equal(
    resolveFallbackValue({
      key: 'vo',
      userAfterAnchor: false,
      userValue: 'gpu',
      pluginValue: 'gpu-next',
      mpvDefault: 'auto',
      default: 'auto',
    }),
    'gpu-next',
  );

  assert.deepEqual(updateDynamicDraftOption({ foo: '1' }, 'foo', '  '), {});
  assert.deepEqual(updateDynamicDraftOption({}, 'bar', '2'), { bar: '2' });

  const catalog = [
    {
      key: 'hwdec',
      group: 'hwdec',
      tier: 'basic',
      labelZh: '硬件解码',
      labelEn: 'Hardware Decoding',
      description: '',
      control: 'select',
      default: 'no',
      livePreview: true,
      restartRequired: false,
      supportedByMpv: true,
      source: 'default',
      effectiveValue: 'no',
      aliases: ['dxva2'],
    },
    {
      key: 'deband',
      group: 'video',
      tier: 'standard',
      labelZh: '去色带',
      labelEn: 'Deband',
      description: '',
      control: 'bool',
      default: 'no',
      livePreview: false,
      restartRequired: false,
      supportedByMpv: true,
      source: 'default',
      effectiveValue: 'no',
    },
  ];

  const catalogByKey = Object.fromEntries(catalog.map((o) => [o.key, o]));
  assert.deepEqual(collectRevertPreviewPatches({ hwdec: 'auto-safe', deband: 'yes' }, {}, catalogByKey), [
    ['hwdec', 'no'],
  ]);

  assert.equal(filterMpvCatalog(catalog, 'basic', 'all', '', false, false, {}).length, 1);
  assert.equal(filterMpvCatalog(catalog, 'basic', 'all', 'deband', false, false, {}).length, 1);
  assert.equal(filterMpvCatalog(catalog, 'standard', 'all', '', true, true, { deband: 'yes' }).length, 1);
});

test('OptionCardGrid hides unsupported options in Simple Mode and shows full-opacity badge in Pro Mode', async () => {
  const { h, render, OptionCardGrid, filterMpvCatalog, setLocale } = mod;
  const mkOpt = (over) => ({
    group: 'video',
    tier: 'basic',
    description: 'desc',
    descriptionEn: 'desc',
    control: 'bool',
    default: 'no',
    livePreview: true,
    restartRequired: false,
    source: 'default',
    effectiveValue: 'no',
    ...over,
  });
  const catalog = [
    mkOpt({ key: 'deband', labelZh: '去色带', labelEn: 'Debanding', supportedByMpv: true }),
    mkOpt({
      key: 'target-colorspace-hint',
      labelZh: 'HDR 直通',
      labelEn: 'Target Colorspace Hint',
      supportedByMpv: false,
    }),
  ];

  // filterMpvCatalog strips unsupported options in Simple Mode (including search), keeping them in Pro
  assert.deepEqual(
    filterMpvCatalog(catalog, 'basic', 'all', '', false, false, {}).map((o) => o.key),
    ['deband'],
  );
  assert.deepEqual(
    filterMpvCatalog(catalog, 'basic', 'all', 'target-colorspace-hint', false, false, {}).map((o) => o.key),
    [],
  );
  assert.deepEqual(
    filterMpvCatalog(catalog, 'standard', 'all', '', true, false, {}).map((o) => o.key),
    ['deband', 'target-colorspace-hint'],
  );

  const root = document.createElement('div');
  const noop = () => {};
  const baseProps = {
    group: 'all',
    query: '',
    modifiedOnly: false,
    modifiedCount: 0,
    searchRef: { current: null },
    filteredCatalog: catalog,
    allOpts: [],
    draft: {},
    cleanDraft: {},
    onTierChange: noop,
    onGroupChange: noop,
    onQueryChange: noop,
    onToggleModifiedOnly: noop,
    onSetOptValue: noop,
    onSetDynamicOpt: noop,
  };

  try {
    // Simple Mode (tier === 'basic'): unsupported option is completely hidden
    render(
      h(OptionCardGrid, {
        ...baseProps,
        isPro: false,
        isSimple: true,
        tier: 'basic',
        effectiveTier: 'basic',
      }),
      root,
    );
    await flushEffects();
    assert.ok(root.textContent.includes('Debanding'));
    assert.equal(root.textContent.includes('Target Colorspace Hint'), false);
    assert.equal(root.textContent.includes('Not supported by current mpv'), false);

    // Pro Mode: unsupported option renders at full opacity (no 0.58), shows crisp badge, disables only input
    const proProps = {
      ...baseProps,
      isPro: true,
      isSimple: false,
      tier: 'standard',
      effectiveTier: 'standard',
    };
    render(h(OptionCardGrid, proProps), root);
    await flushEffects();
    assert.ok(root.textContent.includes('Debanding'));
    assert.ok(root.textContent.includes('Target Colorspace Hint'));

    const cards = findElements(root, (el) => el.className.includes('card stack'));
    const unsupportedCard = cards.find((el) => el.textContent.includes('Target Colorspace Hint'));
    const supportedCard = cards.find((el) => el.textContent.includes('Debanding'));
    assert.ok(unsupportedCard && supportedCard);
    assert.notEqual(Number(unsupportedCard.style.opacity), 0.58);
    assert.ok(
      unsupportedCard.style.opacity === undefined ||
        unsupportedCard.style.opacity === '' ||
        Number(unsupportedCard.style.opacity) === 1,
    );
    assert.equal(
      findElements(
        unsupportedCard,
        (el) =>
          el.className.includes('badge warn') && el.textContent.includes('Not supported by current mpv'),
      ).length,
      1,
    );
    const unsupportedSwitch = findElements(unsupportedCard, (el) => el.getAttribute('role') === 'switch')[0];
    const supportedSwitch = findElements(supportedCard, (el) => el.getAttribute('role') === 'switch')[0];
    assert.notEqual(unsupportedSwitch.getAttribute('disabled'), null);
    assert.equal(supportedSwitch.getAttribute('disabled'), null);

    // ZH localization parity check
    await setLocale('zh-CN', { silent: true, persistLocalStorage: false });
    render(h(OptionCardGrid, proProps), root);
    await flushEffects();
    assert.ok(root.textContent.includes('当前 mpv 版本不支持'));
  } finally {
    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(null, root);
  }
});

test('compareSemVer and StoreCatalogTab proactively gate minMpvVersion packages before hitting 422', async () => {
  const { h, render, StoreCatalogTab, compareSemVer, setLocale } = mod;

  assert.equal(compareSemVer('0.37', '0.37.0'), 0);
  assert.equal(compareSemVer('v0.37', '0.37.0'), 0);
  assert.equal(compareSemVer('0.37.0', '0.40.0'), -1);
  assert.equal(compareSemVer('0.40.0', '0.37.0'), 1);
  assert.equal(compareSemVer('0.42.0-3-g902818753', '0.40.0'), 1);
  assert.equal(compareSemVer('v0.42.0-3-g9028', '0.40.0'), 1);
  assert.equal(compareSemVer('0.40.0-git-abcdef', '0.40.0'), 0);
  assert.equal(compareSemVer('0.39.9', '0.40'), -1);
  assert.equal(compareSemVer('git-20260101', '0.40.0'), 0);

  const mkPkg = (id, name, minMpvVersion) => ({
    id,
    name,
    summary: `Requires ${minMpvVersion}`,
    category: 'script',
    version: '1.0.0',
    minMpvVersion,
    artifacts: [{ os: 'any', arch: 'any', url: `https://example.com/${id}.zip`, sha256: 'abc123' }],
  });
  const root = document.createElement('div');
  const planned = [];
  const noop = () => {};
  const baseProps = {
    packages: [
      mkPkg('mpvhub/modern-filter', 'Modern Filter', '0.40.0'),
      mkPkg('mpvhub/floor-script', 'Floor Script', '0.37.0'),
    ],
    lockedMap: {},
    category: 'all',
    query: '',
    loading: false,
    busy: false,
    onCategoryChange: noop,
    onQueryChange: noop,
    onConfigure: noop,
    onRequestPlan: (req, title) => planned.push({ req, title }),
  };
  const findCard = (name) =>
    findElements(root, (el) => el.className.includes('card stack') && el.textContent.includes(name))[0];
  const findInstallBtn = (card) =>
    findElements(card, (el) => el.localName === 'button' && el.textContent.includes('Install'))[0];

  try {
    // mpv 0.37.0 -> modern-filter (minMpvVersion: 0.40.0) shows proactive badge & disables Install
    render(
      h(StoreCatalogTab, {
        ...baseProps,
        env: { os: 'linux', arch: 'amd64', previewOnly: false, mpvVersion: '0.37.0' },
      }),
      root,
    );
    await flushEffects();
    const modern37 = findCard('Modern Filter');
    const floor37 = findCard('Floor Script');
    assert.ok(modern37.textContent.includes('Requires mpv >= 0.40.0'));
    assert.equal(floor37.textContent.includes('Requires mpv >='), false);
    assert.notEqual(findInstallBtn(modern37).getAttribute('disabled'), null);
    assert.equal(findInstallBtn(floor37).getAttribute('disabled'), null);

    // mpv 0.42.0-3-g9028 -> enables Install on modern-filter with no warning badge
    render(
      h(StoreCatalogTab, {
        ...baseProps,
        env: { os: 'linux', arch: 'amd64', previewOnly: false, mpvVersion: '0.42.0-3-g9028' },
      }),
      root,
    );
    await flushEffects();
    const modern42 = findCard('Modern Filter');
    assert.equal(modern42.textContent.includes('Requires mpv >='), false);
    const install42 = findInstallBtn(modern42);
    assert.equal(install42.getAttribute('disabled'), null);
    install42.click();
    assert.deepEqual(planned, [{ req: { packages: ['mpvhub/modern-filter'] }, title: 'Modern Filter' }]);

    // Already installed package on mpv 0.37.0 -> hides proactive install badge
    render(
      h(StoreCatalogTab, {
        ...baseProps,
        lockedMap: {
          'mpvhub/modern-filter': {
            id: 'mpvhub/modern-filter',
            version: '1.0.0',
            status: 'enabled',
            installReason: 'user',
            files: [],
          },
        },
        env: { os: 'linux', arch: 'amd64', previewOnly: false, mpvVersion: '0.37.0' },
      }),
      root,
    );
    await flushEffects();
    const installedCard = findCard('Modern Filter');
    assert.ok(installedCard.textContent.includes('Installed v1.0.0'));
    assert.equal(installedCard.textContent.includes('Requires mpv >='), false);

    // ZH localization parity check
    await setLocale('zh-CN', { silent: true, persistLocalStorage: false });
    render(
      h(StoreCatalogTab, {
        ...baseProps,
        env: { os: 'linux', arch: 'amd64', previewOnly: false, mpvVersion: '0.37.0' },
      }),
      root,
    );
    await flushEffects();
    assert.ok(root.textContent.includes('需要 mpv >= 0.40.0'));
  } finally {
    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(null, root);
  }
});
