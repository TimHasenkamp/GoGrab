<script lang="ts">
  import '../../app.css';
  import { onMount } from 'svelte';
  import { page } from '$app/stores';
  import { goto } from '$app/navigation';
  import { authApi, type ApiError } from '$lib/api';
  import { session } from '$lib/session.svelte';
  import { authenticate } from '$lib/webauthn';
  import Toaster from '$lib/Toaster.svelte';
  import ConfirmDialog from '$lib/ConfirmDialog.svelte';
  import Icon, { type IconName } from '$lib/Icon.svelte';
  import { theme } from '$lib/theme.svelte';

  let { children } = $props();

  let booting = $state(true);
  let bootError = $state<string | null>(null);
  let unlocking = $state(false);
  let unlockError = $state<string | null>(null);

  const path = $derived($page.url.pathname);
  // Login/signup own their chrome and run their own auth-establishing flow;
  // they must NOT go through the session-required bootstrap below or we'd
  // loop redirecting an unauthenticated visitor straight back to /admin/login.
  const isAuthPage = $derived(path === '/admin/login' || path === '/admin/signup');

  const tabs: { href: string; label: string; icon: IconName; primary: boolean }[] = [
    { href: '/admin', label: 'Requests', icon: 'list', primary: false },
    { href: '/admin/new', label: 'Neu', icon: 'plus', primary: true },
    { href: '/admin/audit', label: 'Audit', icon: 'activity', primary: false },
    { href: '/admin/security', label: 'Security', icon: 'shield', primary: false }
  ];

  // "/admin" stays active for the list and for request detail pages.
  const sections = ['/admin/new', '/admin/audit', '/admin/security'];
  function isActive(href: string): boolean {
    if (href === '/admin') return !sections.some((s) => path === s || path.startsWith(s + '/'));
    return path === href || path.startsWith(href + '/');
  }

  onMount(async () => {
    if (isAuthPage) {
      booting = false;
      return;
    }
    try {
      const status = await authApi.status();
      session.username = status.username;
      session.hasCredentials = status.has_credentials;
      session.prfSaltB64 = status.prf_salt_b64;
    } catch (e) {
      const code = (e as ApiError).error;
      if (code === 'unauthorized' || code === 'http_401') {
        await goto('/admin/login', { replaceState: true });
        return;
      }
      bootError = (e as ApiError).message || 'Status konnte nicht geladen werden';
    } finally {
      booting = false;
    }
  });

  // Re-tap the authenticator to put the Master-KEK back in memory after a
  // page reload. Same flow as login (a tab refresh keeps the cookie but loses
  // the in-memory key) — so we reuse loginBegin/loginFinish with the username
  // the session middleware already established.
  async function unlock() {
    if (unlocking || !session.prfSalt || !session.username) return;
    unlocking = true;
    unlockError = null;
    try {
      const begin = await authApi.loginBegin({ username: session.username });
      const salt = session.prfSalt;
      if (!salt) throw new Error('Kein PRF-Salt');
      const { response, prfOutput } = await authenticate(salt, begin.options);
      const finish = await authApi.loginFinish({
        username: session.username,
        credential_response: response,
        session_token: begin.session_token
      });
      await session.unlock(
        prfOutput,
        finish.wrapped_master_b64,
        finish.wrap_iv_b64,
        finish.credential_id_b64
      );
    } catch (e) {
      unlockError = (e as Error).message || (e as ApiError).message || 'Unlock fehlgeschlagen';
    } finally {
      unlocking = false;
    }
  }

  async function logout() {
    try {
      await authApi.logout();
    } catch {
      // even if the server hiccupped, clear local state and bounce home
    }
    session.lock();
    session.username = null;
    session.hasCredentials = null;
    session.prfSaltB64 = null;
    await goto('/admin/login', { replaceState: true });
  }
</script>

