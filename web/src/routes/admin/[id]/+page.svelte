<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/stores';
  import { adminApi, type AdminRequestSummary, type ApiError } from '$lib/api';
  import { decrypt } from '$lib/crypto';
  import { session } from '$lib/session.svelte';
  import { defaultSchema, type FormField } from '$lib/forms';
  import { toast } from '$lib/toast.svelte';
  import { confirmStore } from '$lib/confirm.svelte';
  import Icon from '$lib/Icon.svelte';
  import {
    relativeTime,
    absoluteTime,
    statusLabel,
    statusBadge,
    type Status
  } from '$lib/format';

  const id = $derived($page.params.id ?? '');

  let request = $state<AdminRequestSummary | null>(null);
  let loading = $state(true);
  let reloading = $state(false);
  let error = $state<string | null>(null);

  let decrypted = $state<string | null>(null);
  let decryptedFields = $state<{ field: FormField; value: string }[] | null>(null);
  let revealed = $state<Record<string, boolean>>({});
  let copiedField = $state<string | null>(null);
  let decrypting = $state(false);
  let decryptError = $state<string | null>(null);

  let shareUrlVisible = $state(false);
  let shareUrlCopied = $state(false);
  const cachedShareUrl = $derived(session.recentShareUrls[id] ?? null);

  async function copyShareUrl() {
    if (!cachedShareUrl) return;
    await navigator.clipboard.writeText(cachedShareUrl);
    shareUrlCopied = true;
    setTimeout(() => (shareUrlCopied = false), 1500);
  }

  function mailtoShare(): string {
    if (!cachedShareUrl || !request) return '#';
    const subject = encodeURIComponent('Sichere Übermittlung — ' + request.description);
    const body = encodeURIComponent(
      `Hallo,\n\nbitte hinterlege das gewünschte Geheimnis sicher über diesen einmaligen Link:\n\n${cachedShareUrl}\n\nDer Inhalt wird in deinem Browser verschlüsselt.\n\nViele Grüße`
    );
    return `mailto:?subject=${subject}&body=${body}`;
  }

  async function load() {
    error = null;
    try {
      request = await adminApi.get(id);
    } catch (e) {
      error = (e as ApiError).message || 'Konnte Request nicht laden';
    } finally {
      loading = false;
    }
  }

  // Pull-to-refresh replacement: a reload in the browser would drop the
  // in-memory master key, so offer an explicit, in-app refresh.
  async function reload() {
    if (reloading) return;
    reloading = true;
    await load();
    reloading = false;
  }

  onMount(load);

  async function reveal() {
    if (decrypting) return;
    if (!session.isUnlocked) {
      decryptError = 'Session ist nicht entsperrt.';
      return;
    }
    decrypting = true;
    decryptError = null;
    decrypted = null;
    decryptedFields = null;
    try {
      const payload = await adminApi.retrieve(id);
      const key = await session.unwrapRequestKey(payload.wrapped_key_b64, payload.wrap_iv_b64);
      const plaintext = await decrypt(payload.ciphertext_b64, payload.iv_b64, key);
      decrypted = plaintext;

      // Try to parse as the JSON object the customer's new flow sends. Fall
      // back to a single-field display for legacy / non-JSON payloads.
      const schema = request?.form_schema ?? defaultSchema();
      let parsed: Record<string, string> | null = null;
      try {
        const obj = JSON.parse(plaintext);
        if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
          parsed = obj as Record<string, string>;
        }
      } catch {
        // not JSON — old single-string format
      }
      if (parsed) {
        decryptedFields = schema.map((f) => ({
          field: f,
          value: typeof parsed![f.id] === 'string' ? parsed![f.id]! : ''
        }));
      } else {
        decryptedFields = [
          { field: { id: 'secret', label: 'Geheimnis', type: 'textarea' }, value: plaintext }
        ];
      }
      await load();
    } catch (e) {
      decryptError =
        (e as ApiError).message || (e as Error).message || 'Entschlüsselung fehlgeschlagen';
    } finally {
      decrypting = false;
    }
  }

  async function copyFieldValue(id: string, value: string) {
    await navigator.clipboard.writeText(value);
    copiedField = id;
    setTimeout(() => {
      if (copiedField === id) copiedField = null;
    }, 1500);
  }

  function toggleReveal(id: string) {
    revealed = { ...revealed, [id]: !revealed[id] };
  }

  async function cancel() {
    const ok = await confirmStore.ask({
      title: 'Request löschen?',
      body: 'Der Link wird ungültig und der Kunde kann nichts mehr einreichen. Diese Aktion lässt sich nicht rückgängig machen.',
      confirmLabel: 'Endgültig löschen',
      destructive: true
    });
    if (!ok) return;
    try {
      await adminApi.remove(id);
      toast.success('Request gelöscht.');
      history.back();
    } catch (e) {
      toast.error((e as ApiError).message || 'Konnte nicht löschen');
    }
  }

  function timelineState(r: AdminRequestSummary): { step: string; state: 'done' | 'current' | 'todo' }[] {
    const out: { step: string; state: 'done' | 'current' | 'todo' }[] = [];
    out.push({ step: 'Angelegt', state: 'done' });
    if (r.status === 'pending') {
      out.push({ step: 'Warte auf Einreichung', state: 'current' });
      out.push({ step: 'Abrufen', state: 'todo' });
    } else if (r.status === 'submitted') {
      out.push({ step: 'Eingereicht', state: 'done' });
      out.push({ step: 'Bereit zum Abruf', state: 'current' });
    } else if (r.status === 'retrieved') {
      out.push({ step: 'Eingereicht', state: 'done' });
      out.push({ step: 'Abgerufen & gelöscht', state: 'done' });
    } else if (r.status === 'expired') {
      out.push({ step: 'Abgelaufen', state: 'current' });
    }
    return out;
  }

  const btn =
    'inline-flex min-h-11 items-center justify-center gap-1.5 rounded-lg px-4 text-sm font-medium';
