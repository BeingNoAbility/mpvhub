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

test('LanguagePresetCard matches 6 EN/ZH presets, resets to default, shows Custom badge, and honest copy', async () => {
  const { h, render, LanguagePresetCard, FALLBACK_LANGUAGE_PRESETS, matchLanguagePreset } = mod;

  assert.equal(FALLBACK_LANGUAGE_PRESETS.length, 6);
  assert.deepEqual(
    FALLBACK_LANGUAGE_PRESETS.map((p) => p.id),
    ['anime-zh-hans', 'anime-zh-hant', 'anime-en', 'zh-hans', 'zh-hant', 'en-priority'],
  );
  assert.deepEqual(matchLanguagePreset(FALLBACK_LANGUAGE_PRESETS, '', ''), {
    activePresetId: null,
    isDefault: true,
    isCustom: false,
  });
  assert.deepEqual(
    matchLanguagePreset(FALLBACK_LANGUAGE_PRESETS, 'jpn, ja, en, eng', 'en, eng, en-US, en-GB'),
    { activePresetId: 'anime-en', isDefault: false, isCustom: false },
  );
  assert.deepEqual(matchLanguagePreset(FALLBACK_LANGUAGE_PRESETS, 'deu,en', 'fr'), {
    activePresetId: null,
    isDefault: false,
    isCustom: true,
  });

  const root = document.createElement('div');
  let selected = null;
  let resets = 0;

  render(
    h(LanguagePresetCard, {
      alang: '',
      slang: '',
      isPro: false,
      onSelectPreset: (a, s) => {
        selected = { a, s };
      },
      onResetDefault: () => {
        resets += 1;
      },
    }),
    root,
  );
  await flushEffects();

  assert.ok(root.textContent.includes('Applies to newly loaded files / next playback'));
  assert.ok(root.textContent.includes('mpv Default'));

  const presetBtns = findElements(root, (el) => el.getAttribute('data-preset-id') !== null);
  assert.equal(presetBtns.length, 6);
  const animeHansBtn = presetBtns.find((el) => el.getAttribute('data-preset-id') === 'anime-zh-hans');
  assert.ok(animeHansBtn);
  animeHansBtn.click();
  assert.deepEqual(selected, {
    a: 'jpn,ja,zh-Hans,zh-CN,zh,chi,zho,en',
    s: 'zh-Hans,zh-CN,chs,sc,zh,chi,zho,zh-Hant,cht,tc,en',
  });

  // Re-render with active preset -> pressed + Reset enabled
  render(
    h(LanguagePresetCard, {
      alang: selected.a,
      slang: selected.s,
      isPro: true,
      onSelectPreset: () => {},
      onResetDefault: () => {
        resets += 1;
      },
    }),
    root,
  );
  await flushEffects();
  const activeBtn = findElements(root, (el) => el.getAttribute('data-preset-id') === 'anime-zh-hans')[0];
  assert.equal(activeBtn.getAttribute('aria-pressed'), 'true');
  const resetBtn = findElements(
    root,
    (el) => el.localName === 'button' && el.textContent.includes('Reset to Default'),
  )[0];
  assert.ok(resetBtn);
  assert.equal(resetBtn.getAttribute('disabled'), null);
  resetBtn.click();
  assert.equal(resets, 1);

  // Hand-edited custom values -> automatic Custom badge; canReset=false disables Reset (unmanaged user mpv.conf)
  render(
    h(LanguagePresetCard, {
      alang: 'kor,ja',
      slang: 'ko,en',
      isPro: false,
      canReset: false,
      onSelectPreset: () => {},
      onResetDefault: () => {},
    }),
    root,
  );
  await flushEffects();
  assert.ok(root.textContent.includes('Custom'));
  assert.ok(root.textContent.includes('kor,ja'));
  assert.ok(root.textContent.includes('ko,en'));
  const disabledResetBtn = findElements(
    root,
    (el) => el.localName === 'button' && el.textContent.includes('Reset to Default'),
  )[0];
  assert.notEqual(disabledResetBtn.getAttribute('disabled'), null);

  render(null, root);
});

