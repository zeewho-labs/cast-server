<script lang="ts">
  import { createEventDispatcher, onDestroy } from 'svelte';
  import {
    BRIDGE_TARGETS,
    copyTextToClipboard,
    getBridgeTarget,
    type PlatformId,
  } from '../lib/bridgeInstall';

  export let platformId: PlatformId = 'mac-arm64';

  const dispatch = createEventDispatcher<{
    selectPlatform: { id: PlatformId };
    retry: void;
  }>();

  let copied = false;
  let copyTimer: number | null = null;

  $: target = getBridgeTarget(platformId);

  async function copyCommand(): Promise<void> {
    await copyTextToClipboard(target.command);
    copied = true;
    if (copyTimer !== null) window.clearTimeout(copyTimer);
    copyTimer = window.setTimeout(() => {
      copied = false;
      copyTimer = null;
    }, 1200);
  }

  onDestroy(() => {
    if (copyTimer !== null) window.clearTimeout(copyTimer);
  });
</script>

<div class="install-card">
  <!-- Row 1: Bridge label + 4-way OS Selector -->
  <div class="install-head">
    <div class="head-label">
      <span class="offline-dot" />
      <span>Bridge</span>
    </div>

    <div class="os-seg" role="group" aria-label="OS">
      {#each BRIDGE_TARGETS as item}
        <button
          type="button"
          class="os-btn"
          class:active={platformId === item.id}
          aria-pressed={platformId === item.id}
          on:click={() => dispatch('selectPlatform', { id: item.id })}
        >
          {item.label}
        </button>
      {/each}
    </div>
  </div>

  <!-- Row 2: One-Line Click-to-Copy Command Chip -->
  <button
    type="button"
    class="cmd-chip mono"
    class:copied
    on:click={copyCommand}
  >
    <span class="cmd-prompt">{target.prompt}</span>
    <span class="cmd-text">{target.command}</span>
    <span class="cmd-copy" aria-hidden="true">
      {#if copied}
        <svg viewBox="0 0 12 12" width="12" height="12" fill="none">
          <path
            d="M2.2 6.4L4.7 8.9L9.8 3.3"
            stroke="currentColor"
            stroke-width="1.5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      {:else}
        <svg viewBox="0 0 12 12" width="12" height="12" fill="none">
          <rect
            x="4"
            y="4"
            width="6.2"
            height="6.2"
            rx="1.2"
            stroke="currentColor"
            stroke-width="1.2"
          />
          <path
            d="M8 4V2.9C8 2.3 7.5 1.8 6.9 1.8H2.9C2.3 1.8 1.8 2.3 1.8 2.9V6.9C1.8 7.5 2.3 8 2.9 8H4"
            stroke="currentColor"
            stroke-width="1.2"
          />
        </svg>
      {/if}
    </span>
  </button>

  <!-- Row 3: Download + Retry Verbs -->
  <div class="install-actions">
    <a
      class="dl-btn"
      href={target.downloadUrl}
      target="_blank"
      rel="noopener noreferrer"
      download={target.filename}
    >
      <svg viewBox="0 0 12 12" width="12" height="12" fill="none" aria-hidden="true">
        <path
          d="M6 1.8V7.8M6 7.8L3.4 5.2M6 7.8L8.6 5.2M2.2 9.8H9.8"
          stroke="currentColor"
          stroke-width="1.45"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
      <span>Download</span>
    </a>

    <button
      type="button"
      class="retry-inline"
      on:click={() => dispatch('retry')}
    >
      <svg viewBox="0 0 12 12" width="12" height="12" fill="none" aria-hidden="true">
        <path
          d="M9.8 6A3.8 3.8 0 1 1 8.7 3.3M9.8 2.2V4.1H7.9"
          stroke="currentColor"
          stroke-width="1.3"
          stroke-linecap="round"
          stroke-linejoin="round"
        />
      </svg>
      <span>Retry</span>
    </button>
  </div>
</div>

<style>
  .install-card {
    width: 100%;
    padding: 10px;
    border-radius: 16px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    background: rgba(12, 16, 23, 0.78);
    backdrop-filter: blur(16px);
    -webkit-backdrop-filter: blur(16px);
    border: 1px solid var(--hairline-strong);
    box-shadow:
      0 14px 36px rgba(0, 0, 0, 0.52),
      inset 0 1px 0 rgba(255, 255, 255, 0.08);
  }

  .install-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .head-label {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding-left: 2px;
  }

  .offline-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--state-idle);
    flex-shrink: 0;
  }

  .os-seg {
    display: inline-flex;
    align-items: center;
    height: 24px;
    padding: 2px;
    border-radius: 9999px;
    background: var(--hud-well);
    border: 1px solid rgba(255, 255, 255, 0.06);
    gap: 2px;
  }

  .os-btn {
    height: 18px;
    padding: 0 7px;
    border-radius: 9999px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    white-space: nowrap;
    transition:
      background 140ms ease,
      color 140ms ease;
  }

  .os-btn:hover:not(.active) {
    color: var(--ink-primary);
  }

  .os-btn.active {
    background: var(--hud-well-active);
    color: var(--ink-primary);
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.14),
      0 1px 3px rgba(0, 0, 0, 0.4);
  }

  .cmd-chip {
    width: 100%;
    height: 30px;
    padding: 0 10px;
    border-radius: 9px;
    background: var(--hud-input);
    border: 1px solid var(--hairline);
    display: flex;
    align-items: center;
    gap: 7px;
    text-align: left;
    transition:
      border-color 160ms ease,
      background 160ms ease,
      transform 120ms ease;
  }

  .cmd-chip:hover {
    border-color: var(--hairline-strong);
    background: rgba(8, 12, 18, 0.72);
  }

  .cmd-chip:active {
    transform: scale(0.985);
  }

  .cmd-chip.copied {
    border-color: rgba(46, 229, 157, 0.48);
  }

  .cmd-prompt {
    font-size: 11px;
    color: var(--accent-cyan);
    opacity: 0.75;
    flex-shrink: 0;
  }

  .cmd-text {
    flex: 1;
    min-width: 0;
    font-size: 10.5px;
    color: var(--ink-secondary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .cmd-copy {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: color 140ms ease;
  }

  .cmd-chip:hover .cmd-copy {
    color: var(--ink-secondary);
  }

  .cmd-chip.copied .cmd-copy {
    color: var(--state-streaming);
  }

  .install-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .dl-btn {
    flex: 1;
    height: 30px;
    padding: 0 14px;
    border-radius: 9999px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    text-decoration: none;
    background: var(--accent-cyan);
    color: #031318;
    font-size: 11.5px;
    font-weight: 600;
    box-shadow:
      0 0 14px rgba(42, 232, 255, 0.24),
      inset 0 1px 0 rgba(255, 255, 255, 0.42);
    transition:
      filter 160ms ease,
      transform 120ms ease;
  }

  .dl-btn:hover {
    filter: brightness(1.08);
  }

  .dl-btn:active {
    transform: scale(0.97);
  }

  .dl-btn:focus-visible {
    outline: 1px solid rgba(42, 232, 255, 0.75);
    outline-offset: 2px;
  }

  .retry-inline {
    height: 30px;
    padding: 0 14px;
    border-radius: 9999px;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    background: var(--hud-well);
    border: 1px solid var(--hairline);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    flex-shrink: 0;
    transition:
      background 140ms ease,
      color 140ms ease,
      border-color 140ms ease,
      transform 120ms ease;
  }

  .retry-inline:hover {
    background: var(--hud-well-active);
    border-color: var(--hairline-strong);
    color: var(--ink-primary);
  }

  .retry-inline:active {
    transform: scale(0.97);
  }
</style>
