import os from 'node:os';
import { expect, test } from '@playwright/test';
import { attachPageGuards, createStudioEnv } from './harness.mjs';

test.describe('Admin Studio E2E (1440x900, 100% offline)', () => {
  test('auth, SetupWizard Card 2, settings :0 restart persistence, MpvConf, Doctor, Store, and live ExtPanel', async ({
    browser,
  }) => {
    const env = await createStudioEnv({ withWindows: false });
    let ctx1;
    let ctx2;
    try {
      ctx1 = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        locale: 'en-US',
        permissions: ['clipboard-read', 'clipboard-write'],
      });
      const page1 = await ctx1.newPage();
      const guards1 = await attachPageGuards(page1);

      // 1. Unauthenticated screen: clean <code>mpvhub studio</code> with ZERO raw backticks
      await guards1.withExpectedAuthErrors(async () => {
        await page1.goto(`${env.baseUrl}/`, { waitUntil: 'domcontentloaded' });
        await expect(page1.getByRole('heading', { name: 'Session Expired or Unauthenticated' })).toBeVisible();
      });
      await expect(page1.locator('code', { hasText: 'mpvhub studio' })).toBeVisible();
      expect(await page1.locator('body').innerText()).not.toContain('`');

      // 2. #token= auth exchange -> SetupWizard & HomeDashboard Card 2 verification
      await page1.goto('about:blank');
      await page1.goto(env.bootstrapUrl, { waitUntil: 'domcontentloaded' });
      await expect(page1.locator('aside nav')).toBeVisible();
      await expect(page1).not.toHaveURL(/#token=/);

      // HomeDashboard Card 2 (Video, Audio & Subtitles) renders cleanly with its icon
      const taskCards = page1.locator('button.task-card');
      await expect(taskCards).toHaveCount(4);
      await expect(taskCards.nth(1)).toContainText('Video, Audio & Subtitles');
      await expect(taskCards.nth(1).locator('svg')).toBeVisible();

      // SetupWizard Step 1 Card 2 (Pro Mode) -> switches to Pro mode and completes onboarding
      const skipMpvBtn = page1.getByRole('button', { name: 'Continue without mpv' });
      if (await skipMpvBtn.isVisible().catch(() => false)) await skipMpvBtn.click();
      const wizardCards = page1.locator('.wizard-card button.scenario-card');
      await expect(wizardCards).toHaveCount(2);
      await expect(wizardCards.nth(1)).toContainText('mpv Power User (Pro Mode)');
      await wizardCards.nth(1).click();
      await expect(page1.locator('.wizard-card button.scenario-card')).toHaveCount(0);
      await expect(page1.getByRole('button', { name: 'Pro', exact: true })).toHaveAttribute('aria-pressed', 'true');

      // 3. Settings reload & :0 port restart persistence (uiMode=pro, theme=dark, locale=zh-CN)
      await page1.locator('aside nav button', { hasText: 'Settings' }).click();
      await expect(page1.getByRole('button', { name: 'Save Settings' }).first()).toBeEnabled();
      await page1.locator('aside button[title="Cinema Dark"]').click();
      await expect(page1.locator('html')).toHaveAttribute('data-theme', 'dark');
      await page1.locator('aside select[aria-label="Language"]').selectOption('zh-CN');
      await expect(page1.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page1.locator('aside nav button', { hasText: '系统设置' })).toBeVisible();

      // Wait briefly for debounced/async settings persistence then reload same origin
      await page1.waitForTimeout(250);
      await page1.reload({ waitUntil: 'domcontentloaded' });
      await expect(page1.locator('html')).toHaveAttribute('data-theme', 'dark');
      await expect(page1.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page1.getByRole('button', { name: '专业模式', exact: true })).toHaveAttribute('aria-pressed', 'true');

      // Restart Studio on a brand-new ephemeral :0 port & fresh browser context (empty localStorage!)
      guards1.assertClean();
      await ctx1.close();
      ctx1 = null;

      const restarted = await env.restartStudio();
      ctx2 = await browser.newContext({
        viewport: { width: 1440, height: 900 },
        locale: 'en-US',
        permissions: ['clipboard-read', 'clipboard-write'],
      });
      const page = await ctx2.newPage();
      const guards = await attachPageGuards(page);

      await page.goto(restarted.bootstrapUrl, { waitUntil: 'domcontentloaded' });
      await expect(page.locator('aside nav')).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page.getByRole('button', { name: '专业模式', exact: true })).toHaveAttribute('aria-pressed', 'true');

      // Switch cleanly back to Light + English for remaining Admin checks
      await page.getByRole('button', { name: '浅色', exact: true }).click();
      await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
      await page.locator('aside select[aria-label="语言"]').selectOption('en');
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');

      // 4. MpvConf edit -> Preview Diff & Dry-run -> Discard Draft reset
      await page.locator('aside nav button', { hasText: 'mpv Config' }).click();
      const savePosToggle = page.getByRole('switch', { name: 'Save Position on Quit' });
      await expect(savePosToggle).toBeVisible();
      await savePosToggle.click();
      await expect(page.getByText('1 unsaved')).toBeVisible();

      await page.getByRole('button', { name: 'Preview Diff & Dry-run' }).click();
      const stageDialog = page.getByRole('dialog');
      await expect(stageDialog).toBeVisible();
      await expect(stageDialog).toContainText('save-position-on-quit=yes');
      await stageDialog.getByRole('button', { name: 'Close' }).first().click();
      await expect(stageDialog).toHaveCount(0);

      await page.getByRole('button', { name: 'Discard Draft' }).click();
      await expect(page.getByText('Discarded unsaved draft changes.')).toBeVisible();
      await expect(page.getByText('1 unsaved')).toHaveCount(0);

      // 5. Doctor redacted Copy Diagnostic Report
      await page.locator('aside nav button', { hasText: 'Config Doctor' }).click();
      const copyBtn = page.getByRole('button', { name: 'Copy Diagnostic Report' });
      await expect(copyBtn).toBeVisible();
      const [redactResp] = await Promise.all([
        page.waitForResponse((r) => r.url().includes('/api/admin/doctor?redact=1') && r.status() === 200),
        copyBtn.click(),
      ]);
      const redactedText = await redactResp.text();
      await expect(page.getByText('Copied redacted diagnostic report JSON to clipboard')).toBeVisible();
      const homeDir = os.homedir();
      if (homeDir && homeDir.length >= 6) {
        expect(redactedText).not.toContain(homeDir);
      }

      // 6. Store signed tap verification + empty search + sticky modal footer
      await page.locator('aside nav button', { hasText: 'Plugins & Recipes' }).click();
      await expect(page.getByText(/Ed25519 \(e2e-key-1 · #1\)/)).toBeVisible();
      const searchInput = page.locator('input[type="search"]');
      await searchInput.fill('zzzz-nonexistent-plugin-xyz');
      await expect(page.getByText('No matching plugins found')).toBeVisible();
      await page.getByRole('button', { name: 'Clear Filters' }).click();
      await expect(page.getByText('Cinema OSC')).toBeVisible();

      const oscCard = page.locator('.card', { hasText: 'Cinema OSC' }).first();
      await oscCard.getByRole('button', { name: 'Install' }).click();
      const planDialog = page.getByRole('dialog');
      await expect(planDialog).toBeVisible();
      const stickyFooter = planDialog.locator('.modal-footer-sticky');
      await expect(stickyFooter).toBeVisible();
      const footerMetrics = await stickyFooter.evaluate((el) => {
        const cs = getComputedStyle(el);
        const rect = el.getBoundingClientRect();
        return { position: cs.position, bottom: cs.bottom, top: rect.top, bottomEdge: rect.bottom };
      });
      expect(footerMetrics.position).toBe('sticky');
      expect(footerMetrics.bottom).toBe('0px');
      expect(footerMetrics.bottomEdge).toBeLessThanOrEqual(900);
      await planDialog.getByRole('button', { name: 'Cancel' }).first().click();
      await expect(planDialog).toHaveCount(0);

      // 7. Live ExtPanel load (zero loading deadlock) + save round-trip
      await env.registerWindows(1);
      const extNavBtn = page.locator('aside button.nav-item', { hasText: 'Demo Companion' });
      await expect(extNavBtn).toBeVisible({ timeout: 10_000 });
      await extNavBtn.click();

      await expect(page.getByText('Live Preview')).toBeVisible();
      await expect(page.getByText('Loading Demo Companion')).toHaveCount(0);
      await expect(page.getByText('English Ready')).toBeVisible();
      const labelInput = page.getByLabel('Display Label');
      await expect(labelInput).toHaveValue('Studio Demo');
      await labelInput.fill('Studio Demo Updated');
      await page.getByRole('button', { name: /Save/ }).first().click();
      await expect(page.locator('.banner.ok')).toContainText('Saved atomically');

      guards.assertClean();
    } finally {
      if (ctx1) await ctx1.close();
      if (ctx2) await ctx2.close();
      await env.close();
    }
  });
});