test('KeyRecorderControl enforces WCAG Escape cancel + focus restore, quick-pick chips, and Shift+SPACE warning', async () => {
  const { h, render, KeyRecorderControl, MPV_QUICK_PICK_KEYS } = mod;
  const root = document.createElement('div');
  const changes = [];

  render(
    h(KeyRecorderControl, {
      value: 'SPACE',
      label: 'Play / Pause',
      allowManualInput: false,
      onChange: (k) => changes.push(k),
    }),
    root,
  );
  await flushEffects();

  const triggerBtn = findElements(
    root,
    (el) => el.localName === 'button' && el.textContent.includes('Record Key'),
  )[0];
  assert.ok(triggerBtn);
  assert.equal(triggerBtn.getAttribute('aria-pressed'), 'false');

  // Enter recording mode -> visible prompt + aria-live + all 8 quick-pick chips
  triggerBtn.click();
  await flushEffects();
  assert.equal(triggerBtn.getAttribute('aria-pressed'), 'true');
  assert.ok(root.textContent.includes('Press any key to bind, or Escape to cancel'));
  const liveRegions = findElements(root, (el) => el.getAttribute('aria-live') === 'polite');
  assert.equal(
    liveRegions.length,
    1,
    'Must have exactly one polite live region to prevent double announcement',
  );

  const chipBtns = findElements(root, (el) => el.localName === 'button' && el.className.includes('key-chip'));
  assert.equal(chipBtns.length, MPV_QUICK_PICK_KEYS.length);

  // Move focus elsewhere, then press Escape -> cancels recording and restores focus to trigger button
  const otherEl = document.createElement('button');
  otherEl.focus();
  assert.equal(document.activeElement, otherEl);

  let escPrevented = false;
  window.dispatchEvent({
    type: 'keydown',
    key: 'Escape',
    code: 'Escape',
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    metaKey: false,
    preventDefault() {
      escPrevented = true;
    },
    stopPropagation() {},
  });
  await flushEffects();
  assert.equal(escPrevented, true);
  assert.equal(changes.length, 0);
  assert.equal(triggerBtn.getAttribute('aria-pressed'), 'false');
  assert.equal(document.activeElement, triggerBtn);

  // Re-enter recording and pick MBTN_RIGHT chip -> binds + restores focus
  triggerBtn.click();
  await flushEffects();
  const mbtnChip = findElements(
    root,
    (el) =>
      el.localName === 'button' && el.className.includes('key-chip') && el.textContent.includes('MBTN_RIGHT'),
  )[0];
  assert.ok(mbtnChip);
  otherEl.focus();
  mbtnChip.click();
  await flushEffects();
  assert.deepEqual(changes, ['MBTN_RIGHT']);
  assert.equal(triggerBtn.getAttribute('aria-pressed'), 'false');
  assert.equal(document.activeElement, triggerBtn);

  // Re-enter recording and press Ctrl+k -> captures Ctrl+k and restores focus
  triggerBtn.click();
  await flushEffects();
  otherEl.focus();
  window.dispatchEvent({
    type: 'keydown',
    key: 'k',
    code: 'KeyK',
    ctrlKey: true,
    altKey: false,
    shiftKey: false,
    metaKey: false,
    preventDefault() {},
    stopPropagation() {},
  });
  await flushEffects();
  assert.deepEqual(changes, ['MBTN_RIGHT', 'Ctrl+k']);
  assert.equal(document.activeElement, triggerBtn);

  // Shift+SPACE and Shift+1 show inline mpv Shift-strip warning
  render(
    h(KeyRecorderControl, {
      value: 'Shift+SPACE',
      label: 'Play / Pause',
      allowManualInput: true,
      onChange: () => {},
    }),
    root,
  );
  await flushEffects();
  assert.ok(root.textContent.includes('mpv strips Shift from Shift+SPACE'));

  render(
    h(KeyRecorderControl, {
      value: 'Shift+1',
      label: 'Profile',
      allowManualInput: true,
      onChange: () => {},
    }),
    root,
  );
  await flushEffects();
  assert.ok(root.textContent.includes('mpv strips Shift from Shift+0..9'));

  render(null, root);
});