</script>

<svelte:head><title>GoGrab — Request</title></svelte:head>

<div class="mx-auto max-w-2xl px-4 py-4 sm:px-6 sm:py-8">
  <div class="mb-3 flex items-center justify-between sm:mb-4">
    <a href="/admin" class="-ml-2 inline-flex min-h-11 items-center gap-1 rounded-md px-2 text-sm text-muted-foreground hover:text-foreground">
      <Icon name="chevron-left" size={16} />
      Zurück
    </a>
    <button
      type="button"
      onclick={reload}
      disabled={reloading}
      class="grid h-11 w-11 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
      aria-label="Neu laden"
      title="Neu laden"
    >
      <Icon name="refresh-cw" size={18} class={reloading ? 'animate-spin' : ''} />
    </button>
  </div>

  {#if loading}
    <div class="h-40 animate-pulse rounded-lg border border-border bg-card"></div>
  {:else if error}
    <div class="rounded-lg border border-danger/30 bg-danger/10 p-4 text-sm text-danger">
      {error}
    </div>
  {:else if request}
    <div class="rounded-xl border border-border bg-card shadow-sm">
      <div class="border-b border-border px-4 py-4 sm:px-6 sm:py-5">
        <div class="flex flex-wrap items-start justify-between gap-2">
          <h1 class="min-w-0 break-words text-lg font-semibold text-foreground">{request.description}</h1>
          <span class="shrink-0 rounded-full px-2 py-0.5 text-xs font-medium ring-1 {statusBadge[request.status as Status]}">
            {statusLabel[request.status as Status]}
          </span>
        </div>
        <!-- Relative and absolute time shown together: no hover on touch. -->
        <dl class="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm sm:text-xs">
          <dt class="text-muted-foreground">Angelegt</dt>
          <dd class="text-foreground">
            {relativeTime(request.created_at)}
            <span class="text-muted-foreground"> · {absoluteTime(request.created_at)}</span>
          </dd>
          <dt class="text-muted-foreground">Läuft ab</dt>
          <dd class="text-foreground">
            {relativeTime(request.expires_at)}
            <span class="text-muted-foreground"> · {absoluteTime(request.expires_at)}</span>
          </dd>
          {#if request.submitted_at}
            <dt class="text-muted-foreground">Eingereicht</dt>
            <dd class="text-foreground">
              {relativeTime(request.submitted_at)}
              <span class="text-muted-foreground"> · {absoluteTime(request.submitted_at)}</span>
            </dd>
          {/if}
          {#if request.retrieved_at}
            <dt class="text-muted-foreground">Abgerufen</dt>
            <dd class="text-foreground">
              {relativeTime(request.retrieved_at)}
              <span class="text-muted-foreground"> · {absoluteTime(request.retrieved_at)}</span>
            </dd>
          {/if}
          {#if request.view_count != null && request.view_count > 0}
            <dt class="text-muted-foreground">Geöffnet</dt>
            <dd class="text-foreground">
              {request.view_count}× vom Kunden{#if request.status === 'pending' && !request.submitted_at}<span class="ml-1 text-warning">— noch keine Einreichung</span>{/if}
            </dd>
          {/if}
        </dl>
      </div>

      <div class="border-b border-border px-4 py-4 sm:px-6">
        <ol class="space-y-2">
          {#each timelineState(request) as t (t.step)}
            <li class="flex items-center gap-3 text-sm">
              {#if t.state === 'done'}
                <span class="grid h-5 w-5 place-items-center rounded-full bg-success text-background">
                  <Icon name="check" size={12} strokeWidth={3} />
                </span>
                <span class="text-foreground">{t.step}</span>
              {:else if t.state === 'current'}
                <span class="grid h-5 w-5 place-items-center rounded-full bg-accent">
                  <span class="h-1.5 w-1.5 animate-pulse rounded-full bg-card"></span>
                </span>
                <span class="font-medium text-foreground">{t.step}</span>
              {:else}
                <span class="h-5 w-5 rounded-full border-2 border-dashed border-border-strong"></span>
                <span class="text-muted-foreground/70">{t.step}</span>
              {/if}
            </li>
          {/each}
        </ol>
      </div>

      <div class="p-4 sm:p-6">
        {#if request.status === 'pending'}
          <div class="rounded-lg border border-border bg-background p-4 text-sm">
            <p class="font-medium text-foreground">Wartet auf den Kunden</p>
            <p class="mt-1 text-muted-foreground">
              Sobald der Kunde einreicht, tippe oben auf <span class="whitespace-nowrap">„Neu laden“</span> und rufe das Geheimnis hier ab.
            </p>

            {#if cachedShareUrl}
              <div class="mt-3">
                {#if !shareUrlVisible}
                  <button
                    type="button"
                    onclick={() => (shareUrlVisible = true)}
                    class="{btn} w-full border border-border-strong bg-card text-foreground hover:bg-background sm:w-auto"
                  >
                    <Icon name="link" size={16} />
                    Share-URL nochmal anzeigen
                  </button>
                {:else}
                  <div class="space-y-2">
                    <textarea
                      readonly
                      rows="3"
                      aria-label="Share-URL"
                      class="w-full resize-none break-all rounded-lg border border-border-strong bg-card p-2 font-mono text-xs text-foreground"
                      >{cachedShareUrl}</textarea
                    >
                    <div class="grid grid-cols-2 gap-2 sm:flex sm:flex-wrap">
                      <button type="button" onclick={copyShareUrl} class="{btn} bg-accent text-background hover:bg-accent-hover">
                        <Icon name={shareUrlCopied ? 'check' : 'copy'} size={16} />
                        <span>{shareUrlCopied ? 'Kopiert' : 'Kopieren'}</span>
                      </button>
                      <a href={mailtoShare()} class="{btn} border border-border-strong bg-card text-foreground hover:bg-background">
                        <Icon name="mail" size={16} />
                        Mail
                      </a>
                      <button
                        type="button"
                        onclick={() => (shareUrlVisible = false)}
                        class="{btn} col-span-2 text-muted-foreground hover:bg-muted hover:text-foreground"
                      >
                        Verbergen
                      </button>
                    </div>
                    <p class="text-xs text-muted-foreground">
                      Hinweis: dieser Link existiert nur im Speicher dieses Tabs. Wenn du das Tab
                      schließt, ist er weg — dann musst du den Request löschen und neu anlegen.
                    </p>
                  </div>
                {/if}
              </div>
            {/if}

            <button
              type="button"
              onclick={cancel}
              class="{btn} mt-3 w-full border border-danger/30 bg-card text-danger hover:bg-danger/10 sm:w-auto"
            >
              <Icon name="trash-2" size={16} />
              Request löschen
            </button>
          </div>
        {:else if request.status === 'submitted'}
          <div>
            <h2 class="text-sm font-semibold text-foreground">Geheimnis abrufen</h2>
            <p class="mt-1 text-sm text-muted-foreground sm:text-xs">
              Ein Tipp — deine entsperrte Session entwrappt den Schlüssel und entschlüsselt lokal.
              Der Server löscht den Chiffretext nach diesem Aufruf.
            </p>
            {#if decryptError}
              <p role="alert" class="mt-3 rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">{decryptError}</p>
            {/if}
            <button
              type="button"
              onclick={reveal}
              disabled={decrypting || !session.isUnlocked}
              class="mt-4 inline-flex min-h-12 w-full items-center justify-center gap-1.5 rounded-lg bg-accent px-4 text-base font-medium text-background shadow-sm hover:bg-accent-hover disabled:opacity-50 sm:min-h-11 sm:w-auto sm:text-sm"
            >
              {decrypting ? 'Entschlüssele …' : 'Abrufen & entschlüsseln'}
            </button>
          </div>
        {:else if request.status === 'expired'}
          <div class="rounded-lg border border-danger/30 bg-danger/10 p-4 text-sm text-danger">
            Dieser Request ist abgelaufen, ohne dass der Kunde eingereicht hat.
          </div>
        {:else if request.status === 'retrieved'}
          <div class="rounded-lg border border-border bg-background p-4 text-sm text-foreground">
            Das Geheimnis wurde bereits abgerufen und auf dem Server gelöscht. Es ist nicht erneut abrufbar.
          </div>
        {/if}
      </div>
    </div>

    {#if decryptedFields !== null}
      <div class="mt-4 rounded-xl border border-success/30 bg-card shadow-sm">
        <div class="flex items-center gap-2 border-b border-success/30 bg-success/10 px-4 py-3 sm:px-6">
          <Icon name="check" size={16} strokeWidth={2.5} class="text-success" />
          <h2 class="text-sm font-semibold text-success">Entschlüsselte Werte</h2>
        </div>
        <ul class="divide-y divide-border">
          {#each decryptedFields as { field, value } (field.id)}
            <li class="px-4 py-3 sm:px-6 sm:py-4">
              <div class="mb-1 flex items-center justify-between gap-2">
                <span class="min-w-0 truncate text-xs font-medium uppercase tracking-wide text-muted-foreground">{field.label}</span>
                <div class="flex shrink-0 items-center gap-1">
                  {#if field.type === 'password'}
                    <button
                      type="button"
                      onclick={() => toggleReveal(field.id)}
                      class="grid h-11 w-11 place-items-center rounded-lg text-muted-foreground hover:bg-muted hover:text-foreground"
                      title={revealed[field.id] ? 'Verbergen' : 'Anzeigen'}
                      aria-label={revealed[field.id] ? 'Verbergen' : 'Anzeigen'}
                    >
                      <Icon name={revealed[field.id] ? 'eye-off' : 'eye'} size={18} />
                    </button>
                  {/if}
                  <button
                    type="button"
                    onclick={() => copyFieldValue(field.id, value)}
                    class="inline-flex min-h-11 items-center gap-1.5 rounded-lg bg-success px-3 text-sm font-medium text-background hover:bg-success/90"
                    aria-label="{field.label} kopieren"
                  >
                    <Icon name={copiedField === field.id ? 'check' : 'copy'} size={16} />
                    <span>{copiedField === field.id ? 'Kopiert' : 'Kopieren'}</span>
                  </button>
                </div>
              </div>
              {#if field.type === 'password' && !revealed[field.id]}
                <div class="font-mono text-sm tracking-widest text-foreground">
                  {'•'.repeat(Math.min(value.length, 24))}
                </div>
              {:else if field.type === 'textarea'}
                <pre class="whitespace-pre-wrap break-words rounded-md bg-background p-2 font-mono text-sm text-foreground">{value}</pre>
              {:else}
                <div class="select-all break-all rounded-md bg-background p-2 font-mono text-sm text-foreground">{value}</div>
              {/if}
            </li>
          {/each}
        </ul>
        <p class="border-t border-success/30 px-4 py-2 text-xs text-success sm:px-6">
          Kopiere die Werte oder schließe das Tab, wenn du fertig bist. Der Server hat keinen Zugriff mehr darauf.
        </p>
      </div>
    {/if}
  {/if}
</div>
