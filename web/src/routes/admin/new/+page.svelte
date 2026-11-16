<script lang="ts">
  import { onMount } from 'svelte';
  import { adminApi, type ApiError } from '$lib/api';
  import { generateKey, exportKeyB64url } from '$lib/crypto';
  import { session } from '$lib/session.svelte';
  import Icon from '$lib/Icon.svelte';
  import {
    type FormField,
    type FieldType,
    fieldTypeLabel,
    deriveFieldId,
    defaultSchema,
    MAX_FIELDS,
    MAX_LABEL,
    MAX_PLACEHOLDER
  } from '$lib/forms';

  let description = $state('');
  let expiresInHours = $state(72);
  let customForm = $state(false);
  let fields = $state<FormField[]>(defaultSchema());
  let submitting = $state(false);

  // Schema that's actually sent to the server: the user's custom fields when
  // the builder is toggled on, otherwise the single-textarea default. We
  // never let an empty schema reach the API.
  const schemaToSend = $derived<FormField[]>(customForm ? fields : defaultSchema());
  let error = $state<string | null>(null);
  let shareUrl = $state<string | null>(null);
  let requestId = $state<string | null>(null);
  let copied = $state(false);
  let canNativeShare = $state(false);

  onMount(() => {
    canNativeShare = typeof navigator !== 'undefined' && typeof navigator.share === 'function';
  });

  function addField(type: FieldType) {
    if (fields.length >= MAX_FIELDS) return;
    const existing = new Set(fields.map((f) => f.id));
    const defaultLabel = {
      text: 'Text',
      password: 'Passwort',
      textarea: 'Notiz'
    }[type];
    const id = deriveFieldId(defaultLabel, existing);
    fields = [...fields, { id, label: defaultLabel, type, placeholder: '' }];
  }

  function removeField(idx: number) {
    if (fields.length <= 1) {
      // keep at least one field
      fields = defaultSchema();
      return;
    }
    fields = fields.filter((_, i) => i !== idx);
  }

  function moveField(idx: number, delta: -1 | 1) {
    const target = idx + delta;
    if (target < 0 || target >= fields.length) return;
    const next = fields.slice();
    [next[idx], next[target]] = [next[target]!, next[idx]!];
    fields = next;
  }

  // Derive a stable, unique id from the final label — only on blur. Doing
  // this on every keystroke would change the {#each} key when keyed by id
  // and remount the input. The id is invisible to the operator anyway, it's
  // only used as a JSON object key in the encrypted payload.
  function commitLabel(idx: number) {
    const f = fields[idx];
    if (!f) return;
    const otherIds = new Set(fields.filter((_, i) => i !== idx).map((x) => x.id));
    const newId = deriveFieldId(f.label, otherIds);
    if (newId !== f.id) f.id = newId;
  }

  const expiryPresets = [
    { hours: 1, label: '1 Stunde' },
    { hours: 24, label: '24 Stunden' },
    { hours: 72, label: '3 Tage' },
    { hours: 168, label: '1 Woche' }
  ];

  async function submit(e: Event) {
    e.preventDefault();
    if (submitting) return;
    if (!session.isUnlocked) {
      error = 'Session ist nicht entsperrt — bitte zuerst entsperren.';
      return;
    }
    submitting = true;
    error = null;
    try {
      // Per-request AES key: stays extractable so we can put the raw form
      // into the URL fragment for the customer. The wrap call works on
      // extractable keys.
      const key = await generateKey();
      const keyB64 = await exportKeyB64url(key);
      const { wrappedKeyB64, wrapIvB64 } = await session.wrapRequestKey(key);

      const res = await adminApi.create({
        description: description.trim(),
        expires_in_hours: expiresInHours,
        wrapped_key_b64: wrappedKeyB64,
        wrap_iv_b64: wrapIvB64,
        form_schema: schemaToSend
      });
      requestId = res.request_id;
      shareUrl = `${location.origin}/r/${res.token}#${keyB64}`;
      // Keep around so /admin/[id] can offer "show share URL again" while
      // this tab stays open.
      session.rememberShareUrl(requestId, shareUrl);
      window.scrollTo({ top: 0 });
    } catch (e) {
      error = (e as Error).message || (e as ApiError).message || 'Konnte Request nicht anlegen';
    } finally {
      submitting = false;
    }
  }

  // Same-route navigation keeps component state, so reset explicitly instead
  // of reloading (a reload would drop the in-memory master key).
  function reset() {
    description = '';
    expiresInHours = 72;
    customForm = false;
    fields = defaultSchema();
    shareUrl = null;
    requestId = null;
    error = null;
    window.scrollTo({ top: 0 });
  }

  async function copyShare() {
    if (!shareUrl) return;
    await navigator.clipboard.writeText(shareUrl);
    copied = true;
    setTimeout(() => (copied = false), 1500);
  }

  async function nativeShare() {
    if (!shareUrl) return;
    try {
      await navigator.share({
        title: 'Sichere Übermittlung',
        text: `Bitte hinterlege das Geheimnis sicher über diesen einmaligen Link (${description.trim()}):`,
        url: shareUrl
      });
    } catch {
      // user dismissed the share sheet — nothing to do
    }
  }

  function mailtoHref(): string {
    if (!shareUrl) return '#';
    const subject = encodeURIComponent('Sichere Übermittlung — ' + description.trim());
    const body = encodeURIComponent(
      `Hallo,\n\nbitte hinterlege das gewünschte Geheimnis sicher über diesen einmaligen Link:\n\n${shareUrl}\n\nDer Inhalt wird in deinem Browser verschlüsselt — ich (und niemand sonst auf dem Server) kann ihn erst nach deiner Einreichung einsehen.\n\nViele Grüße`
    );
    return `mailto:?subject=${subject}&body=${body}`;
  }

  const inputClass =
    'mt-1 block min-h-11 w-full rounded-lg border border-border-strong bg-card px-3 text-sm shadow-sm focus:border-accent focus:outline-none focus:ring-1 focus:ring-accent';
  const smallLabel = 'text-xs font-medium text-muted-foreground';
  const ghostBtn =
    'inline-flex min-h-11 items-center justify-center gap-1.5 rounded-lg border border-border-strong bg-card px-4 text-sm font-medium text-foreground hover:bg-background';
  const iconBtn =
    'grid h-11 w-11 place-items-center rounded-lg text-muted-foreground hover:bg-muted hover:text-foreground disabled:opacity-30';