test('InputConfPanel renders Simple & Pro modes, live inspector, and handles 422 high_risk_confirmation_required modal', async () => {
  const { h, render, InputConfPanel, setUiMode } = mod;
  const origFetch = globalThis.fetch;
  const root = document.createElement('div');
  const commitBodies = [];

  const mockState = {
    env: { configDir: '/cfg/mpv', mpvBin: 'mpv', mpvFound: true, configSource: 'online' },
    fileRevision: { path: '/cfg/mpv/input.conf', exists: true, mtimeUnixMilli: 1000, sha256: 'rev-1' },
    userBindings: [
      {
        lineNo: 2,
        kind: 'binding',
        raw: 'F8 run "echo hi"',
        key: 'F8',
        normKey: 'f8',
        command: 'run "echo hi"',
        risk: { level: 'high', verbs: ['run'], reasons: ['Executes external OS process'] },
      },
    ],
    managedBindings: [
      {
        pluginId: 'mpvhub/uosc',
        command: 'script-binding uosc/menu',
        defaultKey: 'MBTN_RIGHT',
        effectiveKey: 'MBTN_RIGHT',
        mode: 'press',
        disabled: false,
        overridden: false,
      },
    ],
    scriptOptBindings: [
      {
        pluginId: 'mpvhub/uvu-anime',
        optionKey: 'toggle_key',
        command: 'script-binding uvu/toggle',
        defaultKey: 'Alt+u',
        effectiveKey: 'Alt+u',
        mode: 'press',
      },
    ],
    hostBridgeBinding: { installed: true, openKey: 'Ctrl+,', command: 'script-message mpvhub-open' },
    conflicts: [
      {
        normKey: 'mbtn_right',
        winner: {
          source: 'plugin-managed',
          owner: 'mpvhub/uosc',
          key: 'MBTN_RIGHT',
          command: 'script-binding uosc/menu',
          priority: 13,
          wins: true,
        },
        sources: [],
      },
    ],
    catalog: [
      {
        id: 'play-pause',
        category: 'playback',
        defaultKey: 'SPACE',
        command: 'cycle pause',
        labelEn: 'Play / Pause',
        labelZh: '播放 / 暂停',
        descEn: 'Toggle playback pause state.',
        descZh: '切换视频播放或暂停状态。',
      },
    ],
    pluginTargets: [
      {
        pluginId: 'mpvhub/hold-speed',
        command: 'script-binding hold_speed/hold',
        defaultKey: 'RIGHT',
        mode: 'hold',
        labelEn: 'Hold 2x Speed',
      },
    ],
    snapshots: [{ id: 'snap-1', reason: 'inputconf-commit', createdAt: 1700000000 }],
    attachedWindows: [{ windowId: 'win-1', displayName: 'mpv #1', mpvPid: 4242 }],
  };

  try {
    setUiMode('simple', { silent: true });
    globalThis.fetch = async (url, init = {}) => {
      const u = String(url);
      if (u === '/api/admin/inputconf') {
        return { ok: true, status: 200, json: async () => mockState };
      }
      if (u.startsWith('/api/admin/inputconf/live')) {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            windowId: 'win-1',
            mpvConfigDir: '/cfg/mpv',
            mpvInputConf: '/custom/input.conf',
            customInputConf: true,
            bindings: [{ key: 'SPACE', cmd: 'cycle pause', section: 'default', priority: 0, is_weak: true }],
          }),
        };
      }
      if (u === '/api/admin/inputconf/stage') {
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ok: true,
            diff: '@@ -1 +1,2 @@\n+F9 run "/bin/sh"',
            dryRun: {
              ok: true,
              exitCode: 0,
              issues: [
                {
                  severity: 'warning',
                  file: 'input.conf',
                  line: 1,
                  message: '[pre-existing] legacy warning',
                },
              ],
            },
            highRiskChanges: [
              {
                op: 'upsert',
                lineNo: 3,
                key: 'F9',
                command: 'run "/bin/sh"',
                risk: { level: 'high', verbs: ['run'], reasons: ['Executes external OS command'] },
              },
            ],
            restartRequired: true,
            restartReasons: ['high_risk_binding'],
          }),
        };
      }
      if (u === '/api/admin/inputconf/commit') {
        const parsed = JSON.parse(String(init.body || '{}'));
        commitBodies.push(parsed);
        if (!parsed.acknowledgeHighRisk) {
          return {
            ok: false,
            status: 422,
            statusText: 'Unprocessable Entity',
            json: async () => ({
              error: 'high_risk_confirmation_required',
              highRiskChanges: [
                {
                  op: 'upsert',
                  lineNo: 3,
                  key: 'F9',
                  command: 'run "/bin/sh"',
                  risk: { level: 'high', verbs: ['run'], reasons: ['Executes external OS command'] },
                },
              ],
            }),
          };
        }
        return {
          ok: true,
          status: 200,
          json: async () => ({
            ...mockState,
            liveAppliedWindows: 0,
            restartRequired: true,
            restartReasons: ['high_risk_binding'],
          }),
        };
      }
      return { ok: true, status: 200, json: async () => ({}) };
    };

    const openedStore = [];
    render(
      h(InputConfPanel, {
        instances: [],
        onOpenStorePkg: (pkgId, tab) => openedStore.push([pkgId, tab]),
      }),
      root,
    );
    await flushEffects();

    // Simple mode displays presets, High-Risk badge, Track A Edit Plugin Shortcut, Track B weak links
    assert.ok(root.textContent.includes('Keyboard & Mouse Shortcuts'));
    assert.ok(root.textContent.includes('Play / Pause'));
    assert.ok(root.textContent.includes('High-Risk (OS Exec)'));
    assert.ok(root.textContent.includes('Edit Plugin Shortcut'));
    assert.ok(root.textContent.includes('mpvhub/uvu-anime'));
    assert.ok(root.textContent.includes('mpvhub.lua'));

    const editPluginBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Edit Plugin Shortcut'),
    )[0];
    editPluginBtn.click();
    assert.deepEqual(openedStore, [['mpvhub/uosc', 'shortcuts']]);

    // Switch to Pro mode -> 3 sub-tabs + Live Inspector + custom composer -> Stage -> 422 High-Risk Modal
    setUiMode('pro', { silent: true });
    await flushEffects();
    assert.ok(root.textContent.includes('input.conf Keybindings Manager'));
    assert.ok(root.textContent.includes('Live Inspector'));

    // Click Live Inspector tab and verify custom --input-conf notice
    const liveTabBtn = findElements(
      root,
      (el) => el.getAttribute('role') === 'tab' && el.textContent.includes('Live Inspector'),
    )[0];
    liveTabBtn.click();
    await flushEffects();
    assert.ok(root.textContent.includes('/custom/input.conf'));
    assert.ok(root.textContent.includes('cycle pause'));

    // Return to Custom & Plugins tab and add a high-risk binding via Pro composer
    const bindingsTabBtn = findElements(
      root,
      (el) => el.getAttribute('role') === 'tab' && el.textContent.includes('Custom & Plugins'),
    )[0];
    bindingsTabBtn.click();
    await flushEffects();

    const keyInput = findElements(root, (el) => el.getAttribute('id') === 'ic-composer-key')[0];
    const cmdInput = findElements(root, (el) => el.getAttribute('id') === 'ic-composer-cmd')[0];
    keyInput.value = 'F9';
    keyInput.dispatchEvent({ type: 'input', target: keyInput });
    cmdInput.value = 'run "/bin/sh"';
    cmdInput.dispatchEvent({ type: 'input', target: cmdInput });
    await flushEffects();

    const addBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Add Binding'),
    )[0];
    addBtn.click();
    await flushEffects();

    const stageBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Preview Diff & Save'),
    )[0];
    stageBtn.click();
    await flushEffects();

    // Stage modal shows [pre-existing] warning without blocking Commit
    assert.ok(root.textContent.includes('[pre-existing] legacy warning'));
    const commitBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Confirm & Save input.conf'),
    )[0];
    assert.equal(commitBtn.getAttribute('disabled'), null);
    commitBtn.click();
    await flushEffects();

    // First commit triggers HTTP 422 high_risk_confirmation_required modal
    assert.equal(commitBodies.length, 1);
    assert.equal(commitBodies[0].acknowledgeHighRisk, undefined);
    assert.ok(root.textContent.includes('High-Risk Keybinding Confirmation Required'));
    assert.ok(root.textContent.includes('Executes external OS command'));

    const hrConfirmBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Acknowledge & Save High-Risk Bindings'),
    )[0];
    assert.notEqual(
      hrConfirmBtn.getAttribute('disabled'),
      null,
      'Confirm button must stay disabled until acknowledged',
    );

    const ackBox = findElements(root, (el) => el.getAttribute('id') === 'ic-hr-ack-check')[0];
    ackBox.checked = true;
    ackBox.dispatchEvent({ type: 'change', target: ackBox });
    await flushEffects();

    hrConfirmBtn.click();
    await flushEffects();

    assert.equal(commitBodies.length, 2);
    assert.equal(commitBodies[1].acknowledgeHighRisk, true);
    assert.ok(root.textContent.includes('Takes effect on next mpv restart'));

    // Open snapshots drawer and trigger input.conf rollback
    let rollbackSnapId = '';
    globalThis.fetch = async (url, init = {}) => {
      if (String(url) === '/api/admin/inputconf/rollback') {
        rollbackSnapId = JSON.parse(String(init.body || '{}')).snapshotId;
        return { ok: true, status: 200, json: async () => mockState };
      }
      return { ok: true, status: 200, json: async () => mockState };
    };
    const snapsBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent.includes('Snapshots (1)'),
    )[0];
    snapsBtn.click();
    await flushEffects();
    const rollbackBtn = findElements(
      root,
      (el) => el.localName === 'button' && el.textContent === 'Rollback',
    )[0];
    rollbackBtn.click();
    await flushEffects();
    assert.equal(rollbackSnapId, 'snap-1');
    assert.ok(root.textContent.includes('Rolled back input.conf to snapshot snap-1'));
  } finally {
    render(null, root);
    globalThis.fetch = origFetch;
  }
});

