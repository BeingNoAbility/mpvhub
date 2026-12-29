import { expect, test } from '@playwright/test';
import { attachPageGuards, createStudioEnv, startCompanionFromAdmin } from './harness.mjs';

async function assertNoHorizontalOverflow(page, label) {
  const { scrollWidth, clientWidth } = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(scrollWidth, `Horizontal overflow on ${label}: ${scrollWidth} > ${clientWidth}`).toBeLessThanOrEqual(
    clientWidth,
  );
}

test.describe('Companion Mobile E2E (390x844, 100% offline)', () => {
  test('PIN lockout & pairing, 2-row header, long filename wrap, EN<->ZH l10n, Picture Shaders, and Revoke All', async ({
    browser,
  }) => {
    const env = await createStudioEnv({ withWindows: true, windowCount: 2 });
    let adminCtx;
    let phoneCtx;
    try {
      adminCtx = await browser.newContext({ viewport: { width: 1440, height: 900 }, locale: 'en-US' });
      const adminPage = await adminCtx.newPage();
      const adminGuards = await attachPageGuards(adminPage);

      await adminPage.goto(env.bootstrapUrl, { waitUntil: 'domcontentloaded' });
      await expect(adminPage.locator('aside nav')).toBeVisible();
      const { companionUrl, pin: firstPin } = await startCompanionFromAdmin(adminPage);
      expect(firstPin).toMatch(/^\d{6}$/);

      phoneCtx = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
      const phonePage = await phoneCtx.newPage();
      const phoneGuards = await attachPageGuards(phonePage);

      // 1. Visit Companion unauthenticated -> Wrong PIN 5x triggers lockout banner
      await phoneGuards.withExpectedAuthErrors(async () => {
        await phonePage.goto(companionUrl, { waitUntil: 'domcontentloaded' });
        await expect(phonePage.getByRole('heading', { name: 'Pair mpvhub Phone Companion' })).toBeVisible();

        const wrongPin = firstPin === '000000' ? '111111' : '000000';
        const pinInput = phonePage.getByLabel('Enter 6-digit pairing code');
        const submitBtn = phonePage.getByRole('button', { name: 'Pair Device' });

        await pinInput.fill(wrongPin);
        await submitBtn.click();
        await expect(phonePage.getByRole('alert')).toContainText('4 attempt(s) left');

        for (let attempt = 2; attempt <= 5; attempt++) {
          await pinInput.fill(wrongPin);
          await submitBtn.click();
          if (attempt < 5) {
            await expect(phonePage.getByRole('alert')).toContainText(`${5 - attempt} attempt(s) left`);
          }
        }
        await expect(phonePage.getByRole('alert')).toContainText('Code invalidated after 5 failed attempts');
      });

      // 2. Refresh pairing code on desktop & pair cleanly on phone
      await adminPage.getByRole('button', { name: 'Refresh 60s Pairing Code' }).click();
      const pinBox = adminPage.locator('div[style*="letter-spacing: 6px"]');
      await expect(pinBox).toHaveText(/^\d{6}$/);
      const freshPin = (await pinBox.textContent() || '').trim();

      await phonePage.getByLabel('Enter 6-digit pairing code').fill(freshPin);
      await phonePage.getByRole('button', { name: 'Pair Device' }).click();
      await expect(phonePage.getByText('Windows (2)')).toBeVisible();

      // 3. 2-row header + 2 concurrent wrapped window pills with zero horizontal overflow
      const winPills = phonePage.locator('fieldset[aria-label="Active mpv windows"] button');
      await expect(winPills).toHaveCount(2);
      await expect(phonePage.getByText('Demo Extension Controls')).toBeVisible();
      await expect(phonePage.getByText('Sync State: English Ready')).toBeVisible();
      await assertNoHorizontalOverflow(phonePage, 'paired controls header + 2 windows');

      // 4. Long unbroken filename inside browse tab has zero horizontal overflow
      await phonePage.getByRole('tab', { name: 'Media Browser' }).click();
      const longFile = phonePage.getByText('01_Alpine_Cinema_21x9_HDR.mkv');
      await expect(longFile).toBeVisible();
      await assertNoHorizontalOverflow(phonePage, 'browse long unbroken filename');
      const fileRect = await longFile.boundingBox();
      expect(fileRect).not.toBeNull();
      expect(fileRect.x + fileRect.width).toBeLessThanOrEqual(390);

      // 5. Feed tab masked spoiler node toggles cleanly without horizontal overflow
      await phonePage.getByRole('tab', { name: 'Episode Feed' }).click();
      const spoilerBtn = phonePage.locator('button.spoiler');
      await expect(spoilerBtn).toBeVisible();
      await expect(spoilerBtn).toHaveAttribute('aria-pressed', 'false');
      await spoilerBtn.click();
      await expect(spoilerBtn).toHaveAttribute('aria-pressed', 'true');
      await assertNoHorizontalOverflow(phonePage, 'feed with spoiler');

      // 6. Picture Shaders drawer localized name + live EN<->ZH extension re-localization
      await phonePage.getByRole('tab', { name: 'Live Controls' }).click();
      await expect(phonePage.getByText('Sync State: English Ready')).toBeVisible();

      const shadersToggle = phonePage.getByRole('button', { name: 'Picture Shaders' });
      await expect(shadersToggle).toBeVisible();
      await shadersToggle.click();
      const shadersDrawer = phonePage.locator('#comp-shaders-panel');
      await expect(shadersDrawer).toBeVisible();
      await expect(shadersDrawer).toContainText('HDR Sharpen');
      await shadersDrawer.getByRole('button', { name: 'Crisp' }).click();
      await expect(phonePage.getByText('Applied shader preset live')).toBeVisible();
      await assertNoHorizontalOverflow(phonePage, 'shaders drawer EN');

      // Live EN -> ZH switch immediately re-localizes extension labels, status, AND shader drawer
      await phonePage.locator('select[aria-label="Language"]').selectOption('zh-CN');
      await expect(phonePage.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(phonePage.getByText('示例扩展控制')).toBeVisible();
      await expect(phonePage.getByText('同步状态: 中文就绪')).toBeVisible();
      await expect(phonePage.getByRole('tab', { name: '文件浏览' })).toBeVisible();
      await expect(shadersDrawer).toContainText('HDR 轻量锐化');
      await expect(shadersDrawer.getByRole('button', { name: '清晰' })).toBeVisible();
      await assertNoHorizontalOverflow(phonePage, 'shaders drawer ZH');

      // Live ZH -> EN switch immediately re-localizes back
      await phonePage.locator('select[aria-label="语言"]').selectOption('en');
      await expect(phonePage.locator('html')).toHaveAttribute('lang', 'en');
      await expect(phonePage.getByText('Demo Extension Controls')).toBeVisible();
      await expect(phonePage.getByText('Sync State: English Ready')).toBeVisible();
      await expect(shadersDrawer).toContainText('HDR Sharpen');

      // 7. Admin Revoke All kicks Companion back to pairing screen
      await phoneGuards.withExpectedAuthErrors(async () => {
        await adminPage.getByRole('button', { name: 'Disconnect All Devices' }).click();
        await expect(adminPage.locator('.banner.ok')).toContainText('Disconnected all paired');

        await phonePage.getByRole('button', { name: /Pause|Play/ }).click();
        await expect(phonePage.getByRole('heading', { name: 'Pair mpvhub Phone Companion' })).toBeVisible();
        await expect(phonePage.getByRole('alert')).toContainText('revoked');
      });

      adminGuards.assertClean();
      phoneGuards.assertClean();
    } finally {
      if (phoneCtx) await phoneCtx.close();
      if (adminCtx) await adminCtx.close();
      await env.close();
    }
  });
});
