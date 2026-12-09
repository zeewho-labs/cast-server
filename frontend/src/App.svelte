<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import CastStage from './components/CastStage.svelte';
  import HudCapsule from './components/HudCapsule.svelte';
  import Icon from './components/Icon.svelte';
  import LogDrawer from './components/LogDrawer.svelte';
  import SettingsPopover from './components/SettingsPopover.svelte';
  import {
    detectDefaultPlatform,
    getBridgeTarget,
    refineMacPlatform,
    type PlatformId,
  } from './lib/bridgeInstall';
  import { CastClient, isStaticHostingOrigin } from './lib/castClient';
  import {
    buildOfficialQRPayload,
    isValidClientHost,
    type CastMode,
    type CastStatus,
    type LogEntry,
    type NetIfaceInfo,
    type ServerStateMsg,
  } from './lib/protocol';
  import {
    loadUserPrefs,
    patchUserPrefs,
    type LogFilter,
    type UserPrefs,
  } from './lib/userPrefs';

  let rootEl: HTMLDivElement | null = null;
  let client: CastClient | null = null;

  let savedPrefs: UserPrefs = loadUserPrefs();

  let mode: CastMode =
    savedPrefs.mode ?? (isStaticHostingOrigin() ? 'demo' : 'hu');
  let userSelectedMode = savedPrefs.mode !== undefined;
  let platformId: PlatformId = savedPrefs.platformId ?? detectDefaultPlatform();
  let userPickedPlatform = savedPrefs.platformId !== undefined;
  let bridgeOnline = false;
  let serverRunning = false;
  let serverMode: 'hu' | 'loopback' = 'hu';
  let demoRunning = false;

  let status: CastStatus = 'idle';
  let recording = false;
  let hasFrame = false;
  let aspectW = 1024;
  let aspectH = 600;
  let auraRgb: string | null = null;

  let serviceName = 'EasyConn';
  let mdnsActive = false;
  let endpoint = '';
  let probePort = savedPrefs.probePort ?? 10930;
  let probeShifted = false;
  let maxStreamMb = savedPrefs.maxStreamMb ?? 512;
  let clientIp = savedPrefs.clientIp ?? '';
  let dialBind = savedPrefs.dialBind ?? '';
  let interfaces: NetIfaceInfo[] = [];
  let bridgeAddress = '127.0.0.1:8080';

  // Bridge Log Drawer state (closed by default, capped at 300 entries)
  let logOpen = false;
  let logFilter: LogFilter = savedPrefs.logFilter ?? 'all';
  let logEntries: LogEntry[] = [];
  let logUnreadLevel: 'none' | 'warn' | 'error' = 'none';

  // Official ZEEHO SSID Link QR state (persisted locally across reloads)
  let wifiSsid = savedPrefs.wifiSsid ?? '';
  let wifiPassword = savedPrefs.wifiPassword ?? '';
  let qrMac = '02:00:00:00:00:01';
  let serverWifiSsid = '';
  let serverQrPayload = '';
  let localPassEdited = wifiPassword.length > 0;
  let syncedPrefsForConnection = false;
  let lastServerPhoneHost: string | null = null;
  let ssidSyncTimer: number | null = null;

  function updatePrefs(patch: Partial<UserPrefs>): void {
    savedPrefs = patchUserPrefs(patch);
  }

  // Throttled formatted telemetry strings (updated <=5Hz only when changed)
  let fpsText = '--';
  let rateVal = '--';
  let rateUnit = 'Mbps';
  let latencyText = '--';
  let latencySeverity: 'normal' | 'warn' | 'bad' = 'normal';

  let errorMessage = '';
  let errorRetryable = false;
  let errorSource: 'none' | 'bridge' | 'server' | 'client' = 'none';
  let settingsOpen = false;
  let fullscreen = false;
  let hudHidden = false;
  let idleTimer: number | null = null;

  $: running = mode === 'demo' ? demoRunning : bridgeOnline && serverRunning;
  $: bridgeTarget = getBridgeTarget(platformId);
  $: trimmedSsid = wifiSsid.trim();
  $: qrPayload =
    trimmedSsid.length === 0
      ? ''
      : serverQrPayload &&
          trimmedSsid === serverWifiSsid.trim() &&
          !localPassEdited
        ? serverQrPayload
        : buildOfficialQRPayload(trimmedSsid, wifiPassword, 'wpa2-psk', qrMac);
  $: qrReady = qrPayload.length > 0;
  $: if (client) {
    client.setQrTelemetry(qrReady, trimmedSsid);
  }

  function showError(
    message: string,
    retryable = false,
    source: 'bridge' | 'server' | 'client' = 'client'
  ): void {
    const clean = message.replace(/\s+/g, ' ').trim();
    if (!clean) return;
    errorMessage = clean;
    errorRetryable = retryable;
    errorSource = source;
  }

  function clearError(): void {
    errorMessage = '';
    errorRetryable = false;
    errorSource = 'none';
  }

  function applyServerState(state: ServerStateMsg): void {
    serverRunning = state.running;
    serverMode = state.mode === 'loopback' ? 'loopback' : 'hu';
    recording = Boolean(state.recording);
    serviceName = state.serviceName || 'EasyConn';
    mdnsActive = Boolean(state.mdnsActive);
    endpoint = state.endpoint || '';
    probeShifted = Boolean(state.probeShifted);

    if (state.qrMac) {
      qrMac = state.qrMac;
    }
    if (Array.isArray(state.interfaces)) {
      interfaces = state.interfaces;
    }
    serverWifiSsid = state.wifiSsid || '';
    serverQrPayload = state.qrPayload || '';

    const serverDialBind =
      typeof state.dialBind === 'string'
        ? state.dialBind
        : typeof state.config?.dialBind === 'string'
          ? state.config.dialBind
          : '';

    let pendingPatch: {
      probePort?: number;
      dialBind?: string;
      maxStreamMb?: number;
      wifiSsid?: string;
      wifiPassword?: string;
    } | null = null;

    if (!syncedPrefsForConnection && bridgeOnline) {
      syncedPrefsForConnection = true;
      const patch: {
        probePort?: number;
        dialBind?: string;
        maxStreamMb?: number;
        wifiSsid?: string;
        wifiPassword?: string;
      } = {};

      const savedSsid = savedPrefs.wifiSsid?.trim() ?? '';
      if (savedSsid && savedSsid !== serverWifiSsid.trim()) {
        patch.wifiSsid = savedSsid;
      }
      if (savedPrefs.wifiPassword) {
        patch.wifiPassword = savedPrefs.wifiPassword;
      }
      if (
        savedPrefs.maxStreamMb !== undefined &&
        state.config?.maxStreamMb !== savedPrefs.maxStreamMb
      ) {
        patch.maxStreamMb = savedPrefs.maxStreamMb;
      }
      if (state.status !== 'streaming') {
        const serverCfgPort = state.config?.probePort ?? state.probePort;
        if (
          savedPrefs.probePort !== undefined &&
          serverCfgPort !== savedPrefs.probePort
        ) {
          patch.probePort = savedPrefs.probePort;
        }
        if (
          savedPrefs.dialBind &&
          savedPrefs.dialBind !== serverDialBind &&
          Array.isArray(state.interfaces) &&
          state.interfaces.some(
            (i) => i.ip === savedPrefs.dialBind || i.name === savedPrefs.dialBind
          )
        ) {
          patch.dialBind = savedPrefs.dialBind;
        }
      }

      if (Object.keys(patch).length > 0) {
        pendingPatch = patch;
        client?.patchConfig(patch);
      }
      if (
        state.status !== 'streaming' &&
        (savedPrefs.mode === 'hu' || savedPrefs.mode === 'loopback') &&
        state.mode !== savedPrefs.mode
      ) {
        client?.setBridgeMode(savedPrefs.mode);
      }
    }

    if (pendingPatch?.probePort === undefined) {
      probePort = state.probePort || state.config?.probePort || 10930;
    }
    if (pendingPatch?.dialBind === undefined) {
      if (serverDialBind || !savedPrefs.dialBind) {
        dialBind = serverDialBind;
      }
    }

    const activeEl = document.activeElement;
    if (state.config) {
      if (
        pendingPatch?.maxStreamMb === undefined &&
        state.config.maxStreamMb !== undefined
      ) {
        maxStreamMb = state.config.maxStreamMb;
      }
      if (state.mode === 'hu' && typeof state.config.phoneHost === 'string') {
        const serverPhone = state.config.phoneHost;
        const editingClientIp =
          activeEl?.id === 'standby-client-ip' || activeEl?.id === 'pop-client-ip';
        if (!editingClientIp) {
          if (lastServerPhoneHost === null) {
            if (!savedPrefs.clientIp && serverPhone) {
              clientIp = serverPhone;
            }
          } else if (serverPhone !== lastServerPhoneHost) {
            clientIp = serverPhone;
            updatePrefs({ clientIp: serverPhone || undefined });
          }
        }
        lastServerPhoneHost = serverPhone;
      }
    }

    const editingSsid =
      activeEl?.id === 'standby-wifi-ssid' || activeEl?.id === 'pop-wifi-ssid';
    if (!editingSsid && pendingPatch?.wifiSsid === undefined) {
      if (state.wifiSsidSource === 'manual' && state.wifiSsid) {
        wifiSsid = state.wifiSsid;
        if (!wifiPassword) {
          localPassEdited = false;
        }
      } else if (
        state.wifiSsidSource === 'auto' &&
        state.wifiSsid &&
        !savedPrefs.wifiSsid
      ) {
        wifiSsid = state.wifiSsid;
        if (!wifiPassword) {
          localPassEdited = false;
        }
      }
    }

    if (!userSelectedMode && !demoRunning) {
      mode = serverMode;
      client?.setActiveMode(serverMode);
    }

    if (mode !== 'demo') {
      status = hasFrame && state.running ? 'streaming' : state.status;
      if (state.captureW > 0 && state.captureH > 0 && !hasFrame) {
        aspectW = state.captureW;
        aspectH = state.captureH;
      }
    }

    if (state.error) {
      showError(state.error, false, 'server');
    } else if (
      errorSource === 'server' ||
      (state.status === 'streaming' && !errorRetryable && errorSource === 'bridge')
    ) {
      clearError();
    }
  }

  function handleClientIpChange(val: string): void {
    clientIp = val;
    updatePrefs({ clientIp: val.trim() ? val : undefined });
  }

  function handleWifiSsidInput(val: string): void {
    wifiSsid = val;
    updatePrefs({ wifiSsid: val.trim() ? val : undefined });
    if (ssidSyncTimer !== null) {
      window.clearTimeout(ssidSyncTimer);
      ssidSyncTimer = null;
    }
    if (bridgeOnline) {
      const next = val.trim();
      ssidSyncTimer = window.setTimeout(() => {
        ssidSyncTimer = null;
        if (bridgeOnline && next !== serverWifiSsid.trim()) {
          client?.patchConfig({ wifiSsid: next });
        }
      }, 400);
    }
  }

  function handleCommitWifiSsid(val: string): void {
    const clean = val.trim();
    wifiSsid = clean;
    updatePrefs({ wifiSsid: clean || undefined });
    if (ssidSyncTimer !== null) {
      window.clearTimeout(ssidSyncTimer);
      ssidSyncTimer = null;
    }
    if (bridgeOnline && clean !== serverWifiSsid.trim()) {
      client?.patchConfig({ wifiSsid: clean });
    }
  }

  function handleWifiPassInput(val: string): void {
    wifiPassword = val;
    localPassEdited = true;
    updatePrefs({ wifiPassword: val || undefined });
  }

  function handleCommitWifiPass(val: string): void {
    wifiPassword = val;
    localPassEdited = true;
    updatePrefs({ wifiPassword: val || undefined });
    if (bridgeOnline) {
      client?.patchConfig({ wifiPassword: val });
    }
  }

  function initClient(): CastClient {
    const c = new CastClient({
      onBridgeStatus({ online, silent }) {
        bridgeOnline = online;
        syncedPrefsForConnection = false;
        lastServerPhoneHost = null;
        if (online) {
          if (errorRetryable || errorMessage === 'Bridge offline') {
            clearError();
          }
          if (!userSelectedMode && !demoRunning) {
            mode = 'hu';
            c.setActiveMode('hu');
          }
        } else {
          serverRunning = false;
          mdnsActive = false;
          if (silent) {
            if (!userSelectedMode && isStaticHostingOrigin()) {
              mode = 'demo';
              c.setActiveMode('demo', false);
            }
          } else if (mode !== 'demo') {
            showError('Bridge offline', true, 'bridge');
          }
        }
      },
      onState(state) {
        applyServerState(state);
      },
      onLogs({ entries, append }) {
        if (!append) {
          logEntries = entries.slice(-300);
          if (entries.length === 0) {
            logUnreadLevel = 'none';
          }
          return;
        }
        if (entries.length === 0) return;
        const combined = logEntries.concat(entries);
        logEntries = combined.length > 300 ? combined.slice(-300) : combined;
        if (!logOpen) {
          for (const e of entries) {
            if (e.level === 'error') {
              logUnreadLevel = 'error';
              break;
            }
            if (e.level === 'warn' && logUnreadLevel !== 'error') {
              logUnreadLevel = 'warn';
            }
          }
        }
      },
      onTelemetry({ telemetry, hasFrame: nextHasFrame, auraRgb: nextAura, serverMetrics }) {
        if (hasFrame !== nextHasFrame) hasFrame = nextHasFrame;
        if (auraRgb !== nextAura) auraRgb = nextAura;

        if (telemetry.status !== status) {
          status = telemetry.status;
        }
        if (
          telemetry.status === 'streaming' &&
          nextHasFrame &&
          (errorSource === 'server' || errorSource === 'bridge')
        ) {
          clearError();
        }
        if (telemetry.width > 0 && telemetry.height > 0) {
          if (aspectW !== telemetry.width) aspectW = telemetry.width;
          if (aspectH !== telemetry.height) aspectH = telemetry.height;
        }
        if (serverMetrics && mode !== 'demo') {
          if (recording !== serverMetrics.recording) recording = serverMetrics.recording;
          if (mdnsActive !== serverMetrics.mdnsActive) mdnsActive = serverMetrics.mdnsActive;
          if (probeShifted !== serverMetrics.probeShifted) {
            probeShifted = serverMetrics.probeShifted;
          }
          if (serverRunning !== serverMetrics.running) serverRunning = serverMetrics.running;
        }

        const isActive = telemetry.status === 'streaming' || nextHasFrame;
        const nextFps = isActive && telemetry.fps > 0 ? String(Math.round(telemetry.fps)) : '--';
        if (fpsText !== nextFps) fpsText = nextFps;

        if (isActive && telemetry.bitrateMbps > 0) {
          if (telemetry.bitrateMbps >= 1) {
            const v = telemetry.bitrateMbps.toFixed(1);
            if (rateVal !== v) rateVal = v;
            if (rateUnit !== 'Mbps') rateUnit = 'Mbps';
          } else {
            const v = String(Math.round(telemetry.bitrateMbps * 1000));
            if (rateVal !== v) rateVal = v;
            if (rateUnit !== 'kbps') rateUnit = 'kbps';
          }
        } else {
          if (rateVal !== '--') rateVal = '--';
          if (rateUnit !== 'Mbps') rateUnit = 'Mbps';
        }

        if (isActive && telemetry.latencyMs >= 0) {
          const ms = Math.round(telemetry.latencyMs);
          const nextLat = String(ms);
          if (latencyText !== nextLat) latencyText = nextLat;
          const nextSev: 'normal' | 'warn' | 'bad' =
            ms > 200 ? 'bad' : ms > 80 ? 'warn' : 'normal';
          if (latencySeverity !== nextSev) latencySeverity = nextSev;
        } else {
          if (latencyText !== '--') latencyText = '--';
          if (latencySeverity !== 'normal') latencySeverity = 'normal';
        }
      },
      onError({ message, retryable }) {
        const isCapability =
          message === 'WebCodecs unavailable' ||
          message === 'OffscreenCanvas unavailable';
        showError(
          message,
          retryable,
          retryable ? 'bridge' : isCapability ? 'client' : 'server'
        );
      },
    });
    bridgeAddress = c.getBridgeDisplay();
    c.setQrTelemetry(qrReady, trimmedSsid);
    return c;
  }

  function handleCanvasReady(canvas: HTMLCanvasElement): void {
    if (!client) {
      client = initClient();
    }
    client.mount(canvas, mode);
  }

  function handleSelectMode(ev: CustomEvent<{ mode: CastMode }>): void {
    const next = ev.detail.mode;
    if (next === mode) return;
    userSelectedMode = true;
    updatePrefs({ mode: next });

    if (demoRunning && next !== 'demo') {
      demoRunning = false;
      hasFrame = false;
      client?.stopDemo();
    }

    mode = next;
    client?.setActiveMode(next);

    if (next === 'demo') {
      if (errorRetryable || errorMessage === 'Bridge offline') {
        clearError();
      }
      status = demoRunning ? (hasFrame ? 'streaming' : 'connecting') : 'idle';
    } else if (bridgeOnline) {
      client?.setBridgeMode(next);
    }
  }

  function handleToggleRun(): void {
    if (mode === 'demo') {
      if (demoRunning) {
        demoRunning = false;
        hasFrame = false;
        status = 'idle';
        client?.stopDemo();
      } else {
        clearError();
        demoRunning = true;
        client?.startDemo();
      }
      return;
    }

    if (!bridgeOnline) {
      showError('Bridge offline', true, 'bridge');
      client?.retryBridge();
      return;
    }

    if (serverRunning) {
      client?.stop();
    } else {
      clearError();
      if (mode === 'hu') {
        const trimmedIp = clientIp.trim();
        if (trimmedIp) {
          if (!isValidClientHost(trimmedIp)) {
            showError('Invalid IP', false, 'client');
            return;
          }
          if (trimmedIp !== (lastServerPhoneHost ?? '')) {
            client?.connectPhoneHost(trimmedIp);
            return;
          }
        }
      }
      if (serverMode !== mode) {
        client?.setBridgeMode(mode);
      }
      client?.start();
    }
  }

  function handleStartExplicit(): void {
    if (running) return;
    handleToggleRun();
  }

  function handleConnectPhone(phoneHost: string): void {
    const clean = phoneHost.trim();
    clientIp = clean;
    updatePrefs({ clientIp: clean || undefined });
    if (!bridgeOnline) {
      showError('Bridge offline', true, 'bridge');
      client?.retryBridge();
      return;
    }
    clearError();
    userSelectedMode = true;
    updatePrefs({ mode: 'hu' });
    if (demoRunning) {
      demoRunning = false;
      client?.stopDemo();
    }
    if (mode !== 'hu') {
      mode = 'hu';
      client?.setActiveMode('hu');
    }
    client?.connectPhoneHost(clean);
  }

  function handleToggleRec(): void {
    if (mode === 'demo' || !bridgeOnline) return;
    client?.setRecording(!recording);
  }

  async function handleToggleFullscreen(): Promise<void> {
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      } else if (rootEl) {
        await rootEl.requestFullscreen();
      }
    } catch {
      // ignore fullscreen permission rejection
    }
  }

  function handleDropFile(ev: CustomEvent<{ file: File }>): void {
    const file = ev.detail.file;
    if (!file) return;
    file.arrayBuffer().then((buf) => {
      clearError();
      userSelectedMode = true;
      mode = 'demo';
      demoRunning = true;
      client?.setActiveMode('demo');
      client?.loadCustomH264(buf);
    });
  }

  function resetIdleTimer(): void {
    hudHidden = false;
    if (idleTimer !== null) {
      window.clearTimeout(idleTimer);
      idleTimer = null;
    }
    if (fullscreen) {
      idleTimer = window.setTimeout(() => {
        hudHidden = true;
        idleTimer = null;
      }, 2200);
    }
  }

  function onFullscreenChange(): void {
    fullscreen = Boolean(document.fullscreenElement);
    resetIdleTimer();
  }

  function onWindowPointerDown(ev: PointerEvent): void {
    if (!settingsOpen) return;
    const target = ev.target as HTMLElement | null;
    if (target && !target.closest('.hud-dock')) {
      settingsOpen = false;
    }
  }

  function toggleSettings(): void {
    settingsOpen = !settingsOpen;
    if (settingsOpen) {
      logOpen = false;
    }
  }

  function toggleLog(): void {
    logOpen = !logOpen;
    if (logOpen) {
      settingsOpen = false;
      logUnreadLevel = 'none';
    }
  }

  function handleClearLogs(): void {
    logEntries = [];
    logUnreadLevel = 'none';
    if (bridgeOnline) {
      client?.clearLogs();
    }
  }

  function onWindowKeyDown(ev: KeyboardEvent): void {
    const target = ev.target as HTMLElement | null;
    const isInput =
      target?.tagName === 'INPUT' ||
      target?.tagName === 'TEXTAREA' ||
      target?.tagName === 'SELECT' ||
      target?.isContentEditable;

    if (ev.key === 'Escape') {
      if (settingsOpen) {
        settingsOpen = false;
      } else if (logOpen) {
        logOpen = false;
      }
      return;
    }
    if (isInput || ev.metaKey || ev.ctrlKey || ev.altKey) return;

    if (ev.code === 'Space') {
      ev.preventDefault();
      handleToggleRun();
    } else if (ev.key === 'r' || ev.key === 'R') {
      ev.preventDefault();
      handleToggleRec();
    } else if (ev.key === 'f' || ev.key === 'F') {
      ev.preventDefault();
      void handleToggleFullscreen();
    } else if (ev.key === 'l' || ev.key === 'L') {
      if (!(mode === 'demo' && !bridgeOnline && logEntries.length === 0)) {
        ev.preventDefault();
        toggleLog();
      }
    }
  }

  onMount(() => {
    refineMacPlatform(platformId, (refined) => {
      if (!userPickedPlatform) {
        platformId = refined;
      }
    });
    document.addEventListener('fullscreenchange', onFullscreenChange);
    window.addEventListener('pointermove', resetIdleTimer, { passive: true });
    window.addEventListener('pointerdown', onWindowPointerDown);
    window.addEventListener('keydown', onWindowKeyDown);
  });

  onDestroy(() => {
    document.removeEventListener('fullscreenchange', onFullscreenChange);
    window.removeEventListener('pointermove', resetIdleTimer);
    window.removeEventListener('pointerdown', onWindowPointerDown);
    window.removeEventListener('keydown', onWindowKeyDown);
    if (idleTimer !== null) window.clearTimeout(idleTimer);
    if (ssidSyncTimer !== null) window.clearTimeout(ssidSyncTimer);
    client?.dispose();
    client = null;
  });
