<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import type { Segment } from "../../lib/ui";

  /** 互斥切换（端口变体这类）。受控：只 dispatch select。 */
  export let options: Segment[] = [];
  export let value = "";
  export let disabled = false;
  export let size: "sm" | "md" = "md";

  const dispatch = createEventDispatcher<{ select: string }>();

  function pick(v: string) {
    if (disabled || v === value) return;
    dispatch("select", v);
  }
</script>

<div class="seg" class:disabled data-size={size} role="tablist">
  {#each options as opt (opt.value)}
    <button
      type="button"
      class="item"
      class:sel={opt.value === value}
      role="tab"
      aria-selected={opt.value === value}
      title={opt.title || opt.label}
      {disabled}
      on:click={() => pick(opt.value)}
    >
      <span class="main">{opt.label}</span>
      {#if opt.sub}<span class="sub mono">{opt.sub}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    padding: 2px;
    gap: 2px;
    background: var(--bg-input);
    border: 1px solid var(--line);
    border-radius: 4px;
  }

  .item {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0;
    background: transparent;
    border: 1px solid transparent;
    border-radius: 3px;
    padding: 3px 10px;
    color: var(--fg-mute);
    line-height: 1.3;
  }

  .seg[data-size="sm"] .item {
    padding: 2px 7px;
  }

  .item:hover:not(:disabled):not(.sel) {
    background: var(--bg-hover);
    color: var(--fg-dim);
    border-color: transparent;
  }

  .item.sel {
    background: var(--accent-wash);
    border-color: rgba(34, 211, 238, 0.32);
    color: var(--accent);
  }

  .main {
    font-size: 11px;
    font-weight: 600;
    white-space: nowrap;
  }

  .sub {
    font-size: 9px;
    opacity: 0.7;
    white-space: nowrap;
  }

  .seg.disabled {
    opacity: 0.55;
  }
</style>
