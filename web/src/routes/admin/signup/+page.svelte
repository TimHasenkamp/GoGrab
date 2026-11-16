<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/stores';
  import { authApi, type ApiError, type SignupStatus } from '$lib/api';
  import { session } from '$lib/session.svelte';
  import { register, authenticate, b64urlToBytes } from '$lib/webauthn';
  import { toast } from '$lib/toast.svelte';
  import AuthShell from '$lib/AuthShell.svelte';

  let username = $state('');
  let email = $state('');
  let label = $state('Primary');
  let invite = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);

  // null while loading; a failed status call falls back to "show the form"
  // and lets the server decide on submit.
  let status = $state<SignupStatus | null>(null);
  let statusLoaded = $state(false);

  // username rules mirror the server-side regex so we can show inline feedback.
  const usernameRE = /^[a-z0-9](?:[a-z0-9._-]{1,30}[a-z0-9])?$/;
  const usernameValid = $derived(usernameRE.test(username.trim().toLowerCase()));
  const needsInvite = $derived(!!status?.invite_required);
  const closed = $derived(statusLoaded && status !== null && !status.available);

  onMount(async () => {
    invite = $page.url.searchParams.get('invite') ?? '';
    try {
      status = await authApi.signupStatus();
    } catch {
      status = null;
    } finally {
      statusLoaded = true;
    }
  });

  const messages: Record<string, string> = {
    username_taken: 'Username ist bereits vergeben.',
    signup_disabled: 'Registrierung ist auf dieser Instanz geschlossen.',
    invite_required: 'Der Einladungscode fehlt oder ist ungültig.',
    rate_limited: 'Zu viele Versuche. Bitte später erneut versuchen.',
    credential_exists: 'Dieser Authenticator ist bereits registriert.'
  };

  async function submit(e: Event) {
    e.preventDefault();
    const u = username.trim().toLowerCase();
    if (!usernameValid || busy) return;
    busy = true;
    error = null;
    try {
      const begin = await authApi.signupBegin({
        username: u,
        email: email.trim(),
        ...(invite.trim() ? { invite_token: invite.trim() } : {})
      });
      const salt = b64urlToBytes(begin.prf_salt_b64);
      const { response, prfOutput } = await register(salt, begin.options);

      if (prfOutput) {
        // One-shot path: PRF returned during create() — wrap master key immediately.
        const { wrappedMasterB64, wrapIvB64 } = await session.createMasterAndWrap(prfOutput);
        await authApi.signupFinish({
          username: u,
          credential_response: response,
          session_token: begin.session_token,
          label: label.trim() || 'Primary',
          wrapped_master_b64: wrappedMasterB64,
          wrap_iv_b64: wrapIvB64
        });
      } else {
        // Two-shot path: PRF not returned during create() (common on Linux).
        // Save credential first, then get PRF via a second assertion touch.
        const cred = await authApi.signupFinish({
          username: u,
          credential_response: response,
          session_token: begin.session_token,
          label: label.trim() || 'Primary',
          wrapped_master_b64: '',
          wrap_iv_b64: ''
        });
        toast.info('Noch ein Touch nötig, um die Verschlüsselung einzurichten…');
        const loginData = await authApi.loginBegin({ username: u });
        const prfSalt = b64urlToBytes(loginData.prf_salt_b64);
        const { prfOutput: prf } = await authenticate(prfSalt, loginData.options);
        const { wrappedMasterB64, wrapIvB64 } = await session.createMasterAndWrap(prf);
        await authApi.signupSetMaster({
          credential_id: cred.id,
          wrapped_master_b64: wrappedMasterB64,
          wrap_iv_b64: wrapIvB64
        });
      }

      session.username = u;
      session.hasCredentials = true;
      session.prfSaltB64 = begin.prf_salt_b64;
      toast.success(
        'Konto erstellt. Bitte registriere jetzt einen Backup-Authenticator – sonst sperrst du dich aus, falls dieser verloren geht.',
        10_000 // long, important message: give people time to read it
      );
      await goto('/admin/security', { replaceState: true });
    } catch (e) {
      const code = (e as ApiError).error;
      error =
        (code && messages[code]) ||
        (e as Error).message ||
        (e as ApiError).message ||
        'Registrierung fehlgeschlagen';
      session.lock();
    } finally {
      busy = false;
    }
  }

  const inputClass =
    'mt-1 block min-h-12 w-full rounded-lg border border-border-strong bg-background px-3 text-base shadow-sm focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent sm:min-h-11 sm:text-sm';
</script>

