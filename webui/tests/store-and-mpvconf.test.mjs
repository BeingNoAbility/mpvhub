import assert from 'node:assert/strict';
import test, { after, before } from 'node:test';
import { cleanupWebuiHarness, loadWebuiHarness } from './helpers/test-env.mjs';

let mod = null;

before(async () => {
  mod = await loadWebuiHarness();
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
