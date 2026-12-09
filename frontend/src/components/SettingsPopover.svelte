<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import { isValidClientHost, type CastMode } from '../lib/protocol';

  export let open = false;
  export let running = false;
  export let mode: CastMode = 'hu';
  export let bridgeOnline = false;
  export let clientIp = '';
  export let probePort = 10930;
  export let maxStreamMb = 512;
  export let bridgeAddress = '127.0.0.1:8080';

  const dispatch = createEventDispatcher<{
    clientIpChange: { value: string };
    commitClientIp: { phoneHost: string };
    commitPort: { probePort: number };
    commitMaxMb: { maxStreamMb: number };
    commitBridge: { address: string };
    invalidIp: void;
    close: void;
  }>();

  let portDraft = String(probePort);
  let maxDraft = String(maxStreamMb);
  let bridgeDraft = bridgeAddress;
  let portFocused = false;
  let maxFocused = false;
  let bridgeFocused = false;
  let lastCommittedClient = clientIp;
  let skipNextBlur = false;
  let invalidIpFlash = false;

  $: if (!portFocused) portDraft = String(probePort);
  $: if (!maxFocused) maxDraft = String(maxStreamMb);
  $: if (!bridgeFocused) bridgeDraft = bridgeAddress;

  $: netLocked = running || mode === 'demo' || !bridgeOnline;

  function onClientInput(ev: Event): void {
    dispatch('clientIpChange', {
      value: (ev.currentTarget as HTMLInputElement).value,
    });
  }

  function commitClient(force = false): void {
    const trimmed = clientIp.trim();
    if (!force && trimmed === lastCommittedClient) {
      return;
    }
    if (!isValidClientHost(trimmed)) {
      invalidIpFlash = true;
      window.setTimeout(() => {
        invalidIpFlash = false;
      }, 650);
      dispatch('invalidIp');
      return;
    }
    lastCommittedClient = trimmed;
    dispatch('commitClientIp', { phoneHost: trimmed });
  }

  function clearClient(): void {
    lastCommittedClient = '';
    dispatch('clientIpChange', { value: '' });
    dispatch('commitClientIp', { phoneHost: '' });
  }

  function commitPort(): void {
    const parsed = Number.parseInt(portDraft, 10);
    if (!Number.isFinite(parsed) || parsed < 1 || parsed > 65535) {
      portDraft = String(probePort);
      return;
    }
    if (parsed !== probePort) {
      dispatch('commitPort', { probePort: parsed });
    }
  }

  function commitMax(): void {
    const parsed = Number.parseInt(maxDraft, 10);
    if (!Number.isFinite(parsed) || parsed < 0 || parsed > 100000) {
      maxDraft = String(maxStreamMb);
      return;
    }
    if (parsed !== maxStreamMb) {
      dispatch('commitMaxMb', { maxStreamMb: parsed });
    }
  }

  function commitBridge(force = false): void {
    const trimmed = bridgeDraft.trim();
    if (!force && trimmed === bridgeAddress) {
      return;
    }
    dispatch('commitBridge', { address: trimmed });
  }

  function handleBlur(commitFn: () => void): void {
    if (skipNextBlur) {
      skipNextBlur = false;
      return;
    }
    commitFn();
  }

  function handleKeyDown(ev: KeyboardEvent, commitFn: () => void): void {
    if (ev.key === 'Enter') {
      ev.preventDefault();
      skipNextBlur = true;
      commitFn();
      (ev.currentTarget as HTMLInputElement).blur();
    } else if (ev.key === 'Escape') {
      ev.preventDefault();
      skipNextBlur = true;
      dispatch('close');
    }
  }
</script>