<svelte:head><title>GoGrab — Registrieren</title></svelte:head>

<AuthShell>
  {#if closed}
    <h1 class="text-xl font-semibold tracking-tight text-foreground sm:text-lg">Registrierung geschlossen</h1>
    <p class="mt-2 text-sm text-muted-foreground">
      Auf dieser Instanz können keine neuen Konten angelegt werden. Wenn du eingeladen wurdest,
      öffne den vollständigen Einladungslink.
    </p>
    <a
      href="/admin/login"
      class="mt-5 inline-flex min-h-12 w-full items-center justify-center rounded-lg bg-accent px-4 text-base font-medium text-background shadow-sm hover:bg-accent-hover sm:min-h-11 sm:text-sm"
    >
      Anmelden
    </a>
  {:else}
    <h1 class="text-xl font-semibold tracking-tight text-foreground sm:text-lg">Account erstellen</h1>
    <p class="mt-1 text-sm text-muted-foreground">
      {#if status?.bootstrap}
        Erste Einrichtung: dieses Konto wird der Betreiber dieser Instanz.
      {:else}
        Username wählen, Authenticator registrieren — fertig. Kein Passwort.
      {/if}
    </p>

    <form onsubmit={submit} class="mt-5 space-y-4">
      {#if needsInvite}
        <div>
          <label for="invite" class="block text-sm font-medium text-foreground">Einladungscode</label>
          <input
            id="invite"
            required
            autocomplete="off"
            autocapitalize="none"
            autocorrect="off"
            spellcheck="false"
            enterkeyhint="next"
            bind:value={invite}
            class="{inputClass} font-mono"
          />
        </div>
      {/if}

      <div>
        <label for="username" class="block text-sm font-medium text-foreground">
          Username
          <span class="font-normal text-muted-foreground">— wird klein geschrieben</span>
        </label>
        <input
          id="username"
          required
          autocomplete="username"
          autocapitalize="none"
          autocorrect="off"
          spellcheck="false"
          enterkeyhint="next"
          maxlength="32"
          bind:value={username}
          aria-invalid={username !== '' && !usernameValid}
          aria-describedby="username-hint"
          class={inputClass}
        />
        {#if username && !usernameValid}
          <p id="username-hint" class="mt-1 text-xs text-danger">
            2–32 Zeichen, nur Kleinbuchstaben/Zahlen/<code>. _ -</code>, muss mit Buchstabe oder Zahl beginnen+enden.
          </p>
        {/if}
      </div>

      <div>
        <label for="email" class="block text-sm font-medium text-foreground">
          E-Mail <span class="font-normal text-muted-foreground">(optional)</span>
        </label>
        <input
          id="email"
          type="email"
          inputmode="email"
          autocomplete="email"
          autocapitalize="none"
          enterkeyhint="next"
          maxlength="254"
          bind:value={email}
          class={inputClass}
        />
      </div>

      <div>
        <label for="label" class="block text-sm font-medium text-foreground">
          Name dieses Authenticators
          <span class="font-normal text-muted-foreground">— z.B. „YubiKey Schreibtisch"</span>
        </label>
        <input
          id="label"
          required
          maxlength="64"
          autocomplete="off"
          enterkeyhint="done"
          bind:value={label}
          class={inputClass}
        />
      </div>

      <div class="rounded-md border border-border bg-background/40 p-3 text-xs text-muted-foreground">
        <p class="font-medium text-foreground">Wichtig:</p>
        Direkt nach der Registrierung solltest du einen <strong>zweiten Authenticator</strong> als Backup
        hinzufügen. Geht dein einziger verloren, sind Account und alle gespeicherten Secrets unwiederbringlich weg —
        es gibt kein Reset.
      </div>

      {#if error}
        <div role="alert" class="rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
          {error}
        </div>
      {/if}

      <button
        type="submit"
        disabled={busy || !usernameValid || (needsInvite && !invite.trim())}
        class="inline-flex min-h-12 w-full items-center justify-center gap-1.5 rounded-lg bg-accent px-4 text-base font-medium text-background shadow-sm transition hover:bg-accent-hover hover:shadow-accent-glow disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-11 sm:text-sm"
      >
        {busy ? 'Warte auf Authenticator …' : 'Registrieren'}
      </button>
    </form>

    <p class="mt-6 border-t border-border pt-4 text-center text-sm text-muted-foreground">
      Schon ein Konto?
      <a href="/admin/login" class="font-medium text-accent underline-offset-4 hover:underline">Anmelden</a>
    </p>
  {/if}
</AuthShell>
