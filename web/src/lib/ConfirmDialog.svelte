<script lang="ts">
  import { tick } from 'svelte';
  import { confirmStore } from './confirm.svelte';

  let cancelBtn = $state<HTMLButtonElement | null>(null);
  let sheet = $state<HTMLDivElement | null>(null);

  // Focus the safe choice when the dialog opens, lock page scroll behind it,
  // and hand focus back to whatever opened it once it closes.
  $effect(() => {
    if (!confirmStore.current) return;
    const opener = document.activeElement as HTMLElement | null;
    const root = document.documentElement;
    const prevOverflow = root.style.overflow;
    root.style.overflow = 'hidden';
    void tick().then(() => cancelBtn?.focus());
    return () => {
      root.style.overflow = prevOverflow;
      opener?.focus?.();
    };
  });

  function onKey(e: KeyboardEvent) {
    if (!confirmStore.current) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      confirmStore.resolve(false);
      return;
    }
    // Keep Tab inside the dialog.
    if (e.key === 'Tab' && sheet) {
      const items = Array.from(sheet.querySelectorAll<HTMLElement>('button'));
      const first = items[0];
      const last = items[items.length - 1];
      if (!first || !last) return;
      if (e.shiftKey && document.activeElement === first) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && document.activeElement === last) {
        e.preventDefault();
        first.focus();
      }
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#if confirmStore.current}
  {@const c = confirmStore.current}
  <!-- Backdrop tap cancels; keyboard users have Escape (handled above). -->
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div
    data-testid="confirm-backdrop"
    class="fixed inset-0 z-50 flex items-end justify-center bg-[var(--backdrop)] backdrop-blur-sm sm:items-center sm:p-4"
    onclick={(e) => {
      if (e.target === e.currentTarget) confirmStore.resolve(false);
    }}
  >
    <div
      bind:this={sheet}
      role="alertdialog"
      aria-modal="true"
      aria-labelledby="confirm-title"
      aria-describedby="confirm-body"
      class="w-full rounded-t-2xl border border-border bg-card px-5 pb-[max(1.25rem,env(safe-area-inset-bottom))] pt-3 shadow-2xl sm:max-w-sm sm:rounded-xl sm:pb-5 sm:pt-5"
    >
      <div class="mx-auto mb-3 h-1 w-10 rounded-full bg-border-strong sm:hidden" aria-hidden="true"></div>
      <h2 id="confirm-title" class="text-base font-semibold text-foreground">{c.title}</h2>
      <p id="confirm-body" class="mt-1.5 text-sm text-muted-foreground">{c.body}</p>
      <div class="mt-5 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
        <button
          bind:this={cancelBtn}
          type="button"
          onclick={() => confirmStore.resolve(false)}
          class="min-h-12 rounded-lg border border-border-strong bg-card px-4 text-base font-medium text-foreground hover:bg-background sm:min-h-11 sm:text-sm"
        >
          {c.cancelLabel}
        </button>
        <button
          type="button"
          onclick={() => confirmStore.resolve(true)}
          class="min-h-12 rounded-lg px-4 text-base font-medium text-background shadow-sm sm:min-h-11 sm:text-sm {c.destructive
            ? 'bg-danger hover:bg-danger/80'
            : 'bg-accent hover:bg-accent-hover'}"
        >
          {c.confirmLabel}
        </button>
      </div>
    </div>
  </div>
{/if}