{#if open}
  <div class="popover" role="dialog" aria-label="Settings">
    <div class="grid">
      <!-- Row 1: Client IP -->
      <label class="row-label" for="pop-client-ip">Client IP</label>
      <div class="input-wrap" class:invalid={invalidIpFlash}>
        <input
          id="pop-client-ip"
          class="field-input mono"
          type="text"
          inputmode="decimal"
          spellcheck="false"
          autocomplete="off"
          placeholder="Auto"
          value={clientIp}
          on:focus={() => (lastCommittedClient = clientIp.trim())}
          on:input={onClientInput}
          on:blur={() => handleBlur(() => commitClient(false))}
          on:keydown={(e) => handleKeyDown(e, () => commitClient(true))}
        />
        {#if clientIp.length > 0}
          <button
            type="button"
            class="inline-clear"
            aria-label="Clear"
            on:click={clearClient}
          >
            <svg viewBox="0 0 12 12" width="10" height="10" fill="none">
              <path
                d="M3 3L9 9M9 3L3 9"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
              />
            </svg>
          </button>
        {/if}
      </div>

      <!-- Row 2: Port -->
      <label class="row-label" for="pop-port">Port</label>
      <div class="input-wrap" class:disabled={netLocked}>
        <input
          id="pop-port"
          class="field-input mono"
          type="number"
          min="1"
          max="65535"
          inputmode="numeric"
          disabled={netLocked}
          bind:value={portDraft}
          on:focus={() => (portFocused = true)}
          on:blur={() => {
            portFocused = false;
            handleBlur(commitPort);
          }}
          on:keydown={(e) => handleKeyDown(e, commitPort)}
        />
      </div>

      <!-- Row 3: Max MB -->
      <label class="row-label" for="pop-max">Max</label>
      <div class="input-wrap" class:disabled={netLocked}>
        <input
          id="pop-max"
          class="field-input mono"
          type="number"
          min="0"
          max="100000"
          inputmode="numeric"
          disabled={netLocked}
          bind:value={maxDraft}
          on:focus={() => (maxFocused = true)}
          on:blur={() => {
            maxFocused = false;
            handleBlur(commitMax);
          }}
          on:keydown={(e) => handleKeyDown(e, commitMax)}
        />
        <span class="unit-suffix mono">MB</span>
      </div>

      <!-- Row 4: Bridge -->
      <label class="row-label" for="pop-bridge">Bridge</label>
      <div class="input-wrap">
        <input
          id="pop-bridge"
          class="field-input mono"
          type="text"
          spellcheck="false"
          autocomplete="off"
          placeholder="127.0.0.1:8080"
          bind:value={bridgeDraft}
          on:focus={() => (bridgeFocused = true)}
          on:blur={() => {
            bridgeFocused = false;
            handleBlur(() => commitBridge(false));
          }}
          on:keydown={(e) => handleKeyDown(e, () => commitBridge(true))}
        />
        <span class="bridge-dot" class:online={bridgeOnline} />
      </div>
    </div>
  </div>
{/if}

<style>
  .popover {
    position: absolute;
    bottom: 54px;
    right: 0;
    width: 264px;
    padding: 12px;
    border-radius: 14px;
    background: var(--hud-popover);
    backdrop-filter: blur(24px) saturate(160%);
    -webkit-backdrop-filter: blur(24px) saturate(160%);
    border: 1px solid var(--hairline-strong);
    box-shadow:
      0 24px 60px rgba(0, 0, 0, 0.85),
      inset 0 1px 0 var(--hairline-specular);
    animation: popover-in 160ms var(--ease-expo) forwards;
    transform-origin: bottom right;
    z-index: 35;
  }

  @keyframes popover-in {
    from {
      opacity: 0;
      transform: translate3d(0, 6px, 0) scale(0.97);
    }
    to {
      opacity: 1;
      transform: translate3d(0, 0, 0) scale(1);
    }
  }

  .grid {
    display: grid;
    grid-template-columns: 60px 1fr;
    gap: 8px 10px;
    align-items: center;
  }

  .row-label {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    white-space: nowrap;
  }

  .input-wrap {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 8px;
    border-radius: 8px;
    background: var(--hud-input);
    border: 1px solid var(--hairline);
    transition:
      border-color 150ms ease,
      opacity 150ms ease;
  }

  .input-wrap:focus-within {
    border-color: rgba(42, 232, 255, 0.48);
  }

  .input-wrap.invalid {
    border-color: var(--state-error);
  }

  .input-wrap.disabled {
    opacity: 0.45;
  }

  .field-input {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: 100%;
    border: none;
    background: transparent;
    color: var(--ink-primary);
    font-size: 12px;
    outline: none;
  }

  .field-input::placeholder {
    color: var(--ink-muted);
  }

  .inline-clear {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    background: rgba(255, 255, 255, 0.06);
    flex-shrink: 0;
  }

  .inline-clear:hover {
    color: var(--ink-primary);
    background: rgba(255, 255, 255, 0.14);
  }

  .unit-suffix {
    font-size: 10.5px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .bridge-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--state-idle);
    flex-shrink: 0;
  }

  .bridge-dot.online {
    background: var(--state-streaming);
  }
</style>
