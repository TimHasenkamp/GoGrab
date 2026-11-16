import { test, expect } from '@playwright/test';

test.describe('app shell @public @desktop', () => {
  test('viewport, theme-color and safe-area opt-in', async ({ page }) => {
    await page.goto('/admin/login');
    const viewport = await page.locator('meta[name="viewport"]').getAttribute('content');
    expect(viewport).toContain('width=device-width');
    expect(viewport).toContain('viewport-fit=cover');
    await expect(page.locator('meta[name="theme-color"]')).toHaveCount(2); // light + dark
  });

  test('installable: manifest and touch icon', async ({ page, request }) => {
    await page.goto('/admin/login');
    const href = await page.locator('link[rel="manifest"]').getAttribute('href');
    expect(href).toBeTruthy();
    const res = await request.get(href!);
    expect(res.ok()).toBeTruthy();
    const manifest = await res.json();
    expect(manifest.name).toBeTruthy();
    expect(manifest.display).toBe('standalone');
    expect(manifest.start_url).toBe('/admin');
    await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveCount(1);
    const icon = await page.locator('link[rel="apple-touch-icon"]').getAttribute('href');
    expect((await request.get(icon!)).ok()).toBeTruthy();
  });

  test('links preload on tap, not hover (touch has no hover)', async ({ page }) => {
    await page.goto('/admin/login');
    await expect(page.locator('body')).toHaveAttribute('data-sveltekit-preload-data', 'tap');
  });
});