</script>

<svelte:head><title>GoGrab — Neuer Request</title></svelte:head>

<div class="mx-auto max-w-2xl px-4 py-5 sm:px-6 sm:py-8">
  <a href="/admin" class="mb-4 hidden min-h-11 items-center gap-1 text-sm text-muted-foreground hover:text-foreground sm:inline-flex">
    <Icon name="chevron-left" size={14} />
    Zurück zur Liste
  </a>

  {#if shareUrl}
    <!-- Success / share screen -->
    <div class="rounded-xl border border-success/30 bg-card shadow-sm">
      <div class="border-b border-success/30 bg-success/10 px-4 py-4 sm:px-6">
        <div class="flex items-center gap-2">
          <Icon name="check" size={20} strokeWidth={2.5} class="text-success" />
          <h1 class="text-lg font-semibold text-success">Request angelegt</h1>
        </div>
        <p class="mt-1 text-sm text-success">
          Schicke diesen Link an deinen Kunden. Er gibt dort das Geheimnis ein.
        </p>
      </div>

      <div class="space-y-4 p-4 sm:p-6">
        <div>
          <label for="share" class="text-xs font-medium uppercase tracking-wide text-muted-foreground">
            Share-URL
          </label>
          <textarea
            id="share"
            readonly
            rows="3"
            onfocus={(e) => (e.currentTarget as HTMLTextAreaElement).select()}
            class="mt-1 w-full resize-none break-all rounded-lg border border-border-strong bg-background p-3 font-mono text-xs text-foreground"
            >{shareUrl}</textarea
          >
          <div class="mt-2 grid gap-2 {canNativeShare ? 'grid-cols-2' : 'grid-cols-1'} sm:flex">
            {#if canNativeShare}
              <button
                type="button"
                onclick={nativeShare}
                class="inline-flex min-h-12 items-center justify-center gap-1.5 rounded-lg bg-accent px-4 text-sm font-medium text-background shadow-sm hover:bg-accent-hover sm:min-h-11"
              >
                <Icon name="link" size={16} />
                Teilen …
              </button>
            {/if}
            <button
              type="button"
              onclick={copyShare}
              class="inline-flex min-h-12 items-center justify-center gap-1.5 rounded-lg px-4 text-sm font-medium shadow-sm sm:min-h-11 {canNativeShare
                ? 'border border-border-strong bg-card text-foreground hover:bg-background'
                : 'bg-accent text-background hover:bg-accent-hover'}"
            >
              <Icon name={copied ? 'check' : 'copy'} size={16} />
              {copied ? 'Kopiert' : 'Kopieren'}
            </button>
          </div>
        </div>

        <div class="rounded-lg border border-border bg-background p-3 text-sm text-foreground">
          <p class="font-medium text-foreground">Was passiert jetzt?</p>
          <ol class="mt-1 list-decimal space-y-0.5 pl-4 text-foreground">
            <li>Schicke den Link per Mail / Messenger an den Kunden.</li>
            <li>
              Sobald er einreicht, tippe im Request-Detail auf <em>Abrufen</em> — deine
              entsperrte Session entschlüsselt das Geheimnis automatisch.
            </li>
            <li>Beim Abruf wird der Chiffretext einmalig gelesen und auf dem Server gelöscht.</li>
          </ol>
          <p class="mt-2 text-xs text-muted-foreground">
            Den Link musst du dir nicht merken — der Schlüssel liegt mehrfach verschlüsselt auch in deiner Datenbank.
          </p>
        </div>

        <div class="grid gap-2 pt-1 sm:flex sm:flex-wrap">
          <a href={mailtoHref()} class={ghostBtn}>
            <Icon name="mail" size={16} />
            Per Mail senden
          </a>
          <a href="/admin/{requestId}" class={ghostBtn}>Zum Request</a>
          <button type="button" onclick={reset} class={ghostBtn}>Noch einen anlegen</button>
        </div>
      </div>
    </div>
  {:else}
    <!-- Form -->
    <div class="rounded-xl border border-border bg-card shadow-sm">
      <div class="border-b border-border px-4 py-4 sm:px-6">
        <h1 class="text-lg font-semibold text-foreground">Neuer Secret-Request</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          Beschreibe, was der Kunde eingeben soll. Der Inhalt wird im Browser des Kunden verschlüsselt — der Server bekommt nie Klartext zu sehen.
        </p>
      </div>

      <form onsubmit={submit} class="space-y-6 p-4 sm:space-y-5 sm:p-6">
        <div>
          <label for="desc" class="block text-sm font-medium text-foreground">
            Beschreibung
            <span class="font-normal text-muted-foreground">— dem Kunden angezeigt</span>
          </label>
          <input
            id="desc"
            required
            maxlength="200"
            enterkeyhint="done"
            autocomplete="off"
            bind:value={description}
            class={inputClass}
            placeholder="z.B. Bitte hinterlege dein WLAN-Passwort"
          />
          <p class="mt-1 text-xs text-muted-foreground">{description.length}/200 Zeichen</p>
        </div>

        <fieldset>
          <legend class="block text-sm font-medium text-foreground">Ablaufzeit</legend>
          <div class="mt-2 grid grid-cols-2 gap-2 sm:flex sm:flex-wrap">
            {#each expiryPresets as p (p.hours)}
              <button
                type="button"
                aria-pressed={expiresInHours === p.hours}
                onclick={() => (expiresInHours = p.hours)}
                class="min-h-11 rounded-lg border px-3 text-sm font-medium transition {expiresInHours === p.hours
                  ? 'border-accent bg-accent text-background'
                  : 'border-border-strong bg-card text-foreground hover:border-accent'}"
              >
                {p.label}
              </button>
            {/each}
            <label class="col-span-2 flex items-center gap-2 text-sm text-muted-foreground">
              <span>oder</span>
              <input
                type="number"
                inputmode="numeric"
                enterkeyhint="done"
                min="1"
                max="720"
                aria-label="Stunden"
                bind:value={expiresInHours}
                class="min-h-11 w-24 rounded-lg border border-border-strong px-3 text-sm"
              />
              <span>Stunden</span>
            </label>
          </div>
        </fieldset>

        <!-- Form builder (collapsed by default) -->
        <div>
          <div class="flex items-center justify-between gap-3">
            <div>
              <span id="custom-form-label" class="text-sm font-medium text-foreground">Eigenes Formular</span>
              <p class="mt-0.5 text-xs text-muted-foreground">
                {#if customForm}
                  Du baust eigene Felder. Bei Passwort-Feldern bekommt der Kunde einen Generator.
                {:else}
                  Aus: ein mehrzeiliges Textfeld für freien Text.
                {/if}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={customForm}
              aria-labelledby="custom-form-label"
              onclick={() => (customForm = !customForm)}
              class="grid h-11 w-14 shrink-0 place-items-center"
            >
              <span class="relative inline-block h-6 w-11 rounded-full transition-colors {customForm ? 'bg-accent' : 'bg-border-strong'}">
                <span
                  class="absolute left-0.5 top-0.5 h-5 w-5 rounded-full bg-card shadow transition-transform {customForm
                    ? 'translate-x-5'
                    : ''}"
                ></span>
              </span>
            </button>
          </div>

          {#if customForm}
            <div class="mt-3">
              <div class="mb-2 flex items-center justify-end">
                <span class="text-xs text-muted-foreground">{fields.length} / {MAX_FIELDS} Felder</span>
              </div>

              <ul class="space-y-3">
                {#each fields as f, idx (idx)}
                  <li class="rounded-lg border border-border bg-background p-3">
                    <div class="grid grid-cols-12 gap-x-2 gap-y-3">
                      <div class="col-span-12 sm:col-span-7">
                        <label class={smallLabel} for="label-{idx}">Label</label>
                        <input
                          id="label-{idx}"
                          required
                          maxlength={MAX_LABEL}
                          enterkeyhint="next"
                          autocomplete="off"
                          bind:value={fields[idx]!.label}
                          onblur={() => commitLabel(idx)}
                          class={inputClass}
                          placeholder="z.B. WLAN-Passwort"
                        />
                      </div>
                      <div class="col-span-12 sm:col-span-5">
                        <label class={smallLabel} for="type-{idx}">Typ</label>
                        <select id="type-{idx}" bind:value={fields[idx]!.type} class={inputClass}>
                          <option value="text">{fieldTypeLabel.text}</option>
                          <option value="password">{fieldTypeLabel.password}</option>
                          <option value="textarea">{fieldTypeLabel.textarea}</option>
                        </select>
                      </div>
                      <div class="col-span-12">
                        <label class={smallLabel} for="ph-{idx}">
                          Platzhalter <span class="font-normal text-muted-foreground/70">— optional</span>
                        </label>
                        <input
                          id="ph-{idx}"
                          maxlength={MAX_PLACEHOLDER}
                          enterkeyhint="next"
                          autocomplete="off"
                          bind:value={fields[idx]!.placeholder}
                          class={inputClass}
                          placeholder="z.B. FritzBox-Standard…"
                        />
                      </div>
                    </div>
                    <div class="mt-2 flex items-center justify-between border-t border-border pt-2">
                      <div class="flex items-center gap-1">
                        <button
                          type="button"
                          onclick={() => moveField(idx, -1)}
                          disabled={idx === 0}
                          class={iconBtn}
                          aria-label="Feld {idx + 1} nach oben"
                        >
                          <Icon name="arrow-up" size={18} />
                        </button>
                        <button
                          type="button"
                          onclick={() => moveField(idx, 1)}
                          disabled={idx === fields.length - 1}
                          class={iconBtn}
                          aria-label="Feld {idx + 1} nach unten"
                        >
                          <Icon name="arrow-down" size={18} />
                        </button>
                      </div>
                      <button
                        type="button"
                        onclick={() => removeField(idx)}
                        class="inline-flex min-h-11 items-center gap-1.5 rounded-lg px-3 text-sm text-muted-foreground hover:bg-danger/15 hover:text-danger"
                        aria-label="Feld {idx + 1} entfernen"
                      >
                        <Icon name="trash-2" size={16} />
                        <span>Entfernen</span>
                      </button>
                    </div>
                  </li>
                {/each}
              </ul>

              <div class="mt-3 grid grid-cols-3 gap-2 sm:flex sm:flex-wrap">
                <button
                  type="button"
                  onclick={() => addField('text')}
                  disabled={fields.length >= MAX_FIELDS}
                  class="{ghostBtn} px-2 disabled:opacity-50"
                >
                  + Text
                </button>
                <button
                  type="button"
                  onclick={() => addField('password')}
                  disabled={fields.length >= MAX_FIELDS}
                  class="{ghostBtn} px-2 disabled:opacity-50"
                >
                  + Passwort
                </button>
                <button
                  type="button"
                  onclick={() => addField('textarea')}
                  disabled={fields.length >= MAX_FIELDS}
                  class="{ghostBtn} px-2 disabled:opacity-50"
                >
                  + Mehrzeilig
                </button>
              </div>
            </div>
          {/if}
        </div>

        {#if error}
          <div role="alert" class="rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-sm text-danger">
            {error}
          </div>
        {/if}

        <div class="flex flex-col-reverse gap-2 border-t border-border pt-4 sm:flex-row sm:items-center sm:gap-3">
          <a href="/admin" class="inline-flex min-h-11 items-center justify-center text-sm text-muted-foreground hover:text-foreground sm:px-2">
            Abbrechen
          </a>
          <button
            type="submit"
            disabled={submitting || !description.trim()}
            class="inline-flex min-h-12 items-center justify-center gap-1.5 rounded-lg bg-accent px-5 text-base font-medium text-background shadow-sm hover:bg-accent-hover disabled:cursor-not-allowed disabled:opacity-50 sm:order-first sm:min-h-11 sm:text-sm"
          >
            {#if submitting}
              <Icon name="refresh-cw" size={16} class="animate-spin" />
              Wird angelegt …
            {:else}
              Request anlegen
            {/if}
          </button>
        </div>
      </form>
    </div>

    <!-- Flow explanation -->
    <div class="mt-6 grid gap-3 sm:grid-cols-3">
      {#each [
        { n: 1, t: 'Link erzeugen', d: 'Der AES-256-Schlüssel wird in deinem Browser erstellt.' },
        { n: 2, t: 'Link teilen', d: 'Der Kunde öffnet ihn und gibt das Geheimnis ein.' },
        { n: 3, t: 'Einmalig abrufen', d: 'Du entschlüsselst lokal. Der Server löscht den Chiffretext.' }
      ] as step (step.n)}
        <div class="flex gap-3 rounded-lg border border-border bg-card p-3 sm:block">
          <div class="grid h-6 w-6 shrink-0 place-items-center rounded-full bg-accent text-xs font-semibold text-background">
            {step.n}
          </div>
          <div>
            <div class="text-sm font-medium text-foreground sm:mt-2">{step.t}</div>
            <div class="mt-0.5 text-xs text-muted-foreground">{step.d}</div>
          </div>
        </div>
      {/each}
    </div>
  {/if}
</div>
