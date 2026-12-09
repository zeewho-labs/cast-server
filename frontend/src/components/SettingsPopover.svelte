<script lang="ts">
  import { createEventDispatcher } from 'svelte';
  import {
    isValidClientHost,
    type CastMode,
    type NetIfaceInfo,
  } from '../lib/protocol';

  export let open = false;
  export let running = false;
  export let mode: CastMode = 'hu';
  export let bridgeOnline = false;
  export let clientIp = '';
  export let dialBind = '';
  export let interfaces: NetIfaceInfo[] = [];
  export let wifiSsid = '';
  export let wifiPassword = '';
  export let probePort = 10930;
  export let maxStreamMb = 512;
  export let bridgeAddress = '127.0.0.1:8080';
  export let downloadUrl = '';
  export let downloadFilename = '';

  const dispatch = createEventDispatcher<{
    clientIpChange: { value: string };
    commitClientIp: { phoneHost: string };
    commitDialBind: { dialBind: string };
    wifiSsidChange: { value: string };
    commitWifiSsid: { value: string };
    wifiPassChange: { value: string };
    commitWifiPass: { value: string };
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
  let showPass = false;
  let lastCommittedClient = clientIp;
  let lastCommittedSsid = wifiSsid;
  let lastCommittedPass = wifiPassword;
  let skipNextBlur = false;
  let invalidIpFlash = false;

  $: if (!portFocused) portDraft = String(probePort);
  $: if (!maxFocused) maxDraft = String(maxStreamMb);
  $: if (!bridgeFocused) bridgeDraft = bridgeAddress;

  $: netLocked = running || mode === 'demo' || !bridgeOnline;
  $: nicDisabled = !bridgeOnline || mode === 'demo';
  $: physicalIfaces = interfaces.filter((i) => !i.tunnel);
  $: tunnelIfaces = interfaces.filter((i) => i.tunnel);
  $: matchedIface = dialBind
    ? interfaces.find((i) => i.ip === dialBind || i.name === dialBind)
    : undefined;
  $: selectedNicValue = matchedIface ? matchedIface.ip : dialBind;
  $: hasCustomNicOption = Boolean(dialBind) && !matchedIface;

  function onNicChange(ev: Event): void {
    const val = (ev.currentTarget as HTMLSelectElement).value;
    dispatch('commitDialBind', { dialBind: val });
  }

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

  function onSsidInput(ev: Event): void {
    dispatch('wifiSsidChange', {
      value: (ev.currentTarget as HTMLInputElement).value,
    });
  }

  function commitSsid(force = false): void {
    const trimmed = wifiSsid.trim();
    if (!force && trimmed === lastCommittedSsid) {
      return;
    }
    lastCommittedSsid = trimmed;
    dispatch('commitWifiSsid', { value: trimmed });
  }

  function clearSsid(): void {
    lastCommittedSsid = '';
    dispatch('wifiSsidChange', { value: '' });
    dispatch('commitWifiSsid', { value: '' });
  }

  function onPassInput(ev: Event): void {
    dispatch('wifiPassChange', {
      value: (ev.currentTarget as HTMLInputElement).value,
    });
  }

  function commitPass(force = false): void {
    if (!force && wifiPassword === lastCommittedPass) {
      return;
    }
    lastCommittedPass = wifiPassword;
    dispatch('commitWifiPass', { value: wifiPassword });
  }

  function clearPass(): void {
    lastCommittedPass = '';
    dispatch('wifiPassChange', { value: '' });
    dispatch('commitWifiPass', { value: '' });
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
            class="inline-icon"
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

      <!-- Row 2: NIC (always enabled when bridge online & not demo) -->
      <label class="row-label" for="pop-nic">NIC</label>
      <div class="input-wrap select-wrap" class:disabled={nicDisabled}>
        <select
          id="pop-nic"
          class="field-select mono"
          disabled={nicDisabled}
          value={selectedNicValue}
          on:change={onNicChange}
        >
          <option value="">Auto</option>
          {#if hasCustomNicOption}
            <option value={dialBind}>{dialBind}</option>
          {/if}
          {#each physicalIfaces as iface (iface.ip + ':' + iface.name)}
            <option value={iface.ip}>{iface.name} · {iface.ip}</option>
          {/each}
          {#each tunnelIfaces as iface (iface.ip + ':' + iface.name)}
            <option value={iface.ip}>{iface.name} · {iface.ip} (TUN)</option>
          {/each}
        </select>
        <span class="select-chevron" aria-hidden="true">
          <svg viewBox="0 0 10 10" width="10" height="10" fill="none">
            <path
              d="M2.2 3.8L5 6.6L7.8 3.8"
              stroke="currentColor"
              stroke-width="1.35"
              stroke-linecap="round"
              stroke-linejoin="round"
            />
          </svg>
        </span>
      </div>

      <!-- Row 3: SSID (always enabled) -->
      <label class="row-label" for="pop-wifi-ssid">SSID</label>
      <div class="input-wrap">
        <input
          id="pop-wifi-ssid"
          class="field-input mono"
          type="text"
          spellcheck="false"
          autocomplete="off"
          placeholder="SSID"
          value={wifiSsid}
          on:focus={() => (lastCommittedSsid = wifiSsid.trim())}
          on:input={onSsidInput}
          on:blur={() => handleBlur(() => commitSsid(false))}
          on:keydown={(e) => handleKeyDown(e, () => commitSsid(true))}
        />
        {#if wifiSsid.length > 0}
          <button
            type="button"
            class="inline-icon"
            aria-label="Clear"
            on:click={clearSsid}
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

      <!-- Row 3: Pass (always enabled, memory-only) -->
      <label class="row-label" for="pop-wifi-pass">Pass</label>
      <div class="input-wrap">
        <input
          id="pop-wifi-pass"
          class="field-input mono"
          type={showPass ? 'text' : 'password'}
          spellcheck="false"
          autocomplete="off"
          placeholder="Optional"
          value={wifiPassword}
          on:focus={() => (lastCommittedPass = wifiPassword)}
          on:input={onPassInput}
          on:blur={() => handleBlur(() => commitPass(false))}
          on:keydown={(e) => handleKeyDown(e, () => commitPass(true))}
        />
        {#if wifiPassword.length > 0}
          <button
            type="button"
            class="inline-icon"
            aria-label="Clear"
            on:click={clearPass}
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
        <button
          type="button"
          class="inline-eye"
          class:active={showPass}
          aria-label="Toggle password"
          aria-pressed={showPass}
          on:click={() => (showPass = !showPass)}
        >
          <svg viewBox="0 0 14 14" width="12" height="12" fill="none">
            <path
              d="M1.4 7C2.6 4.7 4.6 3.5 7 3.5C9.4 3.5 11.4 4.7 12.6 7C11.4 9.3 9.4 10.5 7 10.5C4.6 10.5 2.6 9.3 1.4 7Z"
              stroke="currentColor"
              stroke-width="1.25"
            />
            <circle cx="7" cy="7" r="1.6" stroke="currentColor" stroke-width="1.25" />
            {#if !showPass}
              <path
                d="M2.4 11.6L11.6 2.4"
                stroke="currentColor"
                stroke-width="1.25"
                stroke-linecap="round"
              />
            {/if}
          </svg>
        </button>
      </div>

      <!-- Row 4: Port -->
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

      <!-- Row 5: Max MB -->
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

      <!-- Row 6: Bridge -->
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
        {#if !bridgeOnline && downloadUrl}
          <a
            class="inline-dl"
            href={downloadUrl}
            target="_blank"
            rel="noopener noreferrer"
            download={downloadFilename}
            aria-label="Download"
          >
            <svg viewBox="0 0 12 12" width="12" height="12" fill="none" aria-hidden="true">
              <path
                d="M6 1.8V7.8M6 7.8L3.4 5.2M6 7.8L8.6 5.2M2.2 9.8H9.8"
                stroke="currentColor"
                stroke-width="1.35"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </a>
        {/if}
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
    width: 280px;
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
    gap: 5px;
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

  .select-wrap {
    position: relative;
    padding-right: 22px;
  }

  .field-select {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: 100%;
    border: none;
    background: transparent;
    color: var(--ink-primary);
    font-size: 11.5px;
    outline: none;
    appearance: none;
    -webkit-appearance: none;
    cursor: pointer;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .field-select:disabled {
    cursor: default;
  }

  .field-select option {
    background: #0d1118;
    color: #f2f5fa;
  }

  .select-chevron {
    position: absolute;
    right: 7px;
    top: 50%;
    transform: translateY(-50%);
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    pointer-events: none;
  }

  .inline-icon {
    width: 16px;
    height: 16px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    background: rgba(255, 255, 255, 0.06);
    flex-shrink: 0;
  }

  .inline-icon:hover {
    color: var(--ink-primary);
    background: rgba(255, 255, 255, 0.14);
  }

  .inline-eye {
    width: 18px;
    height: 18px;
    border-radius: 5px;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition: color 140ms ease;
  }

  .inline-eye:hover,
  .inline-eye.active {
    color: var(--accent-cyan);
  }

  .inline-dl {
    width: 18px;
    height: 18px;
    border-radius: 5px;
    display: grid;
    place-items: center;
    color: var(--accent-cyan);
    text-decoration: none;
    flex-shrink: 0;
    transition:
      background 140ms ease,
      transform 120ms ease;
  }

  .inline-dl:hover {
    background: var(--accent-cyan-soft);
  }

  .inline-dl:active {
    transform: scale(0.95);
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
