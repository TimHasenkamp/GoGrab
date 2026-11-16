<script lang="ts">
  // Shared chrome for /admin/login and /admin/signup: full-height, safe-area
  // aware, card vertically centred on phones so the keyboard pushes it up
  // rather than hiding the submit button.
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import { theme } from './theme.svelte';

  let { children }: { children: Snippet } = $props();
</script>

<div
  class="mx-auto flex min-h-dvh max-w-md flex-col pb-[max(1.5rem,env(safe-area-inset-bottom))] pl-[max(1rem,env(safe-area-inset-left))] pr-[max(1rem,env(safe-area-inset-right))] pt-[max(1rem,env(safe-area-inset-top))] sm:px-6 sm:py-12"
>
  <div class="mb-6 flex items-center justify-between sm:mb-8">
    <a href="/admin/login" class="flex min-h-11 items-center gap-2.5 text-foreground">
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
    <button
      type="button"
      onclick={() => theme.toggle()}
      class="grid h-11 w-11 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
      aria-label="Theme wechseln"
    >
      <Icon name={theme.current === 'dark' ? 'sun' : 'moon'} size={18} />
    </button>
  </div>

  <div class="flex flex-1 flex-col justify-center sm:block sm:flex-none">
    <div class="rounded-2xl border border-border bg-card p-5 shadow-sm sm:rounded-xl sm:p-6">
      {@render children()}
    </div>
  </div>
</div>