</script>

<div class="app-root" bind:this={rootEl}>
  {#if errorMessage}
    <div class="error-pill" role="alert">
      <span class="error-dot" />
      <span class="error-text">{errorMessage}</span>
      {#if errorRetryable}
        <button
          type="button"
          class="retry-btn"
          on:click={() => {
            clearError();
            client?.retryBridge();
          }}
        >
          Retry
        </button>
        {#if !bridgeOnline}
          <a
            class="dl-pill-btn"
            href={bridgeTarget.downloadUrl}
            target="_blank"
            rel="noopener noreferrer"
            download={bridgeTarget.filename}
          >
            Download
          </a>
        {/if}
      {/if}
      <button
        type="button"
        class="dismiss-btn"
        aria-label="Dismiss"
        on:click={clearError}
      >
        <Icon name="close" size={11} strokeWidth={2.2} />
      </button>
    </div>
  {/if}

  <CastStage
    {status}
    {mode}
    {running}
    {bridgeOnline}
    {platformId}
    {hasFrame}
    {aspectW}
    {aspectH}
    {auraRgb}
    {fullscreen}
    {serviceName}
    {mdnsActive}
    {endpoint}
    {probePort}
    {probeShifted}
    {clientIp}
    {dialBind}
    {interfaces}
    {wifiSsid}
    {qrPayload}
    onCanvasReady={handleCanvasReady}
    on:touch={(e) =>
      client?.sendTouch(e.detail.action, e.detail.nx, e.detail.ny, e.detail.slot)}
    on:clientIpChange={(e) => handleClientIpChange(e.detail.value)}
    on:wifiSsidChange={(e) => handleWifiSsidInput(e.detail.value)}
    on:commitWifiSsid={(e) => handleCommitWifiSsid(e.detail.value)}
    on:selectPlatform={(e) => {
      userPickedPlatform = true;
      platformId = e.detail.id;
      updatePrefs({ platformId: e.detail.id });
    }}
    on:retryBridge={() => {
      clearError();
      client?.retryBridge();
    }}
    on:connect={(e) => handleConnectPhone(e.detail.phoneHost)}
    on:start={handleStartExplicit}
    on:invalidIp={() => showError('Invalid IP', false, 'client')}
    on:dropFile={handleDropFile}
  />

  <LogDrawer
    open={logOpen}
    entries={logEntries}
    filter={logFilter}
    on:filterChange={(e) => {
      logFilter = e.detail.filter;
      updatePrefs({ logFilter: e.detail.filter });
    }}
    on:clear={handleClearLogs}
    on:close={() => (logOpen = false)}
  />

  <HudCapsule
    {status}
    {mode}
    {running}
    {recording}
    {bridgeOnline}
    {serviceName}
    {endpoint}
    {probePort}
    {probeShifted}
    width={aspectW}
    height={aspectH}
    {fpsText}
    {rateVal}
    {rateUnit}
    {latencyText}
    {latencySeverity}
    {fullscreen}
    {hudHidden}
    {settingsOpen}
    {logOpen}
    {logUnreadLevel}
    logCount={logEntries.length}
    on:selectMode={handleSelectMode}
    on:toggleRun={handleToggleRun}
    on:toggleRec={handleToggleRec}
    on:toggleFullscreen={() => void handleToggleFullscreen()}
    on:toggleLog={toggleLog}
    on:toggleSettings={toggleSettings}
  >
    <SettingsPopover
      slot="popover"
      open={settingsOpen}
      {running}
      {mode}
      {bridgeOnline}
      {clientIp}
      {dialBind}
      {interfaces}
      {wifiSsid}
      {wifiPassword}
      {probePort}
      {maxStreamMb}
      {bridgeAddress}
      downloadUrl={bridgeTarget.downloadUrl}
      downloadFilename={bridgeTarget.filename}
      on:clientIpChange={(e) => handleClientIpChange(e.detail.value)}
      on:commitClientIp={(e) => handleConnectPhone(e.detail.phoneHost)}
      on:commitDialBind={(e) => {
        dialBind = e.detail.dialBind;
        updatePrefs({ dialBind: e.detail.dialBind || undefined });
        if (bridgeOnline) {
          client?.patchConfig({ dialBind: e.detail.dialBind });
        }
      }}
      on:wifiSsidChange={(e) => handleWifiSsidInput(e.detail.value)}
      on:commitWifiSsid={(e) => handleCommitWifiSsid(e.detail.value)}
      on:wifiPassChange={(e) => handleWifiPassInput(e.detail.value)}
      on:commitWifiPass={(e) => handleCommitWifiPass(e.detail.value)}
      on:portDraftChange={(e) => {
        probePort = e.detail.probePort;
        updatePrefs({ probePort: e.detail.probePort });
      }}
      on:commitPort={(e) => {
        probePort = e.detail.probePort;
        updatePrefs({ probePort: e.detail.probePort });
        if (bridgeOnline) {
          client?.patchConfig({ probePort: e.detail.probePort });
        }
      }}
      on:maxDraftChange={(e) => {
        maxStreamMb = e.detail.maxStreamMb;
        updatePrefs({ maxStreamMb: e.detail.maxStreamMb });
      }}
      on:commitMaxMb={(e) => {
        maxStreamMb = e.detail.maxStreamMb;
        updatePrefs({ maxStreamMb: e.detail.maxStreamMb });
        if (bridgeOnline) {
          client?.patchConfig({ maxStreamMb: e.detail.maxStreamMb });
        }
      }}
      on:commitBridge={(e) => {
        if (client) {
          bridgeAddress = client.setBridgeAddress(e.detail.address);
        }
      }}
      on:invalidIp={() => showError('Invalid IP', false, 'client')}
      on:close={() => (settingsOpen = false)}
    />
  </HudCapsule>
</div>

<style>
  .app-root {
    position: relative;
    width: 100vw;
    height: 100vh;
    overflow: hidden;
    background: var(--stage-void);
  }

  .error-pill {
    position: fixed;
    top: 16px;
    left: 50%;
    transform: translate3d(-50%, 0, 0);
    z-index: 40;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    max-width: min(560px, calc(100vw - 32px));
    padding: 0 10px 0 12px;
    border-radius: 9999px;
    background: rgba(38, 10, 16, 0.86);
    backdrop-filter: blur(18px);
    -webkit-backdrop-filter: blur(18px);
    border: 1px solid rgba(255, 71, 102, 0.42);
    color: #ff8fa3;
    font-size: 11.5px;
    box-shadow: 0 14px 32px rgba(0, 0, 0, 0.65);
  }

  .error-dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--state-error);
    flex-shrink: 0;
  }

  .error-text {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .retry-btn {
    height: 22px;
    padding: 0 9px;
    border-radius: 9999px;
    font-size: 11px;
    font-weight: 600;
    color: #190408;
    background: #ff6b84;
    flex-shrink: 0;
    transition: filter 140ms ease;
  }

  .retry-btn:hover {
    filter: brightness(1.08);
  }

  .dl-pill-btn {
    height: 22px;
    padding: 0 9px;
    border-radius: 9999px;
    display: inline-flex;
    align-items: center;
    font-size: 11px;
    font-weight: 600;
    text-decoration: none;
    background: rgba(42, 232, 255, 0.16);
    color: var(--accent-cyan);
    border: 1px solid rgba(42, 232, 255, 0.36);
    flex-shrink: 0;
    transition:
      background 140ms ease,
      border-color 140ms ease;
  }

  .dl-pill-btn:hover {
    background: rgba(42, 232, 255, 0.26);
    border-color: rgba(42, 232, 255, 0.56);
  }

  .dismiss-btn {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: rgba(255, 143, 163, 0.72);
    flex-shrink: 0;
  }

  .dismiss-btn:hover {
    color: #fff;
    background: rgba(255, 255, 255, 0.1);
  }
</style>
