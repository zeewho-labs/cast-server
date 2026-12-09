<script lang="ts">
  import { fly } from "svelte/transition";
  import { dismissToast, toasts } from "../../lib/store";
</script>

<div class="stack">
  {#each $toasts as t (t.id)}
    <div class="toast" data-kind={t.kind} transition:fly={{ y: 8, duration: 130 }}>
      <span class="mark mono">{t.kind === "error" ? "!" : t.kind === "ok" ? "✓" : "i"}</span>
      <span class="text sel">{t.text}</span>
      <button class="x" title="关闭" on:click={() => dismissToast(t.id)}>✕</button>
    </div>
  {/each}
</div>

<style>
  .stack {
    position: fixed;
    right: 12px;
    bottom: 12px;
    z-index: 90;
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: 460px;
    pointer-events: none;
  }

  .toast {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    padding: 6px 7px;
    background: var(--bg-head);
    border: 1px solid var(--line-strong);
    border-left-width: 2px;
    border-radius: 3px;
    box-shadow: 0 6px 20px rgba(0, 0, 0, 0.55);
    pointer-events: auto;
  }

  .toast[data-kind="error"] {
    border-left-color: var(--fail);
  }
  .toast[data-kind="ok"] {
    border-left-color: var(--ok);
  }
  .toast[data-kind="info"] {
    border-left-color: var(--accent);
  }

  .mark {
    flex: 0 0 auto;
    width: 13px;
    height: 13px;
    margin-top: 1px;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: 2px;
    font-size: 9px;
    font-weight: 700;
  }

  .toast[data-kind="error"] .mark {
    color: #1d0409;
    background: var(--fail);
  }
  .toast[data-kind="ok"] .mark {
    color: #04180d;
    background: var(--ok);
  }
  .toast[data-kind="info"] .mark {
    color: #021317;
    background: var(--accent);
  }

  .text {
    font-size: 11px;
    line-height: 1.4;
    color: var(--fg);
    word-break: break-word;
  }

  .x {
    flex: 0 0 auto;
    padding: 0 3px;
    height: 14px;
    font-size: 8px;
    background: none;
    border: none;
    color: var(--fg-mute);
  }

  .x:hover {
    background: none;
    color: var(--fg);
  }
</style>
