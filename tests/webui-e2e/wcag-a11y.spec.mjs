import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { attachPageGuards, createStudioEnv, startCompanionFromAdmin } from './harness.mjs';

const WCAG_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'];

async function settleTransitions(page) {
  await page.evaluate(async () => {
    const anims = document.getAnimations?.() || [];
    await Promise.allSettled(anims.map((a) => a.finished));
  });
}

async function scanAxeScope(page, scopeName, allFailures) {
  await settleTransitions(page);
  const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS).analyze();
  for (const v of results.violations) {
    const nodes = v.nodes.map((n) => `${n.target.join(' ')} :: ${n.failureSummary}`).join(' | ');
    allFailures.push(`${scopeName} -> [${v.id}] (${v.impact}) ${v.help}: ${nodes}`);
  }
}

async function setCompanionTheme(page, targetTheme) {
  const btn = page.locator('button[title="Switch theme (Auto / Light / Dark)"]');
  for (let i = 0; i < 4; i++) {
    const cur = await page.locator('html').getAttribute('data-theme');
    if (cur === targetTheme) return;
    await btn.click();
  }
  await expect(page.locator('html')).toHaveAttribute('data-theme', targetTheme);
}

async function auditShortcutsScopes(adminPage, adminGuards, theme, allFailures) {
  // 1. Simple mode Shortcuts
  await adminPage.getByRole('button', { name: 'Simple', exact: true }).click();
  await adminPage.locator('aside nav button', { hasText: 'Shortcuts' }).click();
  await expect(adminPage.getByRole('heading', { name: 'Keyboard & Mouse Shortcuts' })).toBeVisible();
  await scanAxeScope(adminPage, `Admin:Shortcuts:Simple [${theme}]`, allFailures);

  // 2. Pro mode Keybindings
  await adminPage.getByRole('button', { name: 'Pro', exact: true }).click();
  await expect(adminPage.getByRole('heading', { name: 'input.conf Keybindings Manager' })).toBeVisible();
  await scanAxeScope(adminPage, `Admin:Shortcuts:Pro [${theme}]`, allFailures);

  // 3. Key Recorder open (banner + quick-pick chips + sr-only live region)
  const composerRecordBtn = adminPage
    .locator('section[aria-labelledby="ic-user-title"]')
    .getByRole('button', { name: 'Record Key' })
    .last();
  await composerRecordBtn.click();
  await expect(adminPage.locator('.key-recorder-banner')).toBeVisible();
  await scanAxeScope(adminPage, `Admin:Shortcuts:KeyRecorder [${theme}]`, allFailures);
  await adminPage.keyboard.press('Escape');
  await expect(adminPage.locator('.key-recorder-banner')).toHaveCount(0);

  // 4. High-Risk Confirmation Modal open (via 422 high_risk_confirmation_required)
  await adminPage.locator('#ic-composer-key').fill('F11');
  await adminPage.locator('#ic-composer-cmd').fill('run "echo" "audit"');
  await adminPage.getByRole('button', { name: 'Add Binding' }).click();
  await adminPage.getByRole('button', { name: 'Preview Diff & Save' }).click();
  const stageDialog = adminPage.getByRole('dialog');
  await expect(stageDialog).toBeVisible();
  await adminGuards.withExpectedHttpErrors([422], async () => {
    await stageDialog.getByRole('button', { name: 'Confirm & Save input.conf' }).click();
    await expect(adminPage.locator('#ic-hr-title')).toBeVisible();
  });
  await scanAxeScope(adminPage, `Admin:Shortcuts:HighRiskModal [${theme}]`, allFailures);
  await adminPage.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  await expect(adminPage.locator('#ic-stage-title')).toBeVisible();
  await adminPage.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  await expect(adminPage.getByRole('dialog')).toHaveCount(0);
  await adminPage.getByRole('button', { name: 'Discard' }).click();

  // 5. Live Bindings Inspector table
  await adminPage.getByRole('tab', { name: 'Live Inspector' }).click();
  await expect(adminPage.locator('table.ic-table')).toBeVisible();
  await scanAxeScope(adminPage, `Admin:Shortcuts:LiveInspector [${theme}]`, allFailures);
  await adminPage.getByRole('tab', { name: 'Custom & Plugins' }).click();
}

