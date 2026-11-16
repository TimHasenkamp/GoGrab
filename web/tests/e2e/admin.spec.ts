import { test, expect, type Page } from '@playwright/test';
import { expectMobileFriendly, navTo, setup, signUp } from './helpers';

// Every admin test starts from a real signup so the master KEK is genuinely
// unlocked in memory; navigation then stays inside the SPA (no reloads).

async function bottomNav(page: Page) {
  const nav = page.getByRole('navigation', { name: 'Hauptnavigation' });
  await expect(nav).toBeVisible();
  return nav;
}

test.describe('admin on a phone', () => {
  test('bottom tab bar replaces the desktop nav', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    const nav = await bottomNav(page);
    for (const name of ['Requests', 'Neu', 'Audit', 'Security']) {
      await expect(nav.getByRole('link', { name })).toBeVisible();
    }
    const box = (await nav.boundingBox())!;
    const vh = page.viewportSize()!.height;
    expect(box.y + box.height).toBeGreaterThanOrEqual(vh - 1); // pinned to the bottom edge
    await navTo(page, 'Requests');
    await expect(nav.getByRole('link', { name: 'Requests' })).toHaveAttribute('aria-current', 'page');
    await expectMobileFriendly(page);
  });

  test('toasts are opaque and stay clear of header and tab bar', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api); // signup shows a success toast
    const toast = page.getByRole('status').filter({ hasText: 'Konto erstellt' });
    await expect(toast).toBeVisible();
    const bg = await toast.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(bg).not.toMatch(/rgba\(.*,\s*0(\.\d+)?\)$/); // not (semi-)transparent
    const t = (await toast.boundingBox())!;
    const header = (await page.getByRole('banner').boundingBox())!;
    const nav = (await page.getByRole('navigation', { name: 'Hauptnavigation' }).boundingBox())!;
    expect(t.y).toBeGreaterThanOrEqual(header.y + header.height);
    expect(t.y + t.height).toBeLessThanOrEqual(nav.y);
  });

  test('request list with many long entries', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    for (let i = 0; i < 8; i++) {
      api.seedRequest({
        description: `Zugangsdaten für den Kundenserver Nummer ${i} inklusive VPN-Konfiguration und Router-Passwort`
      });
    }
    api.seedRequest({ status: 'submitted', submitted_at: new Date().toISOString(), description: 'Bereit' });
    await navTo(page, 'Requests');
    await expect(page.getByRole('link', { name: /Kundenserver Nummer 0/ })).toBeVisible();
    await expect(page.getByRole('searchbox')).toHaveAttribute('enterkeyhint', 'search');
    await expectMobileFriendly(page);
  });

  test('new request form, incl. form builder, is usable one-handed', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    await navTo(page, 'Neu');
    await expect(page.getByRole('heading', { name: 'Neuer Secret-Request' })).toBeVisible();
    await expect(page.getByLabel('Stunden')).toHaveAttribute('inputmode', 'numeric');
    await expectMobileFriendly(page);

    await page.getByRole('switch', { name: 'Eigenes Formular' }).click();
    await page.getByRole('button', { name: '+ Passwort' }).click();
    await expect(page.getByLabel('Label').nth(1)).toHaveValue('Passwort');
    await expectMobileFriendly(page);
  });

  test('full secret lifecycle from a phone', async ({ page, context }) => {
    const api = await setup(page);
    await signUp(page, api);
    await navTo(page, 'Neu');
    await page.getByLabel('Beschreibung').fill('Router-Zugang Filiale Süd');
    await page.getByRole('switch', { name: 'Eigenes Formular' }).click();
    await page.getByRole('button', { name: '+ Passwort' }).click();
    await page.getByRole('button', { name: 'Request anlegen' }).click();

    await expect(page.getByRole('heading', { name: 'Request angelegt' })).toBeVisible();
    const shareUrl = await page.getByLabel('Share-URL').inputValue();
    expect(shareUrl).toMatch(/\/r\/[^#]+#.+/);
    await expectMobileFriendly(page);

    // Customer fills the form on their own phone.
    const customer = await context.newPage();
    await api.install(customer);
    await customer.goto(shareUrl);
    await customer.getByLabel('Geheimnis').fill('notiz für dich');
    await customer.getByRole('button', { name: /Generieren|Generate/ }).click();
    await customer.getByRole('checkbox').check();
    await customer.getByRole('button', { name: /Absenden|Submit|Senden/ }).first().click();
    await customer.getByRole('dialog').getByRole('button', { name: /senden|send/i }).click();
    await expect(customer.getByRole('heading', { name: /Übermittelt|Submitted/ })).toBeVisible();
    await customer.close();

    // Operator retrieves it.
    await page.getByRole('link', { name: 'Zum Request' }).click();
    await page.getByRole('button', { name: 'Neu laden' }).click();
    await page.getByRole('button', { name: 'Abrufen & entschlüsseln' }).click();
    await expect(page.getByText('notiz für dich')).toBeVisible();
    await page.getByRole('button', { name: 'Anzeigen' }).click();
    await expectMobileFriendly(page);
  });

  test('delete confirmation is a reachable bottom sheet', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    const r = api.seedRequest({ description: 'Löschkandidat' });
    await navTo(page, 'Requests');
    await page.getByRole('link', { name: /Löschkandidat/ }).click();
    await expect(page).toHaveURL(new RegExp(r.id));

    await page.getByRole('button', { name: 'Request löschen' }).click();
    const dialog = page.getByRole('alertdialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Abbrechen' })).toBeFocused();

    const box = (await dialog.boundingBox())!;
    const vp = page.viewportSize()!;
    expect(box.y + box.height).toBeLessThanOrEqual(vp.height + 1);
    expect(box.width).toBeGreaterThan(vp.width * 0.9); // full-width sheet on phones

    const backdrop = await page.locator('[data-testid="confirm-backdrop"]').evaluate((el) => getComputedStyle(el).backgroundColor);
    const accent = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--accent').trim());
    expect(backdrop).not.toContain(accent);
    await expectMobileFriendly(page);

    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);
    expect(api.requests.has(r.id)).toBe(true);

    // Tapping the backdrop also cancels.
    await page.getByRole('button', { name: 'Request löschen' }).click();
    await page.locator('[data-testid="confirm-backdrop"]').click({ position: { x: 10, y: 10 } });
    await expect(page.getByRole('alertdialog')).toHaveCount(0);
    expect(api.requests.has(r.id)).toBe(true);
  });

  test('audit log', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    api.seedRequest();
    for (let i = 0; i < 5; i++) api.audit.push({ ...api.audit[0]!, id: 100 + i, request_id: crypto.randomUUID() });
    await navTo(page, 'Audit');
    await expect(page.getByRole('heading', { name: 'Audit-Log' })).toBeVisible();
    await expectMobileFriendly(page);
  });

  test('security page', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    await navTo(page, 'Security');
    await expect(page.getByText('Kein Backup-Key registriert')).toBeVisible();
    await expectMobileFriendly(page);
  });
});
