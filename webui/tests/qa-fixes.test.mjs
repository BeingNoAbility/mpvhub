import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test, { after, before } from 'node:test';
import {
  cleanupWebuiHarness,
  findElements,
  flushEffects,
  loadWebuiHarness,
  webuiDir,
} from './helpers/test-env.mjs';

let mod = null;
const noop = () => {};
const IDLE_PREVIEW = {
  active: false,
  mode: 'none',
  hwdecFallback: false,
  deltaDrops3s: 0,
  estimatedVfFps: 0,
  paused: false,
  telemetryGray: true,
  timePos: 0,
};

before(async () => {
  mod = await loadWebuiHarness();
  mod.registerLocaleMessages('en', mod.adminEn);
  mod.registerLocaleMessages('zh-CN', mod.adminZhCN);
  await mod.setLocale('en', { silent: true, persistLocalStorage: false });
});

after(() => {
  cleanupWebuiHarness();
});

test('formatUnixTs auto-detects Unix seconds and Unix ms without year 58964 overflow', async () => {
  const { h, render, formatUnixTs, InputConfModals } = mod;

  assert.equal(formatUnixTs(0), '');
  assert.equal(formatUnixTs(Number.NaN), '');

  const ms2026 = new Date(2026, 5, 15, 14, 30, 0).getTime();
  const sec2026 = Math.floor(ms2026 / 1000);
  assert.equal(formatUnixTs(sec2026), '2026-06-15 14:30');
  assert.equal(formatUnixTs(ms2026), '2026-06-15 14:30');
  assert.equal(formatUnixTs(ms2026).startsWith('58964'), false);

  const root = document.createElement('div');
  render(
    h(InputConfModals, {
      snapshots: [{ id: 'snap-ms', reason: 'inputconf-commit', createdAt: ms2026 }],
      showSnaps: true,
      staged: null,
      conflict: null,
      highRiskConfirm: null,
      isPro: true,
      busy: false,
      onCloseSnaps: noop,
      onRollback: noop,
      onCloseStage: noop,
      onCommit: noop,
      onCloseConflict: noop,
      onReloadFromDisk: noop,
      onForceCommit: noop,
      onCloseHighRisk: noop,
      onConfirmHighRisk: noop,
    }),
    root,
  );
  await flushEffects();
  assert.ok(root.textContent.includes('2026-06-15 14:30'));
  assert.equal(root.textContent.includes('58964'), false);
  render(null, root);
});

test('KeyRecorderControl warns on Shift+Space / Shift+digit record, binds safe key, and clears on next capture', async () => {
  const { h, render, KeyRecorderControl } = mod;
  const root = document.createElement('div');
  const changes = [];
  let currentVal = 'p';
  const fireKey = (over) =>
    window.dispatchEvent({
      type: 'keydown',
      ctrlKey: false,
      altKey: false,
      shiftKey: true,
      metaKey: false,
      preventDefault: noop,
      stopPropagation: noop,
      ...over,
    });
  const rerender = () =>
    render(
      h(KeyRecorderControl, {
        value: currentVal,
        label: 'Play / Pause',
        allowManualInput: true,
        onChange: (k) => {
          changes.push(k);
          currentVal = k;
          rerender();
        },
      }),
      root,
    );
  const clickRec = () =>
    findElements(
      root,
      (el) =>
        el.localName === 'button' &&
        (el.textContent.includes('Record Key') || el.textContent.includes('Press keys')),
    )[0].click();

  rerender();
  await flushEffects();

  // Shift+Space -> binds safe SPACE and displays inline warnShiftSpace banner
  clickRec();
  await flushEffects();
  fireKey({ key: ' ', code: 'Space' });
  await flushEffects();
  assert.equal(currentVal, 'SPACE');
  assert.deepEqual(changes, ['SPACE']);
  assert.ok(root.textContent.includes('mpv strips Shift from Shift+SPACE'));

  // Shift+1 emitting digit '1' -> clears previous warning on re-record, binds '1' + shows warnShiftDigit
  clickRec();
  await flushEffects();
  assert.equal(root.textContent.includes('mpv strips Shift from Shift+SPACE'), false);
  fireKey({ key: '1', code: 'Digit1' });
  await flushEffects();
  assert.equal(currentVal, '1');
  assert.ok(root.textContent.includes('mpv strips Shift from Shift+0..9'));

  // Shifted symbol '!' -> binds '!' cleanly with no warning
  clickRec();
  await flushEffects();
  fireKey({ key: '!', code: 'Digit1' });
  await flushEffects();
  assert.equal(currentVal, '!');
  assert.equal(root.textContent.includes('mpv strips Shift'), false);

  render(null, root);
});