<div class="min-h-dvh bg-background text-foreground">
  {#if isAuthPage}
    {@render children?.()}
  {:else}
    <header
      class="sticky top-0 z-20 border-b border-border bg-background/85 pt-[env(safe-area-inset-top)] backdrop-blur"
    >
      <div
        class="mx-auto flex max-w-5xl items-center justify-between gap-2 py-1 pl-[max(1rem,env(safe-area-inset-left))] pr-[max(0.5rem,env(safe-area-inset-right))] sm:px-6 sm:py-2"
      >
        <a href="/admin" class="flex min-h-11 items-center gap-2.5 text-foreground">
          <span class="grid h-8 w-8 place-items-center rounded-lg bg-accent text-background shadow-accent-glow">
            <Icon name="lock" size={16} strokeWidth={2.5} />
          </span>
          <div class="leading-tight">
            <div class="text-sm font-semibold tracking-tight">GoGrab</div>
            <div class="text-[11px] text-muted-foreground">
              Secret requests<span class="text-accent">.</span>
            </div>
          </div>
        </a>

        <div class="flex items-center gap-1">
          {#if session.isUnlocked}
            <!-- Desktop navigation; on phones the bottom tab bar takes over. -->
            <nav aria-label="Hauptnavigation" class="mr-2 hidden items-center gap-1 sm:flex">
              {#each tabs as t (t.href)}
                {#if t.primary}
                  <a
                    href={t.href}
                    aria-current={isActive(t.href) ? 'page' : undefined}
                    class="ml-2 inline-flex min-h-11 items-center gap-1.5 rounded-md bg-accent px-3 text-sm font-medium text-background transition hover:bg-accent-hover hover:shadow-accent-glow"
                  >
                    <Icon name="plus" size={14} strokeWidth={2.5} />
                    Neuer Request
                  </a>
                {:else}
                  <a
                    href={t.href}
                    aria-current={isActive(t.href) ? 'page' : undefined}
                    class="inline-flex min-h-11 items-center rounded-md px-3 text-sm font-medium {isActive(t.href)
                      ? 'bg-muted text-foreground'
                      : 'text-muted-foreground hover:text-foreground'}"
                  >
                    {t.label}
                  </a>
                {/if}
              {/each}
            </nav>
          {/if}
          <button
            type="button"
            onclick={() => theme.toggle()}
            class="grid h-11 w-11 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
            title={theme.current === 'dark' ? 'Auf hellen Modus wechseln' : 'Auf dunklen Modus wechseln'}
            aria-label="Theme wechseln"
          >
            <Icon name={theme.current === 'dark' ? 'sun' : 'moon'} size={18} />
          </button>
          {#if session.username}
            <button
              type="button"
              onclick={logout}
              class="inline-flex h-11 min-w-11 items-center justify-center gap-1.5 rounded-md text-muted-foreground hover:bg-muted hover:text-foreground sm:border sm:border-border sm:px-3 sm:text-sm"
              title="Abmelden"
              aria-label="Abmelden"
            >
              <Icon name="log-out" size={18} />
              <span class="hidden sm:inline">Logout</span>
            </button>
          {/if}
        </div>
      </div>
    </header>

    <main class={session.isUnlocked ? 'pb-[calc(4.5rem+env(safe-area-inset-bottom))] sm:pb-0' : ''}>
      {#if booting}
        <div class="mx-auto max-w-2xl p-8 text-sm text-muted-foreground">Lade …</div>
      {:else if bootError}
        <div class="mx-auto max-w-2xl p-4 sm:p-8">
          <div class="rounded-lg border border-danger/30 bg-danger/10 p-4 text-sm text-danger">
            {bootError}
          </div>
        </div>
      {:else if session.hasCredentials && session.isUnlocked}
        {@render children?.()}
      {:else if session.hasCredentials && !session.isUnlocked}
        <div class="mx-auto flex min-h-[70dvh] max-w-md flex-col justify-center px-4 py-8 sm:px-6 sm:py-12">
          <div class="rounded-xl border border-border bg-card p-6 text-center">
            <div class="mx-auto mb-3 grid h-12 w-12 place-items-center rounded-full bg-accent/10 text-accent">
              <Icon name="lock" size={22} strokeWidth={1.8} />
            </div>
            <h1 class="text-base font-semibold tracking-tight text-foreground">Session entsperren</h1>
            <p class="mt-1 text-sm text-muted-foreground">
              Tippe deinen Authenticator an, um den Master-Schlüssel zu laden.
            </p>
            {#if unlockError}
              <p class="mt-3 rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
                {unlockError}
              </p>
            {/if}
            <button
              type="button"
              onclick={unlock}
              disabled={unlocking}
              class="mt-5 inline-flex min-h-12 w-full items-center justify-center gap-1.5 rounded-md bg-accent px-4 text-base font-medium text-background transition hover:bg-accent-hover hover:shadow-accent-glow disabled:opacity-50 sm:w-auto sm:text-sm"
            >
              {unlocking ? 'Warte auf Authenticator …' : 'Entsperren'}
            </button>
          </div>
        </div>
      {/if}
    </main>

    {#if session.isUnlocked && !booting}
      <!-- Phone tab bar: thumb-reachable, clears the home indicator. -->
      <nav
        aria-label="Hauptnavigation"
        class="fixed inset-x-0 bottom-0 z-20 border-t border-border bg-background/95 pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)] pr-[env(safe-area-inset-right)] backdrop-blur sm:hidden"
      >
        <ul class="grid grid-cols-4">
          {#each tabs as t (t.href)}
            <li>
              <a
                href={t.href}
                aria-current={isActive(t.href) ? 'page' : undefined}
                class="flex h-16 flex-col items-center justify-center gap-1 text-[11px] font-medium {isActive(t.href)
                  ? 'text-accent'
                  : 'text-muted-foreground'}"
              >
                {#if t.primary}
                  <span class="grid h-8 w-12 place-items-center rounded-full bg-accent text-background shadow-accent-glow">
                    <Icon name={t.icon} size={20} strokeWidth={2.5} />
                  </span>
                {:else}
                  <span class="grid h-8 w-12 place-items-center rounded-full {isActive(t.href) ? 'bg-accent/10' : ''}">
                    <Icon name={t.icon} size={20} />
                  </span>
                {/if}
                {t.label}
              </a>
            </li>
          {/each}
        </ul>
      </nav>
    {/if}
  {/if}

  <Toaster />
  <ConfirmDialog />
</div>
