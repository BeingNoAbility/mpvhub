import { expect, test } from '@playwright/test';
import { attachPageGuards, createStudioEnv } from './harness.mjs';

const ANIME_ZH_HANS_ALANG = 'jpn,ja,zh-Hans,zh-CN,zh,chi,zho,en';
const ANIME_ZH_HANS_SLANG = 'zh-Hans,zh-CN,chs,sc,zh,chi,zho,zh-Hant,cht,tc,en';

test.describe('v1.4.0 Language Presets & Unified input.conf Keybindings E2E (100% offline)', () => {
  test('Track 2 slang/alang presets & Track 1 Shortcuts, Key Recorder SC 2.1.2, 422 High-Risk Modal, Live Inspector & Rollback', async ({
    browser,
  }) => {
    const env = await createStudioEnv({ withWindows: true, windowCount: 1, withBridge: true });
    let ctx;
    try {
      ctx = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        locale: 'en-US',
        reducedMotion: 'reduce',
      });
      const page = await ctx.newPage();
      const guards = await attachPageGuards(page);

      await page.goto(env.bootstrapUrl, { waitUntil: 'domcontentloaded' });
      await expect(page.locator('aside nav')).toBeVisible();

      // =====================================================================
      // Track 2: MpvConfPanel LanguagePresetCard (6 presets, Stage/Commit, Custom, Reset)
      // =====================================================================
      await page.locator('aside nav button', { hasText: /Playback & Video|mpv Config/ }).click();
      const langSection = page.locator('section[aria-labelledby="mpvconf-lang-presets-title"]');
      await expect(langSection).toBeVisible();
      await expect(langSection.locator('button[data-preset-id]')).toHaveCount(6);
      await expect(langSection.getByText('Applies to newly loaded files / next playback')).toBeVisible();

      const animeZhBtn = langSection.locator('button[data-preset-id="anime-zh-hans"]');
      await animeZhBtn.click();
      await expect(animeZhBtn).toHaveAttribute('aria-pressed', 'true');

      const alangInput = page.getByRole('textbox', { name: 'Preferred Audio Languages' });
      const slangInput = page.getByRole('textbox', { name: 'Preferred Subtitle Languages' });
      await expect(alangInput).toHaveValue(ANIME_ZH_HANS_ALANG);
      await expect(slangInput).toHaveValue(ANIME_ZH_HANS_SLANG);

      await page.getByRole('button', { name: /Review & Save|Preview Diff & Dry-run/ }).click();
      const mpvStageDialog = page.getByRole('dialog');
      await expect(mpvStageDialog).toBeVisible();
      await mpvStageDialog.getByRole('button', { name: /Verify & Save|Confirm Atomic Commit/ }).click();
      await expect(mpvStageDialog).toHaveCount(0);
      await expect(page.locator('.banner.ok')).toBeVisible();
      await expect(animeZhBtn).toHaveAttribute('aria-pressed', 'true');

      // Hand-editing slang switches card badge to Custom
      await slangInput.fill('en,ja');
      await expect(langSection.locator('.badge.accent', { hasText: 'Custom' })).toBeVisible();
      await expect(animeZhBtn).toHaveAttribute('aria-pressed', 'false');

      // Reset to Default clears both alang and slang cleanly
      await langSection.getByRole('button', { name: 'Reset to Default' }).click();
      await expect(alangInput).toHaveValue('');
      await expect(slangInput).toHaveValue('');
      await expect(langSection.locator('.badge', { hasText: 'mpv Default' })).toBeVisible();

      // Commit cleared defaults cleanly so draft is zeroed
      await page.getByRole('button', { name: /Review & Save|Preview Diff & Dry-run/ }).click();
      const mpvClearDialog = page.getByRole('dialog');
      await expect(mpvClearDialog).toBeVisible();
      await mpvClearDialog.getByRole('button', { name: /Verify & Save|Confirm Atomic Commit/ }).click();
      await expect(mpvClearDialog).toHaveCount(0);

      // =====================================================================
      // Track 1: AdminSidebar -> Shortcuts (Simple mode presets + 4-source conflict badge)
      // =====================================================================
      await page.locator('aside nav button', { hasText: 'Shortcuts' }).click();
      await expect(page.getByRole('heading', { name: 'Keyboard & Mouse Shortcuts' })).toBeVisible();
      const conflictDetails = page.locator('details.disclosure');
      await expect(conflictDetails.locator('summary')).toContainText(
        '1 key conflict(s) detected · 1 mpv default override(s)',
      );
      await conflictDetails.locator('summary').click();
      await expect(conflictDetails.locator('.badge.warn', { hasText: 'Key Conflicts (1)' })).toBeVisible();
      await expect(conflictDetails.locator('.badge', { hasText: 'mpv Default Overrides (1)' })).toBeVisible();
      await expect(conflictDetails.locator('.badge', { hasText: /Winner:/ }).first()).toBeVisible();
      await expect(conflictDetails.getByText('Overrides: demo/hdr-sharpen (Managed Plugin)')).toBeVisible();
      await expect(conflictDetails.getByText('Overrides: mpv Default (cycle pause)')).toBeVisible();
      await expect(page.locator('.card.ic-row .badge', { hasText: /Winner:/ }).first()).toBeVisible();

      // Key Recorder WCAG SC 2.1.2: Record -> aria-live polite -> Escape -> stops & restores focus
      const firstPresetCard = page.locator('.card.ic-row').first();
      const recordBtn = firstPresetCard.getByRole('button', { name: 'Record Key' });
      await expect(recordBtn).toBeVisible();
      await recordBtn.click();
      await expect(firstPresetCard.locator('button[aria-pressed="true"]')).toBeVisible();
      const liveRegion = firstPresetCard.locator('.sr-only[aria-live="polite"]');
      await expect(liveRegion).toContainText('Press any key to bind, or Escape to cancel');
      await expect(firstPresetCard.locator('.key-recorder-banner')).toBeVisible();

      await page.keyboard.press('Escape');
      await expect(firstPresetCard.locator('.key-recorder-banner')).toHaveCount(0);
      await expect(liveRegion).toContainText('Key recording cancelled');
      const focusRestored = await recordBtn.evaluate((el) => document.activeElement === el);
      expect(focusRestored, 'WCAG SC 2.1.2: Escape must return focus to Record Key trigger button').toBe(true);

      // Real keypress capture (F7)
      await recordBtn.click();
      await expect(firstPresetCard.locator('.key-recorder-banner')).toBeVisible();
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 0))));
      await page.keyboard.press('F7');
      await expect(liveRegion).toContainText('Bound key: F7');
      await expect(firstPresetCard.locator('code.key-pill')).toContainText('F7');

      // Quick-pick chip: ESC on preset row, WHEEL_UP on Custom Binding Composer
      await recordBtn.click();
      await expect(firstPresetCard.locator('.key-recorder-banner')).toBeVisible();
      await firstPresetCard.locator('button.key-chip', { hasText: /^ESC$/ }).click();
      await expect(firstPresetCard.locator('code.key-pill')).toContainText('ESC');

      const composerCard = page.locator('section[aria-labelledby="ic-user-title"]');
      const composerRecBtn = composerCard.getByRole('button', { name: 'Record Key' }).last();
      await composerRecBtn.click();
      await expect(composerCard.locator('.key-recorder-banner')).toBeVisible();
      await composerCard.locator('button.key-chip', { hasText: 'WHEEL_UP' }).click();
      await expect(composerCard.locator('code.key-pill').last()).toContainText('WHEEL_UP');

      // Discard simple preset draft before Pro high-risk flow
      await page.getByRole('button', { name: 'Discard' }).click();
      await expect(page.getByText('Unsaved keybinding edits discarded.')).toBeVisible();

      // =====================================================================
      // Switch to Pro Mode -> Shift+SPACE warning -> High-Risk 422 Modal -> Commit
      // =====================================================================
      await page.getByRole('button', { name: 'Pro', exact: true }).click();
      await expect(page.getByRole('heading', { name: 'input.conf Keybindings Manager' })).toBeVisible();

      const keyInput = page.locator('#ic-composer-key');
      const cmdInput = page.locator('#ic-composer-cmd');
      await keyInput.fill('Shift+SPACE');
      await expect(page.getByText('mpv strips Shift from Shift+SPACE')).toBeVisible();

      await keyInput.fill('F11');
      await cmdInput.fill('run "echo" "test"');
      await page.getByRole('button', { name: 'Add Binding' }).click();

      await page.getByRole('button', { name: 'Preview Diff & Save' }).click();
      const stageDialog = page.getByRole('dialog');
      await expect(stageDialog).toBeVisible();
      await expect(stageDialog).toContainText('F11 run "echo" "test"');

      await guards.withExpectedHttpErrors([422], async () => {
        const [commitResp] = await Promise.all([
          page.waitForResponse((r) => r.url().endsWith('/api/admin/inputconf/commit')),
          stageDialog.getByRole('button', { name: 'Confirm & Save input.conf' }).click(),
        ]);
        expect(commitResp.status()).toBe(422);
        const body = await commitResp.json();
        expect(body.error).toBe('high_risk_confirmation_required');
      });

      const hrDialog = page.getByRole('dialog');
      await expect(hrDialog.locator('#ic-hr-title')).toHaveText('High-Risk Keybinding Confirmation Required');
      const hrConfirmBtn = hrDialog.getByRole('button', { name: 'Acknowledge & Save High-Risk Bindings' });
      await expect(hrConfirmBtn).toBeDisabled();
      await hrDialog.locator('#ic-hr-ack-check').check();
      await expect(hrConfirmBtn).toBeEnabled();
      await hrConfirmBtn.click();

      await expect(hrDialog).toHaveCount(0);
      await expect(page.locator('.banner.ok')).toContainText('Saved input.conf');
      const f11Row = page.locator('section[aria-labelledby="ic-user-title"] .ic-row', { hasText: 'F11' });
      await expect(f11Row).toBeVisible();
      await expect(f11Row.getByText('High-Risk (OS Exec)')).toBeVisible();

      // =====================================================================
      // Live Bindings Inspector table & Snapshots Rollback drawer
      // =====================================================================
      await page.getByRole('tab', { name: 'Live Inspector' }).click();
      await expect(page.getByRole('heading', { name: 'Live Running mpv Input Bindings' })).toBeVisible();
      const liveTable = page.locator('table.ic-table');
      await expect(liveTable).toBeVisible();
      await expect(liveTable).toContainText('cycle pause');
      await expect(liveTable).not.toContainText('F11');

      await page.getByRole('tab', { name: 'Custom & Plugins' }).click();
      const snapsBtn = page.getByRole('button', { name: /^Snapshots \(\d+\)$/ });
      await snapsBtn.click();
      await expect(page.getByText('input.conf Backup Snapshots')).toBeVisible();
      await page.getByRole('button', { name: 'Rollback' }).first().click();
      await expect(page.locator('.banner.ok')).toContainText('Rolled back input.conf to snapshot');
      await expect(page.locator('section[aria-labelledby="ic-user-title"] .ic-row', { hasText: 'F11' })).toHaveCount(0);

      guards.assertClean();
    } finally {
      if (ctx) await ctx.close();
      await env.close();
    }
  });
});