test('InputConfPanel Live Inspector uses one unified search input without a duplicate search box', async () => {
  const { h, render, InputConfPanel, setUiMode } = mod;
  const origFetch = globalThis.fetch;
  const root = document.createElement('div');

  try {
    setUiMode('pro', { silent: true });
    globalThis.fetch = async (url) => {
      const u = String(url);
      if (u === '/api/admin/inputconf') {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            env: { configDir: '/cfg/mpv', mpvBin: 'mpv', mpvFound: true, configSource: 'online' },
            fileRevision: { path: '/cfg/mpv/input.conf', exists: true, mtimeUnixMilli: 1000, sha256: 'r1' },
            userBindings: [],
            managedBindings: [],
            scriptOptBindings: [],
            hostBridgeBinding: null,
            conflicts: [],
            catalog: [],
            pluginTargets: [],
            snapshots: [],
            attachedWindows: [{ windowId: 'win-1', displayName: 'mpv #1', mpvPid: 1234 }],
          }),
        };
      }
      if (u.startsWith('/api/admin/inputconf/live')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            windowId: 'win-1',
            mpvInputConf: '',
            customInputConf: false,
            bindings: [
              { key: 'SPACE', cmd: 'cycle pause', section: 'default', priority: 0, is_weak: true },
              { key: 'F9', cmd: 'show-text hello', section: 'default', priority: 13, owner: 'user' },
            ],
          }),
        };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    };

    render(h(InputConfPanel, { instances: [] }), root);
    await flushEffects();

    findElements(
      root,
      (el) => el.getAttribute('role') === 'tab' && el.textContent.includes('Live Inspector'),
    )[0].click();
    await flushEffects();

    const searchInputs = findElements(
      root,
      (el) => el.localName === 'input' && el.getAttribute('type') === 'search',
    );
    assert.equal(searchInputs.length, 1, 'Must render exactly one unified search input on Live Inspector');
    assert.equal(
      searchInputs[0].getAttribute('placeholder'),
      'Filter live bindings by key, command, section, or owner...',
    );

    searchInputs[0].value = 'show-text';
    searchInputs[0].dispatchEvent({ type: 'input', target: searchInputs[0] });
    await flushEffects();
    assert.ok(root.textContent.includes('show-text hello'));
    assert.equal(root.textContent.includes('cycle pause'), false);
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});