test('resolvePresetState prevents cross-preset hijacking between mouse/wheel and keyboard actions', () => {
  const { resolvePresetState, normalizeKeyToken } = mod;
  const mkRow = (draftId, lineNo, key, command) => ({
    draftId,
    lineNo,
    section: '',
    key,
    normKey: normalizeKeyToken(key),
    command,
    comment: '',
    isIgnore: command.trim().toLowerCase() === 'ignore',
    isHighRisk: false,
    riskReasons: [],
    pendingKind: 'none',
  });
  const catalog = [
    {
      id: 'play-pause',
      category: 'playback',
      defaultKey: 'SPACE',
      command: 'cycle pause',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
    },
    {
      id: 'seek-forward',
      category: 'playback',
      defaultKey: 'RIGHT',
      command: 'seek 5',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
      altCommands: [
        { command: 'seek 3', labelEn: '', labelZh: '' },
        { command: 'seek 5', labelEn: '', labelZh: '' },
      ],
    },
    {
      id: 'fullscreen',
      category: 'playback',
      defaultKey: 'f',
      command: 'cycle fullscreen',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
    },
    {
      id: 'wheel-up',
      category: 'volume-mouse',
      defaultKey: 'WHEEL_UP',
      command: 'add volume 2',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
      altCommands: [
        { command: 'add volume 2', labelEn: '', labelZh: '' },
        { command: 'add volume 5', labelEn: '', labelZh: '' },
        { command: 'seek 5', labelEn: '', labelZh: '' },
      ],
    },
    {
      id: 'volume-up',
      category: 'volume-mouse',
      defaultKey: '0',
      command: 'add volume 2',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
      altCommands: [
        { command: 'add volume 2', labelEn: '', labelZh: '' },
        { command: 'add volume 5', labelEn: '', labelZh: '' },
      ],
    },
    {
      id: 'mbtn-left-dbl',
      category: 'volume-mouse',
      defaultKey: 'MBTN_LEFT_DBL',
      command: 'cycle fullscreen',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
      altCommands: [
        { command: 'cycle fullscreen', labelEn: '', labelZh: '' },
        { command: 'cycle pause', labelEn: '', labelZh: '' },
      ],
    },
    {
      id: 'mbtn-right',
      category: 'volume-mouse',
      defaultKey: 'MBTN_RIGHT',
      command: 'cycle pause',
      labelEn: '',
      labelZh: '',
      descEn: '',
      descZh: '',
      altCommands: [{ command: 'cycle pause', labelEn: '', labelZh: '' }],
    },
  ];
  const byId = Object.fromEntries(catalog.map((a) => [a.id, a]));

  // 1. WHEEL_UP seek 5 customizes wheel-up ONLY, never hijacks seek-forward (RIGHT)
  const wheelSeekRows = [mkRow('line-1', 1, 'WHEEL_UP', 'seek 5')];
  const wheelSeek = resolvePresetState(byId['wheel-up'], wheelSeekRows, {}, catalog);
  assert.equal(wheelSeek.isCustomized, true);
  assert.equal(wheelSeek.activeKey, 'WHEEL_UP');
  assert.equal(wheelSeek.activeCmd, 'seek 5');
  assert.deepEqual(wheelSeek.matchedDraftIds, ['line-1']);
  const seekFwd = resolvePresetState(byId['seek-forward'], wheelSeekRows, {}, catalog);
  assert.equal(seekFwd.isCustomized, false);
  assert.equal(seekFwd.activeKey, 'RIGHT');
  assert.deepEqual(seekFwd.matchedDraftIds, []);

  // 2. WHEEL_UP add volume 5 customizes wheel-up ONLY, never hijacks volume-up (0)
  const wheelVolRows = [mkRow('line-2', 2, 'WHEEL_UP', 'add volume 5')];
  assert.equal(resolvePresetState(byId['wheel-up'], wheelVolRows, {}, catalog).isCustomized, true);
  const volUp = resolvePresetState(byId['volume-up'], wheelVolRows, {}, catalog);
  assert.equal(volUp.isCustomized, false);
  assert.equal(volUp.activeKey, '0');
  assert.deepEqual(volUp.matchedDraftIds, []);

  // 3. p cycle pause & F11 cycle fullscreen customize keyboard presets ONLY, never hijack MBTN_RIGHT or MBTN_LEFT_DBL
  const kbRows = [mkRow('line-3', 3, 'p', 'cycle pause'), mkRow('line-4', 4, 'F11', 'cycle fullscreen')];
  const playPause = resolvePresetState(byId['play-pause'], kbRows, {}, catalog);
  assert.equal(playPause.isCustomized, true);
  assert.equal(playPause.activeKey, 'p');
  const fs = resolvePresetState(byId.fullscreen, kbRows, {}, catalog);
  assert.equal(fs.isCustomized, true);
  assert.equal(fs.activeKey, 'F11');
  const mbtnRight = resolvePresetState(byId['mbtn-right'], kbRows, {}, catalog);
  assert.equal(mbtnRight.isCustomized, false);
  assert.equal(mbtnRight.activeKey, 'MBTN_RIGHT');
  assert.deepEqual(mbtnRight.matchedDraftIds, []);
  const mbtnDbl = resolvePresetState(byId['mbtn-left-dbl'], kbRows, {}, catalog);
  assert.equal(mbtnDbl.isCustomized, false);
  assert.equal(mbtnDbl.activeKey, 'MBTN_LEFT_DBL');
  assert.deepEqual(mbtnDbl.matchedDraftIds, []);
});