test.describe('WCAG 2.1 AA Automated Accessibility Audit (Light + Dark)', () => {
  test('zero axe-core violations across all Admin tabs (incl. Shortcuts & Language Presets) and Companion views in Light & Dark themes', async ({
    browser,
  }) => {
    test.setTimeout(120_000);
    const env = await createStudioEnv({ withWindows: true, windowCount: 2, withBridge: true });
    let adminCtx;
    let phoneCtx;
    try {
      adminCtx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        locale: 'en-US',
        reducedMotion: 'reduce',
      });
      const adminPage = await adminCtx.newPage();
      const adminGuards = await attachPageGuards(adminPage);

      await adminPage.goto(env.bootstrapUrl, { waitUntil: 'domcontentloaded' });
      await expect(adminPage.locator('aside nav')).toBeVisible();
      await adminPage.getByRole('button', { name: 'Pro', exact: true }).click();
      await expect(adminPage.getByRole('button', { name: 'Pro', exact: true })).toHaveAttribute('aria-pressed', 'true');

      // Start Companion once so Phone Companion tab renders the active QR/PIN controls
      const { companionUrl, pin } = await startCompanionFromAdmin(adminPage);

      const adminTabs = [
        {
          name: 'Overview',
          nav: () => adminPage.locator('aside nav button', { hasText: /^Overview/ }),
          ready: () => expect(adminPage.getByRole('heading', { name: 'Runtime Overview' })).toBeVisible(),
        },
        {
          name: 'Doctor',
          nav: () => adminPage.locator('aside nav button', { hasText: 'Config Doctor' }),
          ready: () => expect(adminPage.getByRole('button', { name: 'Copy Diagnostic Report' })).toBeVisible(),
        },
        {
          name: 'MpvConf',
          nav: () => adminPage.locator('aside nav button', { hasText: 'mpv Config' }),
          ready: async () => {
            await expect(adminPage.getByRole('button', { name: 'Preview Diff & Dry-run' })).toBeVisible();
            await expect(adminPage.locator('#mpvconf-lang-presets-title')).toBeVisible();
          },
        },
        {
          name: 'Store',
          nav: () => adminPage.locator('aside nav button', { hasText: 'Plugins & Recipes' }),
          ready: () => expect(adminPage.getByText('Cinema OSC')).toBeVisible(),
        },
        {
          name: 'Companion',
          nav: () => adminPage.locator('aside nav button', { hasText: 'Phone Companion' }),
          ready: () => expect(adminPage.locator('#comp-phone-url')).toBeVisible(),
        },
        {
          name: 'Settings',
          nav: () => adminPage.locator('aside nav button', { hasText: 'Settings' }),
          ready: () => expect(adminPage.getByRole('button', { name: 'Save Settings' }).first()).toBeVisible(),
        },
        {
          name: 'Live ExtPanel',
          nav: () => adminPage.locator('aside button.nav-item', { hasText: 'Demo Companion' }),
          ready: () => expect(adminPage.getByText('Live Preview')).toBeVisible(),
        },
      ];

      const allFailures = [];
      for (const theme of ['light', 'dark']) {
        const title = theme === 'light' ? 'Warm Light' : 'Cinema Dark';
        await adminPage.locator(`aside button[title="${title}"]`).click();
        await expect(adminPage.locator('html')).toHaveAttribute('data-theme', theme);
        for (const tab of adminTabs) {
          await tab.nav().click();
          await tab.ready();
          await scanAxeScope(adminPage, `Admin:${tab.name} [${theme}]`, allFailures);
        }
        await auditShortcutsScopes(adminPage, adminGuards, theme, allFailures);
      }

      // Companion Mobile (390x844): Pairing + Paired tabs in BOTH Light & Dark themes
      phoneCtx = await browser.newContext({
        viewport: { width: 390, height: 844 },
        locale: 'en-US',
        reducedMotion: 'reduce',
      });
      const phonePage = await phoneCtx.newPage();
      const phoneGuards = await attachPageGuards(phonePage);

      await phoneGuards.withExpectedAuthErrors(async () => {
        await phonePage.goto(companionUrl, { waitUntil: 'domcontentloaded' });
        await expect(phonePage.getByRole('heading', { name: 'Pair mpvhub Phone Companion' })).toBeVisible();
      });

      for (const theme of ['light', 'dark']) {
        await setCompanionTheme(phonePage, theme);
        await scanAxeScope(phonePage, `Companion:Pairing [${theme}]`, allFailures);
      }

      await phonePage.getByLabel('Enter 6-digit pairing code').fill(pin);
      await phonePage.getByRole('button', { name: 'Pair Device' }).click();
      await expect(phonePage.getByText('Windows (2)')).toBeVisible();

      for (const theme of ['light', 'dark']) {
        await setCompanionTheme(phonePage, theme);

        await phonePage.getByRole('tab', { name: 'Live Controls' }).click();
        await expect(phonePage.getByText('Demo Extension Controls')).toBeVisible();
        const shadersBtn = phonePage.getByRole('button', { name: 'Picture Shaders' });
        if ((await shadersBtn.getAttribute('aria-expanded')) !== 'true') await shadersBtn.click();
        await expect(phonePage.locator('#comp-shaders-panel')).toBeVisible();
        await scanAxeScope(phonePage, `Companion:Controls+Shaders [${theme}]`, allFailures);
        await shadersBtn.click();

        await phonePage.getByRole('tab', { name: 'Media Browser' }).click();
        await expect(phonePage.getByText('01_Alpine_Cinema_21x9_HDR.mkv')).toBeVisible();
        await scanAxeScope(phonePage, `Companion:Browser [${theme}]`, allFailures);

        await phonePage.getByRole('tab', { name: 'Episode Feed' }).click();
        await expect(phonePage.locator('button.spoiler')).toBeVisible();
        await scanAxeScope(phonePage, `Companion:Feed [${theme}]`, allFailures);
      }

      expect(allFailures, `WCAG 2.1 AA violations (${allFailures.length}):\n${allFailures.join('\n')}`).toEqual([]);
      adminGuards.assertClean();
      phoneGuards.assertClean();
    } finally {
      if (phoneCtx) await phoneCtx.close();
      if (adminCtx) await adminCtx.close();
      await env.close();
    }
  });
});