test('UserAndPluginBindings comment spacing + Shadowed by L{line} badge and HighRiskConfirmModal inline checkbox', async () => {
  const { h, render, UserAndPluginBindings, HighRiskConfirmModal, formatBindingComment, setLocale } = mod;

  assert.equal(formatBindingComment('My live note'), '# My live note');
  assert.equal(formatBindingComment('  My live note'), '# My live note');
  assert.equal(formatBindingComment('! User > Note'), '#! User > Note');
  assert.equal(formatBindingComment('menu: Open Menu'), '#menu: Open Menu');
  assert.equal(formatBindingComment(''), '');

  const mkRow = (lineNo, command, comment) => ({
    draftId: `line-${lineNo}`,
    lineNo,
    section: '',
    key: 'F9',
    normKey: 'f9',
    command,
    comment,
    isIgnore: false,
    isHighRisk: false,
    riskReasons: [],
    pendingKind: 'none',
  });
  const props = {
    rows: [mkRow(3, 'show-text first', 'My live note'), mkRow(7, 'show-text second', '! User > Note')],
    managedBindings: [],
    scriptOptBindings: [],
    hostBridgeBinding: null,
    pluginTargets: [],
    conflictsByKey: {
      '|f9': {
        normKey: 'f9',
        winner: {
          source: 'user-input-conf',
          owner: 'input.conf:L7',
          key: 'F9',
          command: 'show-text second',
          priority: 13,
          lineNo: 7,
          wins: true,
        },
        sources: [],
      },
    },
    query: '',
    isPro: true,
    busy: false,
    onAddBinding: noop,
    onUpdateRow: noop,
    onDeleteRow: noop,
    onUndoRow: noop,
  };
  const root = document.createElement('div');

  try {
    render(h(UserAndPluginBindings, props), root);
    await flushEffects();
    assert.ok(root.textContent.includes('# My live note'));
    assert.ok(root.textContent.includes('#! User > Note'));
    assert.ok(
      findElements(root, (el) => el.className.includes('badge warn')).some((b) =>
        b.textContent.includes('Shadowed by L7'),
      ),
    );
    assert.ok(
      findElements(root, (el) => el.className.includes('badge ok')).some((b) =>
        b.textContent.includes('Winner: input.conf:L7'),
      ),
    );

    await setLocale('zh-CN', { silent: true, persistLocalStorage: false });
    render(h(UserAndPluginBindings, props), root);
    await flushEffects();
    assert.ok(root.textContent.includes('被第 7 行覆盖'));

    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(
      h(HighRiskConfirmModal, {
        payload: {
          error: 'high_risk_confirmation_required',
          highRiskChanges: [
            {
              op: 'upsert',
              lineNo: 9,
              key: 'F10',
              command: 'run "/bin/sh"',
              risk: { level: 'high', verbs: ['run'], reasons: ['Executes external command'] },
            },
          ],
        },
        busy: false,
        onClose: noop,
        onConfirm: noop,
      }),
      root,
    );
    await flushEffects();
    const checkEl = findElements(root, (el) => el.getAttribute('id') === 'ic-hr-ack-check')[0];
    const labelEl = checkEl?.parentNode;
    assert.ok(checkEl && labelEl && labelEl.localName === 'label');
    assert.equal(labelEl.style.flexWrap, 'nowrap');
    assert.equal(labelEl.style.alignItems, 'flex-start');
    assert.equal(checkEl.style.flexShrink, 0);
  } finally {
    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(null, root);
  }
});

