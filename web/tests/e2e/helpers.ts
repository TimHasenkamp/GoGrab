import { expect, type Page, type TestInfo } from '@playwright/test';
import { FakeApi, type FakeOptions } from './fake-api';

/** Attach a CTAP2 platform authenticator with PRF support (Chromium only). */
export async function addVirtualAuthenticator(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      ctap2Version: 'ctap2_1',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
      hasPrf: true
    }
  });
}

export function needsWebAuthn(testInfo: TestInfo) {
  return testInfo.project.use.browserName === 'webkit';
}

export async function setup(page: Page, opts?: FakeOptions) {
  const api = new FakeApi(opts);
  await api.install(page);
  return api;
}

/** Sign up through the real UI. Leaves the tab unlocked (master KEK in memory). */
export async function signUp(page: Page, api: FakeApi) {
  await addVirtualAuthenticator(page);
  await page.goto('/admin/signup');
  await page.getByLabel('Username').fill('alice');
  await page.getByRole('button', { name: 'Registrieren' }).click();
  await expect(page).toHaveURL(/\/admin\/security$/);
  expect(api.credential).not.toBeNull();
}

/** Navigate inside the SPA without a reload, so the in-memory key survives. */
export async function navTo(page: Page, name: RegExp | string) {
  await page.getByRole('navigation', { name: 'Hauptnavigation' }).getByRole('link', { name }).click();
}

/**
 * Collect mobile usability violations on the current page:
 *  - horizontal overflow (page wider than the viewport)
 *  - tap targets smaller than 44×44 CSS px (WCAG 2.5.5 / Apple HIG)
 *  - form controls with font-size < 16px (iOS Safari zooms on focus)
 * Inline links inside running text and elements marked data-tap-exempt are
 * ignored.
 */
export async function mobileIssues(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const issues: string[] = [];
    const vw = window.innerWidth;
    const sw = document.documentElement.scrollWidth;
    if (sw > vw + 1) issues.push(`horizontal overflow: scrollWidth ${sw} > viewport ${vw}`);

    const describe = (el: Element) => {
      const h = el as HTMLElement;
      const name =
        h.getAttribute('aria-label') ||
        h.getAttribute('title') ||
        (h.textContent ?? '').trim().replace(/\s+/g, ' ').slice(0, 40) ||
        h.getAttribute('id') ||
        '';
      return `<${el.tagName.toLowerCase()}${h.id ? '#' + h.id : ''}> "${name}"`;
    };

    const sel =
      'button, a[href], input, select, textarea, summary, [role="button"], label:has(> input[type="checkbox"])';
    for (const el of Array.from(document.querySelectorAll(sel))) {
      if (el.closest('[data-tap-exempt]')) continue;
      if (el.matches('input[type="hidden"], input[type="checkbox"], input[type="radio"]')) continue;
      const cs = getComputedStyle(el);
      const r = el.getBoundingClientRect();
      if (cs.display === 'none' || cs.visibility === 'hidden' || r.width <= 1 || r.height <= 1) continue;
      if (el.matches('a') && el.closest('p, li > span, footer')) continue;

      if (r.width < 44 || r.height < 44) {
        issues.push(`tap target ${Math.round(r.width)}×${Math.round(r.height)}: ${describe(el)}`);
      }
      if (el.matches('input, select, textarea') && parseFloat(cs.fontSize) < 16) {
        issues.push(`font-size ${cs.fontSize} (<16px, iOS zooms): ${describe(el)}`);
      }
    }
    return issues;
  });
}

export async function expectMobileFriendly(page: Page) {
  // let transitions/fonts settle so measurements are stable
  await page.waitForLoadState('networkidle');
  expect(await mobileIssues(page), 'mobile usability issues').toEqual([]);
}

export function randomKeyB64url(): string {
  return Buffer.from(crypto.getRandomValues(new Uint8Array(32))).toString('base64url');
}
