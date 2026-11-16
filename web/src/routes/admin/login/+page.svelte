<script lang="ts">
  import { goto } from '$app/navigation';
  import { authApi, type ApiError } from '$lib/api';
  import { session } from '$lib/session.svelte';
  import { authenticate, b64urlToBytes } from '$lib/webauthn';
  import AuthShell from '$lib/AuthShell.svelte';

  let username = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);

  const messages: Record<string, string> = {
    login_failed: 'Anmeldung fehlgeschlagen. Prüfe den Username und nutze einen registrierten Authenticator.',
    rate_limited: 'Zu viele Versuche. Bitte warte eine Minute.',
    webauthn_failed: 'Der Authenticator konnte nicht bestätigt werden. Bitte erneut versuchen.'
  };

  async function submit(e: Event) {
    e.preventDefault();
    const u = username.trim().toLowerCase();
    if (!u || busy) return;
    busy = true;
    error = null;
    try {
      const begin = await authApi.loginBegin({ username: u });
      const salt = b64urlToBytes(begin.prf_salt_b64);
      const { response, prfOutput } = await authenticate(salt, begin.options);
      const finish = await authApi.loginFinish({
        username: u,
        credential_response: response,
        session_token: begin.session_token
      });
      await session.unlock(
        prfOutput,
        finish.wrapped_master_b64,
        finish.wrap_iv_b64,
        finish.credential_id_b64
      );
      session.username = u;
      session.hasCredentials = true;
      session.prfSaltB64 = begin.prf_salt_b64;
      await goto('/admin', { replaceState: true });
    } catch (e) {
      const code = (e as ApiError).error;
      error =
        (code && messages[code]) ||
        (e as Error).message ||
        (e as ApiError).message ||
        'Login fehlgeschlagen';
      session.lock();
    } finally {
      busy = false;
    }
  }
</script>

<svelte:head><title>GoGrab — Login</title></svelte:head>

<AuthShell>
  <h1 class="text-xl font-semibold tracking-tight text-foreground sm:text-lg">Anmelden</h1>
  <p class="mt-1 text-sm text-muted-foreground">Username eingeben, dann Authenticator antippen.</p>

  <form onsubmit={submit} class="mt-5 space-y-4">
    <div>
      <label for="username" class="block text-sm font-medium text-foreground">Username</label>
      <input
        id="username"
        required
        autocomplete="username webauthn"
        autocapitalize="none"
        autocorrect="off"
        spellcheck="false"
        enterkeyhint="go"
        maxlength="32"
        bind:value={username}
        class="mt-1 block min-h-12 w-full rounded-lg border border-border-strong bg-background px-3 text-base shadow-sm focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent sm:min-h-11 sm:text-sm"
      />
    </div>

    {#if error}
      <div role="alert" class="rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
        {error}
      </div>
    {/if}

    <button
      type="submit"
      disabled={busy || !username.trim()}
      class="inline-flex min-h-12 w-full items-center justify-center gap-1.5 rounded-lg bg-accent px-4 text-base font-medium text-background shadow-sm transition hover:bg-accent-hover hover:shadow-accent-glow disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-11 sm:text-sm"
    >
      {busy ? 'Warte auf Authenticator …' : 'Anmelden'}
    </button>
  </form>

  <p class="mt-6 border-t border-border pt-4 text-center text-sm text-muted-foreground">
    Noch kein Konto?
    <a href="/admin/signup" class="font-medium text-accent underline-offset-4 hover:underline">Registrieren</a>
  </p>
</AuthShell>