test('OptionCardGrid Simple Mode omits foreign-OS !supported choices unless currently active, keeping full list in Pro Mode', async () => {
  const { h, render, OptionCardGrid } = mod;
  const root = document.createElement('div');
  const voOpt = {
    key: 'vo',
    group: 'video',
    tier: 'basic',
    labelZh: '视频输出',
    labelEn: 'Video Output',
    description: 'desc',
    descriptionEn: 'desc',
    control: 'select',
    default: 'gpu-next',
    livePreview: false,
    restartRequired: true,
    supportedByMpv: true,
    source: 'default',
    effectiveValue: 'gpu-next',
    choices: [
      { value: 'gpu-next', label: 'gpu-next', labelEn: 'gpu-next (Recommended)', supported: true },
      { value: 'gpu', label: 'gpu', labelEn: 'gpu (Classic)', supported: true },
      { value: 'wlshm', label: 'wlshm', labelEn: 'wlshm', supported: false, unsupportedReasonEn: 'Wayland' },
      { value: 'x11', label: 'x11', labelEn: 'x11', supported: false, unsupportedReasonEn: 'X11' },
      {
        value: 'videotoolbox',
        label: 'videotoolbox',
        labelEn: 'videotoolbox',
        supported: false,
        unsupportedReasonEn: 'macOS',
      },
    ],
  };
  const baseProps = {
    group: 'all',
    query: '',
    modifiedOnly: false,
    modifiedCount: 0,
    searchRef: { current: null },
    filteredCatalog: [voOpt],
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
  const optVals = () =>
    findElements(root, (el) => el.localName === 'option').map((o) => o.getAttribute('value'));

  render(
    h(OptionCardGrid, { ...baseProps, isPro: false, isSimple: true, tier: 'basic', effectiveTier: 'basic' }),
    root,
  );
  await flushEffects();
  assert.deepEqual(optVals(), ['gpu-next', 'gpu']);

  render(
    h(OptionCardGrid, {
      ...baseProps,
      filteredCatalog: [{ ...voOpt, effectiveValue: 'x11' }],
      isPro: false,
      isSimple: true,
      tier: 'basic',
      effectiveTier: 'basic',
    }),
    root,
  );
  await flushEffects();
  assert.deepEqual(optVals(), ['gpu-next', 'gpu', 'x11']);

  render(
    h(OptionCardGrid, {
      ...baseProps,
      isPro: true,
      isSimple: false,
      tier: 'standard',
      effectiveTier: 'standard',
    }),
    root,
  );
  await flushEffects();
  assert.deepEqual(optVals(), ['gpu-next', 'gpu', 'wlshm', 'x11', 'videotoolbox']);
  assert.ok(root.textContent.includes('[unavailable: Wayland]'));
  render(null, root);
});

test('DoctorPanel, PreviewTelemetryBar, and SettingsPanel display git-hash builds (1c9c2f5) and mpvFound cleanly', async () => {
  const { h, render, DoctorPanel, PreviewTelemetryBar, SettingsPanel, resolveDetectedMpvVersion, setUiMode } =
    mod;
  const origFetch = globalThis.fetch;
  const root = document.createElement('div');

  assert.equal(resolveDetectedMpvVersion('1c9c2f5', ''), '1c9c2f5');
  assert.equal(resolveDetectedMpvVersion('', 'mpv 1c9c2f5 Copyright © 2000-2023'), '1c9c2f5');

  try {
    setUiMode('pro', { silent: true });

    // DoctorPanel: explicit git-hash version 1c9c2f5
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      json: async () => ({
        configDir: 'C:\\mpv\\portable_config',
        mpvVersion: '1c9c2f5',
        mpvFound: true,
        errorCount: 0,
        warningCount: 0,
        infoCount: 0,
        findings: [],
      }),
    });
    render(h(DoctorPanel, { onProposeFix: noop }), root);
    await flushEffects();
    assert.ok(root.textContent.includes('mpv 1c9c2f5'));
    assert.equal(root.textContent.includes('not detected'), false);

    // DoctorPanel: empty mpvVersion + mpvFound=true -> "detected", NEVER "not detected"
    render(null, root);
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      json: async () => ({
        configDir: 'C:\\mpv\\portable_config',
        mpvVersion: '',
        mpvFound: true,
        errorCount: 0,
        warningCount: 0,
        infoCount: 0,
        findings: [],
      }),
    });
    render(h(DoctorPanel, { onProposeFix: noop }), root);
    await flushEffects();
    assert.ok(root.textContent.includes('mpv detected'));
    assert.equal(root.textContent.includes('not detected'), false);

    // PreviewTelemetryBar: versionLine fallback + mpvFound=true -> "mpv 1c9c2f5", NEVER "mpv unknown"
    render(
      h(PreviewTelemetryBar, {
        data: {
          env: { configDir: 'C:\\mpv', mpvBin: 'C:\\mpv\\mpv.exe', mpvFound: true, configSource: 'portable' },
          capabilities: { version: '', versionLine: 'mpv 1c9c2f5 Copyright © 2000-2023', optionCount: 756 },
          catalog: [],
          managedState: { globalOptions: {} },
          mpvConfRevision: { path: '', exists: true, mtimeUnixMilli: 0, sha256: '' },
          managedRevision: { path: '', exists: true, mtimeUnixMilli: 0, sha256: '' },
          preview: IDLE_PREVIEW,
        },
        draft: {},
        isPro: true,
        isDirty: false,
        dirtyCount: 0,
        busy: false,
        showSnaps: false,
        preview: IDLE_PREVIEW,
        targetInstance: null,
        msg: null,
        showStoreNext: false,
        showDoctorReturn: false,
        onDiscardDraft: noop,
        onToggleSnaps: noop,
        onStage: noop,
        onPreviewUpdated: noop,
        onMsg: noop,
        onDismissStoreNext: noop,
        onDismissDoctorReturn: noop,
      }),
      root,
    );
    await flushEffects();
    assert.ok(root.textContent.includes('mpv 1c9c2f5'));
    assert.equal(root.textContent.includes('mpv unknown'), false);

    // SettingsPanel: extracts 1c9c2f5 from versionLine when capabilities.version is empty
    render(null, root);
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      json: async () => ({
        settings: { proxyMode: 'system', autoExitOnIdle: true, idleExitSec: 30 },
        env: {
          os: 'windows',
          arch: 'amd64',
          mpvBin: 'C:\\mpv\\mpv.exe',
          mpvFound: true,
          mpvKind: 'portable',
          configDir: 'C:\\mpv\\portable_config',
          configSource: 'portable',
          isPortable: true,
          pickerSupported: false,
        },
        capabilities: { version: '', versionLine: 'mpv 1c9c2f5 Copyright © 2000-2023', optionCount: 756 },
      }),
    });
    render(h(SettingsPanel, { onQuitStudio: noop }), root);
    await flushEffects();
    assert.ok(root.textContent.includes('Detected mpv 1c9c2f5'));
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});

