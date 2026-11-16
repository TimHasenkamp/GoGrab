import { test, expect } from '@playwright/test';
import { expectMobileFriendly, randomKeyB64url, setup } from './helpers';

// The customer-facing page: the most important mobile surface. Customers
// open the link from a mail or messenger app on their phone.

const schema = [
  { id: 'user', label: 'Benutzername', type: 'text' },
  { id: 'pw', label: 'Passwort', type: 'password' },
  { id: 'note', label: 'Notiz', type: 'textarea' }
];

test.describe('customer page @public', () => {
  test('default single-field form', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest();
    await page.goto(`/r/${r.token}#${randomKeyB64url()}`);
    await expect(page.getByLabel('Geheimnis')).toBeVisible();
    await expectMobileFriendly(page);
  });

  test('secret inputs are not mangled by the phone keyboard', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest({ form_schema: schema });
    await page.goto(`/r/${r.token}#${randomKeyB64url()}`);

    for (const label of ['Benutzername', 'Passwort', 'Notiz']) {
      const el = page.getByLabel(label, { exact: true });
      await expect(el).toHaveAttribute('autocapitalize', 'none');
      await expect(el).toHaveAttribute('autocorrect', 'off');
      await expect(el).toHaveAttribute('spellcheck', 'false');
    }
    await expect(page.getByLabel('Passwort', { exact: true })).toHaveAttribute('autocomplete', 'new-password');
    await expect(page.getByLabel('Benutzername')).toHaveAttribute('autocomplete', 'off');
  });

  test('password generator with options expanded', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest({ form_schema: schema });
    await page.goto(`/r/${r.token}#${randomKeyB64url()}`);
    await page.getByRole('button', { name: /Generieren|Generate/ }).click();
    await page.locator('details.opts > summary').click();
    await expectMobileFriendly(page);
  });

  test('confirm sheet fits the screen, locks scroll, closes on Escape, escapes branding', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest({ form_schema: schema });
    await page.goto(`/r/${r.token}#${randomKeyB64url()}`);
    await page.getByLabel('Benutzername').fill('max.mustermann@example.com');
    await page.getByRole('button', { name: /Generieren|Generate/ }).click();
    await page.getByRole('checkbox').check();
    await page.getByLabel('Notiz').fill('Zeile\n'.repeat(30));
    await page.locator('button.btn-submit').first().click();

    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    const box = (await dialog.locator('.modal').boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(0);
    expect(box.y + box.height).toBeLessThanOrEqual(page.viewportSize()!.height + 1);

    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflow)).toBe('hidden');
    // operator-controlled brand name must be rendered as text, never as HTML
    await expect(dialog.locator('.modal-lead b')).toHaveCount(0);
    await expect(dialog.locator('.modal-lead')).toContainText('Acme IT <b>&</b>');
    await expect(dialog.getByRole('button', { name: /Zurück|Back/ })).toBeFocused();
    await expectMobileFriendly(page);

    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflow)).not.toBe('hidden');
  });

  test('footer renders brand name as text', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest();
    await page.goto(`/r/${r.token}#${randomKeyB64url()}`);
    await expect(page.locator('footer b')).toHaveCount(0);
    await expect(page.locator('footer')).toContainText('Acme IT <b>&</b>');
  });

  test('missing key and unknown link show readable error cards', async ({ page }) => {
    const api = await setup(page);
    const r = api.seedRequest();
    await page.goto(`/r/${r.token}`);
    await expect(page.locator('.card.error')).toBeVisible();
    await expectMobileFriendly(page);
    await page.goto(`/r/does-not-exist#${randomKeyB64url()}`);
    await expect(page.locator('.card.error')).toBeVisible();
    await expectMobileFriendly(page);
  });
});
