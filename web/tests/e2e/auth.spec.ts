import { test, expect } from '@playwright/test';
import { addVirtualAuthenticator, expectMobileFriendly, setup, signUp } from './helpers';

test.describe('login & signup on a phone', () => {
  test('login page is thumb-friendly', async ({ page }) => {
    await setup(page);
    await page.goto('/admin/login');
    const user = page.getByLabel('Username');
    await expect(user).toHaveAttribute('autocomplete', 'username webauthn');
    await expect(user).toHaveAttribute('autocapitalize', 'none');
    await expect(user).toHaveAttribute('enterkeyhint', 'go');
    await expectMobileFriendly(page);
  });

  test('signup page is thumb-friendly', async ({ page }) => {
    await setup(page);
    await page.goto('/admin/signup');
    await expect(page.getByLabel('Username')).toHaveAttribute('enterkeyhint', 'next');
    await expect(page.getByLabel(/E-Mail/)).toHaveAttribute('inputmode', 'email');
    await expectMobileFriendly(page);
  });

  test('closed signup shows a notice instead of the form', async ({ page }) => {
    await setup(page, { signup: { available: false } });
    await page.goto('/admin/signup');
    await expect(page.getByText('Registrierung geschlossen')).toBeVisible();
    await expect(page.getByLabel('Username')).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Anmelden' })).toBeVisible();
    await expectMobileFriendly(page);
  });

  test('invite link pre-fills the token and sends it', async ({ page }) => {
    const api = await setup(page, {
      signup: { available: true, invite_required: true },
      inviteToken: 'invite-token-1234567890'
    });
    await addVirtualAuthenticator(page);
    await page.goto('/admin/signup?invite=invite-token-1234567890');
    await expect(page.getByLabel('Einladungscode')).toHaveValue('invite-token-1234567890');
    await page.getByLabel('Username').fill('alice');
    await page.getByRole('button', { name: 'Registrieren' }).click();
    await expect(page).toHaveURL(/\/admin\/security$/);
    expect(api.signupBodies[0]?.invite_token).toBe('invite-token-1234567890');
  });

  test('invite required but missing: field is shown and required', async ({ page }) => {
    await setup(page, { signup: { available: true, invite_required: true }, inviteToken: 'x'.repeat(20) });
    await page.goto('/admin/signup');
    await expect(page.getByLabel('Einladungscode')).toBeVisible();
    await expect(page.getByLabel('Einladungscode')).toHaveAttribute('required', '');
  });

  test('signup → logout → login round-trip unlocks again', async ({ page }) => {
    const api = await setup(page);
    await signUp(page, api);
    await page.getByRole('button', { name: 'Abmelden' }).click();
    await expect(page).toHaveURL(/\/admin\/login$/);
    await page.getByLabel('Username').fill('alice');
    await page.getByRole('button', { name: 'Anmelden' }).click();
    await expect(page).toHaveURL(/\/admin$/);
    await expect(page.getByRole('heading', { name: /Deine Requests/ })).toBeVisible();
  });
});