test('LanguagePresetCard wraps at commas, bridge copy is honest, admin-en has 0 CJK, and CompanionHeader keeps Picture Shaders', async () => {
  const { h, render, LanguagePresetCard, CompanionHeader, formatWrappableLangList, adminEn, adminZhCN } = mod;

  assert.equal(formatWrappableLangList('jpn,ja,en'), 'jpn,\u200Bja,\u200Ben');
  assert.equal(adminEn['overview.bridgeInstalled'], 'mpvhub.lua installed');
  assert.equal(adminZhCN['overview.bridgeInstalled'], 'mpvhub.lua 已安装');

  const adminEnRaw = fs.readFileSync(path.join(webuiDir, 'src', 'i18n', 'locales', 'admin-en.ts'), 'utf8');
  assert.equal(/[\u4E00-\u9FFF]/.test(adminEnRaw), false, 'admin-en.ts must contain zero CJK characters');

  const root = document.createElement('div');
  let selected = null;
  render(
    h(LanguagePresetCard, {
      alang: '',
      slang: '',
      isPro: true,
      onSelectPreset: (a, s) => {
        selected = { a, s };
      },
      onResetDefault: noop,
    }),
    root,
  );
  await flushEffects();

  const codeEls = findElements(root, (el) => el.localName === 'code');
  assert.ok(codeEls.length > 0);
  for (const el of codeEls) {
    assert.equal(el.style.overflowWrap, 'anywhere');
    assert.notEqual(el.style.wordBreak, 'break-all');
    assert.ok(el.textContent.includes(',\u200B'));
  }
  findElements(root, (el) => el.getAttribute('data-preset-id') === 'anime-zh-hans')[0].click();
  assert.equal(selected.a.includes('\u200B'), false);
  assert.equal(selected.s.includes('\u200B'), false);

  const origFetch = globalThis.fetch;
  try {
    globalThis.fetch = async () => ({
      ok: true,
      status: 200,
      json: async () => ({
        packages: [
          { packageId: 'mpvhub/hdr-sharpen', name: 'HDR Sharpen', activePreset: 'off', hasPresets: true },
        ],
      }),
    });
    render(
      h(CompanionHeader, {
        instances: [
          { instanceId: 'w1', mpvPid: 100, mediaTitle: 'Movie.mkv', displayName: 'Movie.mkv', startedAt: 1 },
        ],
        selectedId: 'w1',
        offlineReading: false,
        hasSelectedEntry: false,
        instanceExts: [],
        activeExt: null,
        manifest: null,
        activeTabId: '',
        sseErr: '',
        actionErr: '',
        actionMsg: '',
        onSelectWindow: noop,
        onSelectExt: noop,
        onSwitchTab: noop,
        onReconnectSse: noop,
        onSetActionErr: noop,
        onSetActionMsg: noop,
        onSwitchActiveOffline: noop,
      }),
      root,
    );
    await flushEffects();
    assert.ok(findElements(root, (el) => el.className.includes('comp-header-row'))[0]);
    assert.ok(findElements(root, (el) => el.className.includes('comp-header-actions'))[0]);
    assert.ok(
      findElements(root, (el) => el.localName === 'button' && el.textContent === 'Picture Shaders')[0],
    );
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});

test('ConflictSummaryDisclosure separates normal mpv-default overrides from real conflicts with zero nested parens', async () => {
  const { h, render, ConflictSummaryDisclosure, isDefaultOnlyOverride, setLocale } = mod;
  const root = document.createElement('div');
  const mkConflict = (normKey, winner, others) => ({ normKey, winner, sources: [winner, ...others] });
  const uvuSubNext = mkConflict(
    'j',
    {
      source: 'plugin-script-opt',
      owner: 'uvu/uvu-anime',
      key: 'j',
      command: 'script-binding uvu/sub-next',
      priority: 10,
      wins: true,
    },
    [{ source: 'mpv-default', owner: 'mpv', key: 'j', command: 'cycle sub', priority: 0, wins: false }],
  );
  const uvuSubPrev = mkConflict(
    'shift+j',
    {
      source: 'plugin-script-opt',
      owner: 'uvu/uvu-anime',
      key: 'J',
      command: 'script-binding uvu/sub-prev',
      priority: 10,
      wins: true,
    },
    [{ source: 'mpv-default', owner: 'mpv', key: 'J', command: 'cycle sub down', priority: 0, wins: false }],
  );
  const realConflict = mkConflict(
    'alt+h',
    {
      source: 'user-input-conf',
      owner: 'input.conf',
      key: 'Alt+h',
      command: 'show-text "user overrides plugin"',
      priority: 13,
      lineNo: 7,
      wins: true,
    },
    [
      {
        source: 'plugin-managed',
        owner: 'demo/hdr-sharpen',
        key: 'Alt+h',
        command: 'script-binding hdr_sharpen/toggle',
        priority: 13,
        lineNo: 5,
        wins: false,
      },
    ],
  );

  assert.equal(isDefaultOnlyOverride(uvuSubNext), true);
  assert.equal(isDefaultOnlyOverride(uvuSubPrev), true);
  assert.equal(isDefaultOnlyOverride(realConflict), false);

  try {
    await setLocale('zh-CN', { silent: true, persistLocalStorage: false });
    render(h(ConflictSummaryDisclosure, { conflicts: [uvuSubNext, uvuSubPrev] }), root);
    await flushEffects();
    const zhSummary = findElements(root, (el) => el.localName === 'summary')[0].textContent;
    assert.equal(zhSummary, '2 处键位覆盖了 mpv 默认设置（正常生效）');
    assert.equal(zhSummary.includes('键位冲突'), false);
    assert.ok(root.textContent.includes('实际生效：uvu/uvu-anime（插件脚本选项）'));
    assert.equal(root.textContent.includes('（插件（'), false);
    assert.ok(root.textContent.includes('覆盖了：mpv 默认（cycle sub）'));
    assert.ok(root.textContent.includes('覆盖了：mpv 默认（cycle sub down）'));

    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(h(ConflictSummaryDisclosure, { conflicts: [uvuSubNext, uvuSubPrev] }), root);
    await flushEffects();
    assert.equal(
      findElements(root, (el) => el.localName === 'summary')[0].textContent,
      '2 active override(s) of mpv built-in defaults (normal)',
    );
    assert.ok(root.textContent.includes('Winner: uvu/uvu-anime (Plugin Script Option)'));
    assert.ok(root.textContent.includes('Overrides: mpv Default (cycle sub)'));

    render(h(ConflictSummaryDisclosure, { conflicts: [uvuSubNext, realConflict] }), root);
    await flushEffects();
    assert.equal(
      findElements(root, (el) => el.localName === 'summary')[0].textContent,
      '1 key conflict(s) detected · 1 mpv default override(s)',
    );
    assert.ok(root.textContent.includes('Key Conflicts (1)'));
    assert.ok(root.textContent.includes('mpv Default Overrides (1)'));
    assert.ok(root.textContent.includes('Winner: input.conf L7 (User input.conf)'));
    assert.ok(root.textContent.includes('Overrides: demo/hdr-sharpen (Managed Plugin)'));
    assert.ok(root.textContent.includes('Overrides: mpv Default (cycle sub)'));
    assert.ok(
      root.textContent.indexOf('demo/hdr-sharpen (Managed Plugin)') <
        root.textContent.indexOf('mpv Default (cycle sub)'),
    );
  } finally {
    await setLocale('en', { silent: true, persistLocalStorage: false });
    render(null, root);
  }
});

test('StoreInstalledTab shows per-package Upgrade with SemVer, minMpvVersion gating, and tap isolation', async () => {
  const { h, render, StoreInstalledTab } = mod;
  const root = document.createElement('div');
  const art = [{ os: 'any', arch: 'any', url: 'https://example.test/p.tar.gz', sha256: 'a'.repeat(64) }];
  const mkPkg = (id, name, version, extra = {}) => ({
    id,
    name,
    summary: name,
    category: 'script',
    version,
    artifacts: art,
    ...extra,
  });
  const mkLocked = (id, version, sourceId = 'official') => ({
    id,
    version,
    sourceId,
    status: 'enabled',
    installReason: 'explicit',
    files: [],
  });
  const pkgById = {
    'demo/up': mkPkg('demo/up', 'Up Plugin', '1.2.0'),
    'demo/old-mpv': mkPkg('demo/old-mpv', 'Modern Plugin', '2.0.0', { minMpvVersion: '0.40.0' }),
    'demo/current': mkPkg('demo/current', 'Current Plugin', '1.0.0'),
    'demo/other-tap': mkPkg('demo/other-tap', 'Other Tap', '3.0.0'),
  };
  const installedList = [
    mkLocked('demo/up', '1.0.0', 'official'),
    mkLocked('demo/old-mpv', '1.0.0', 'official'),
    mkLocked('demo/current', '1.0.0', 'official'),
    mkLocked('demo/other-tap', '1.0.0', 'thirdparty'),
  ];
  const plans = [];

  render(
    h(StoreInstalledTab, {
      installedList,
      pkgById,
      env: { activeTapId: 'official', os: 'windows', arch: 'amd64', mpvVersion: '0.38.0' },
      shaderActiveMap: {},
      busy: false,
      onBusyChange: noop,
      onSetMessages: noop,
      onShaderActiveMapChange: noop,
      onConfigure: noop,
      onTogglePackage: noop,
      onRequestPlan: (req, title) => plans.push({ req, title }),
    }),
    root,
  );
  await flushEffects();

  const upgradeBtns = findElements(root, (el) => el.localName === 'button' && el.textContent === 'Upgrade');
  assert.equal(upgradeBtns.length, 2, 'Only same-tap newer packages render Upgrade button');
  assert.equal(upgradeBtns[0].className.includes('primary'), true);
  assert.equal(upgradeBtns[0].getAttribute('disabled'), null);
  assert.notEqual(upgradeBtns[1].getAttribute('disabled'), null);
  assert.equal(upgradeBtns[1].getAttribute('title'), 'Requires mpv >= 0.40.0');
  assert.ok(root.textContent.includes('→ v1.2.0'));
  assert.ok(root.textContent.includes('→ v2.0.0'));
  assert.ok(root.textContent.includes('Requires mpv >= 0.40.0'));
  assert.equal(root.textContent.includes('→ v3.0.0'), false);

  upgradeBtns[0].click();
  assert.deepEqual(plans, [{ req: { packages: ['demo/up'] }, title: 'Up Plugin' }]);
  render(null, root);
});
