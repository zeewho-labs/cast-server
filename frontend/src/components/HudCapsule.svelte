<script lang="ts">
  import { createEventDispatcher, onDestroy } from 'svelte';
  import Icon from './Icon.svelte';
  import { splitEndpoint, type CastMode, type CastStatus } from '../lib/protocol';

  export let status: CastStatus = 'idle';
  export let mode: CastMode = 'hu';
  export let running = false;
  export let recording = false;
  export let bridgeOnline = false;
  export let serviceName = 'EasyConn';
  export let endpoint = '';
  export let probePort = 10930;
  export let probeShifted = false;
  export let width = 1024;
  export let height = 600;
  export let fpsText = '--';
  export let rateVal = '--';
  export let rateUnit = 'Mbps';
  export let latencyText = '--';
  export let latencySeverity: 'normal' | 'warn' | 'bad' = 'normal';
  export let fullscreen = false;
  export let hudHidden = false;
  export let settingsOpen = false;
  export let logOpen = false;
  export let logUnreadLevel: 'none' | 'warn' | 'error' = 'none';
  export let logCount = 0;

  const dispatch = createEventDispatcher<{
    selectMode: { mode: CastMode };
    toggleRun: void;
    toggleRec: void;
    toggleFullscreen: void;
    toggleLog: void;
    toggleSettings: void;
  }>();

  let copied = false;
  let copyTimer: number | null = null;

  $: displayEndpoint =
    mode === 'loopback'
      ? `127.0.0.1:${probePort || 10930}`
      : endpoint || `127.0.0.1:${probePort || 10930}`;

  $: epParts = splitEndpoint(displayEndpoint);
  $: isStreaming = status === 'streaming';
  $: isListening = status === 'listening' || status === 'connecting';
  $: recDisabled = mode === 'demo' || !bridgeOnline;

  async function copyEndpoint(): Promise<void> {
    if (!displayEndpoint) return;
    try {
      await navigator.clipboard.writeText(displayEndpoint);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = displayEndpoint;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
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

<div
  class="hud-dock"
  class:is-hidden={fullscreen && isStreaming && hudHidden && !settingsOpen && !logOpen}
>
  <slot name="popover" />

  <div
    class="hud-capsule"
    class:auto-dim={isStreaming && !settingsOpen && !logOpen}
    role="toolbar"
    aria-label="ZEEHO"
  >
    <!-- Cluster 1: LED + Endpoint -->
    <div class="cluster ep-cluster">
      <span
        class="led"
        class:led-idle={status === 'idle'}
        class:led-listening={isListening}
        class:led-streaming={isStreaming}
        class:led-error={status === 'error'}
      />

      {#if mode === 'demo'}
        <span class="ep-static mono">WASM</span>
      {:else}
        <button
          type="button"
          class="ep-btn mono"
          class:copied
          on:click={copyEndpoint}
        >
          {#if mode === 'hu'}
            <span class="ep-svc">{serviceName || 'EasyConn'} ·</span>
          {/if}
          <span class="ep-addr">
            {epParts.host}{#if epParts.port}<span class="ep-colon">:</span><span
                class:shifted={mode === 'hu' && probeShifted}>{epParts.port}</span
              >{/if}
          </span>
          <span class="copy-icon" aria-hidden="true">
            <Icon name={copied ? 'check' : 'copy'} size={12} strokeWidth={copied ? 2.2 : 1.9} />
          </span>
        </button>
      {/if}
    </div>

    <span class="divider" />

    <!-- Cluster 2: Telemetry Strip -->
    <div class="cluster telem-cluster mono" class:is-idle={fpsText === '--'}>
      <span class="slot slot-res">{width > 0 && height > 0 ? `${width}×${height}` : '--'}</span>
      <span class="slot slot-fps">
        <span class="val">{fpsText}</span><span class="unit">fps</span>
      </span>
      <span class="slot slot-rate">
        <span class="val">{rateVal}</span><span class="unit">{rateUnit}</span>
      </span>
      <span
        class="slot slot-lat"
        class:lat-warn={latencySeverity === 'warn'}
        class:lat-bad={latencySeverity === 'bad'}
      >
        <span class="val">{latencyText}</span><span class="unit">ms</span>
      </span>
    </div>

    <span class="divider" />

    <!-- Cluster 3: 3-Way Mode Segmented Control -->
    <div class="cluster seg-pill" role="group" aria-label="Mode">
      <button
        type="button"
        class="seg-btn"
        class:active={mode === 'hu'}
        aria-pressed={mode === 'hu'}
        on:click={() => dispatch('selectMode', { mode: 'hu' })}
      >
        HU
      </button>
      <button
        type="button"
        class="seg-btn"
        class:active={mode === 'loopback'}
        aria-pressed={mode === 'loopback'}
        on:click={() => dispatch('selectMode', { mode: 'loopback' })}
      >
        Loopback
      </button>
      <button
        type="button"
        class="seg-btn"
        class:active={mode === 'demo'}
        aria-pressed={mode === 'demo'}
        on:click={() => dispatch('selectMode', { mode: 'demo' })}
      >
        Demo
      </button>
    </div>

    <span class="divider" />

    <!-- Cluster 4: Primary Verb Action -->
    <button
      type="button"
      class="primary-btn"
      class:is-stop={running}
      on:click={() => dispatch('toggleRun')}
    >
      {running ? 'Stop' : 'Start'}
    </button>

    <span class="divider" />

    <!-- Cluster 5: Utility Controls -->
    <div class="cluster util-cluster">
      <button
        type="button"
        class="util-btn rec-btn"
        class:is-rec={recording && !recDisabled}
        disabled={recDisabled}
        on:click={() => dispatch('toggleRec')}
      >
        <span class="rec-dot" />
        <span>Rec</span>
      </button>

      <button
        type="button"
        class="util-btn"
        on:click={() => dispatch('toggleFullscreen')}
      >
        <Icon name={fullscreen ? 'minimize' : 'maximize'} size={13} strokeWidth={2} />
        <span>{fullscreen ? 'Exit' : 'Full'}</span>
      </button>

      <button
        type="button"
        class="util-btn log-btn"
        class:open={logOpen}
        disabled={mode === 'demo' && !bridgeOnline && logCount === 0}
        aria-expanded={logOpen}
        on:click={() => dispatch('toggleLog')}
      >
        <Icon name="terminal" size={13} strokeWidth={2} />
        <span>Log</span>
        {#if !logOpen && logUnreadLevel !== 'none'}
          <span
            class="log-alert-dot"
            class:is-error={logUnreadLevel === 'error'}
            class:is-warn={logUnreadLevel === 'warn'}
          />
        {/if}
      </button>

      <button
        type="button"
        class="gear-btn"
        class:open={settingsOpen}
        aria-label="Settings"
        aria-expanded={settingsOpen}
        on:click={() => dispatch('toggleSettings')}
      >
        <span class="gear-icon" aria-hidden="true">
          <Icon name="settings" size={15} strokeWidth={1.9} />
        </span>
      </button>
    </div>
  </div>
</div>

<style>
  .hud-dock {
    position: fixed;
    bottom: 16px;
    left: 50%;
    transform: translate3d(-50%, 0, 0);
    z-index: 30;
    max-width: calc(100vw - 24px);
    transition:
      opacity 260ms var(--ease-expo),
      transform 260ms var(--ease-expo);
    will-change: transform, opacity;
  }

  .hud-dock.is-hidden {
    opacity: 0;
    transform: translate3d(-50%, 10px, 0);
    pointer-events: none;
  }

  .hud-capsule {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 44px;
    padding: 0 8px 0 14px;
    border-radius: 9999px;
    background: var(--hud-glass);
    backdrop-filter: blur(22px) saturate(160%);
    -webkit-backdrop-filter: blur(22px) saturate(160%);
    border: 1px solid var(--hairline);
    box-shadow:
      0 18px 44px -10px rgba(0, 0, 0, 0.78),
      inset 0 1px 0 var(--hairline-specular);
    transition:
      opacity 220ms ease,
      background 220ms ease,
      border-color 220ms ease;
    white-space: nowrap;
  }

  .hud-capsule.auto-dim {
    opacity: 0.54;
  }

  .hud-capsule:hover,
  .hud-capsule:focus-within {
    opacity: 1;
    background: var(--hud-glass-hover);
    border-color: var(--hairline-strong);
  }

  .cluster {
    display: flex;
    align-items: center;
  }

  .divider {
    width: 1px;
    height: 18px;
    background: var(--hairline-divider);
    flex-shrink: 0;
  }

  /* Cluster 1: LED + Endpoint */
  .ep-cluster {
    gap: 8px;
  }

  .led {
    position: relative;
    width: 16px;
    height: 16px;
    display: grid;
    place-items: center;
    flex-shrink: 0;
  }

  .led::before {
    content: '';
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--state-idle);
  }

  .led::after {
    content: '';
    position: absolute;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    opacity: 0;
    pointer-events: none;
    will-change: transform, opacity;
  }

  .led-listening::before {
    background: var(--state-listening);
  }

  .led-listening::after {
    background: var(--state-listening);
    animation: led-pulse 1.8s var(--ease-expo) infinite;
  }

  .led-streaming::before {
    background: var(--state-streaming);
  }

  .led-streaming::after {
    background: rgba(46, 229, 157, 0.32);
    transform: scale(1.85);
    opacity: 1;
  }

  .led-error::before {
    background: var(--state-error);
  }

  .led-error::after {
    background: rgba(255, 71, 102, 0.32);
    transform: scale(1.85);
    opacity: 1;
  }

  @keyframes led-pulse {
    0% {
      transform: scale(1);
      opacity: 0.65;
    }
    100% {
      transform: scale(2.1);
      opacity: 0;
    }
  }

  .ep-static {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    letter-spacing: 0.04em;
    padding: 0 4px;
  }

  .ep-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 7px;
    border-radius: 9999px;
    font-size: 12px;
    color: var(--ink-primary);
    border: 1px solid transparent;
    transition:
      background 140ms ease,
      border-color 160ms ease,
      transform 120ms ease;
  }

  .ep-btn:active:not(:disabled) {
    transform: scale(0.97);
  }

  .ep-btn:hover {
    background: var(--hud-well);
    border-color: var(--hairline);
  }

  .ep-btn.copied {
    border-color: rgba(46, 229, 157, 0.45);
  }

  .ep-svc {
    color: var(--ink-secondary);
    font-family: var(--font-sans);
    font-weight: 500;
  }

  .ep-colon {
    color: var(--ink-muted);
  }

  .shifted {
    color: var(--state-listening);
  }

  .copy-icon {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    margin-left: 2px;
  }

  .ep-btn:hover .copy-icon {
    color: var(--ink-secondary);
  }

  .ep-btn.copied .copy-icon {
    color: var(--state-streaming);
  }

  /* Cluster 2: Telemetry */
  .telem-cluster {
    gap: 12px;
    font-size: 11.5px;
    color: var(--ink-primary);
  }

  .telem-cluster.is-idle .val {
    color: var(--ink-ghost);
  }

  .telem-cluster.is-idle .slot-res {
    color: var(--ink-muted);
  }

  .slot {
    display: inline-flex;
    align-items: baseline;
    justify-content: flex-end;
    gap: 3px;
  }

  .slot-res {
    min-width: 66px;
    justify-content: center;
    color: var(--ink-secondary);
  }

  .slot-fps {
    min-width: 46px;
  }

  .slot-rate {
    min-width: 68px;
  }

  .slot-lat {
    min-width: 42px;
  }

  .slot-lat.lat-warn .val {
    color: var(--state-listening);
  }

  .slot-lat.lat-bad .val {
    color: var(--state-error);
  }

  .unit {
    font-size: 9.5px;
    color: var(--ink-muted);
  }

  /* Cluster 3: Mode Segmented Control */
  .seg-pill {
    height: 28px;
    padding: 2px;
    border-radius: 9999px;
    background: var(--hud-well);
    border: 1px solid rgba(255, 255, 255, 0.06);
    gap: 2px;
  }

  .seg-btn {
    height: 22px;
    padding: 0 10px;
    border-radius: 9999px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background 160ms ease,
      color 160ms ease,
      box-shadow 160ms ease;
  }

  .seg-btn:hover:not(.active) {
    color: var(--ink-primary);
  }

  .seg-btn.active {
    background: var(--hud-well-active);
    color: var(--ink-primary);
    box-shadow:
      inset 0 1px 0 rgba(255, 255, 255, 0.14),
      0 1px 3px rgba(0, 0, 0, 0.4);
  }

  /* Cluster 4: Primary Action */
  .primary-btn {
    height: 30px;
    min-width: 72px;
    padding: 0 14px;
    border-radius: 9999px;
    font-size: 12px;
    font-weight: 600;
    background: var(--accent-cyan);
    color: #031318;
    box-shadow:
      0 0 16px rgba(42, 232, 255, 0.28),
      inset 0 1px 0 rgba(255, 255, 255, 0.45);
    transition:
      background 160ms ease,
      color 160ms ease,
      border-color 160ms ease,
      filter 160ms ease,
      transform 120ms ease;
  }

  .primary-btn:hover {
    filter: brightness(1.08);
  }

  .primary-btn:active:not(:disabled),
  .util-btn:active:not(:disabled),
  .gear-btn:active:not(:disabled) {
    transform: scale(0.97);
  }

  .primary-btn.is-stop {
    background: rgba(255, 71, 102, 0.16);
    color: #ff6b84;
    border: 1px solid rgba(255, 71, 102, 0.38);
    box-shadow: none;
  }

  .primary-btn.is-stop:hover {
    background: var(--state-error);
    color: #190408;
    border-color: var(--state-error);
    filter: none;
  }

  /* Cluster 5: Utilities */
  .util-cluster {
    gap: 4px;
  }

  .util-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 10px;
    border-radius: 9999px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    border: 1px solid transparent;
    transition:
      background 140ms ease,
      color 140ms ease,
      border-color 140ms ease,
      opacity 140ms ease,
      transform 120ms ease;
  }

  .util-btn:hover:not(:disabled) {
    background: var(--hud-well);
    color: var(--ink-primary);
  }

  .util-btn:disabled {
    opacity: 0.35;
  }

  .rec-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--ink-muted);
    flex-shrink: 0;
  }

  .rec-btn.is-rec {
    background: rgba(255, 59, 92, 0.14);
    border-color: rgba(255, 59, 92, 0.38);
    color: #ff6b84;
  }

  .rec-btn.is-rec .rec-dot {
    background: var(--state-recording);
    animation: rec-pulse 1.2s ease-in-out infinite;
    will-change: opacity, transform;
  }

  @keyframes rec-pulse {
    0%,
    100% {
      opacity: 1;
      transform: scale(1);
    }
    50% {
      opacity: 0.4;
      transform: scale(0.82);
    }
  }

  .gear-btn {
    width: 28px;
    height: 28px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-secondary);
    transition:
      background 140ms ease,
      color 140ms ease,
      transform 120ms ease;
  }

  .gear-btn:hover {
    background: var(--hud-well);
    color: var(--ink-primary);
  }

  .gear-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: transform 240ms var(--ease-expo);
  }

  .gear-btn.open {
    color: var(--accent-cyan);
    background: var(--accent-cyan-soft);
  }

  .gear-btn.open .gear-icon {
    transform: rotate(30deg);
  }

  .log-btn {
    position: relative;
    padding: 0 9px;
  }

  .log-btn.open {
    color: var(--accent-cyan);
    background: var(--accent-cyan-soft);
    border-color: rgba(42, 232, 255, 0.28);
  }

  .log-alert-dot {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    flex-shrink: 0;
  }

  .log-alert-dot.is-warn {
    background: var(--state-listening);
  }

  .log-alert-dot.is-error {
    background: var(--state-error);
  }

  @media (max-width: 980px) {
    .ep-svc {
      display: none;
    }
  }

  @media (max-width: 860px) {
    .slot-res,
    .slot-lat {
      display: none;
    }
  }
</style>
