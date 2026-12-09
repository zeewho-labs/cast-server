import {
  BRIDGE_STORAGE_KEY,
  WIFI_SSID_STORAGE_KEY,
  formatBridgeDisplay,
  normalizeBridgeUrl,
  type BridgeMode,
  type CastMode,
  type CastTelemetry,
  type LogEntry,
  type ServerMetrics,
  type ServerStateMsg,
} from './protocol';

export interface CastClientCallbacks {
  onReady?: (info: { wasmReady: boolean; webCodecsSupported: boolean }) => void;
  onBridgeStatus?: (info: {
    online: boolean;
    silent: boolean;
    wsReconnectCount: number;
  }) => void;
  onState?: (state: ServerStateMsg) => void;
  onLogs?: (info: { entries: LogEntry[]; append: boolean }) => void;
  onTelemetry?: (info: {
    telemetry: CastTelemetry;
    hasFrame: boolean;
    auraRgb: string | null;
    serverMetrics: ServerMetrics | null;
  }) => void;
  onError?: (info: { message: string; retryable: boolean }) => void;
}

export function isStaticHostingOrigin(): boolean {
  if (typeof window === 'undefined') return false;
  const proto = window.location.protocol;
  const host = window.location.hostname;
  return (
    proto === 'https:' ||
    proto === 'file:' ||
    host.endsWith('.github.io')
  );
}

export function resolveInitialBridgeUrl(): string {
  if (typeof window === 'undefined') return 'ws://127.0.0.1:8080/ws';

  const params = new URLSearchParams(window.location.search);
  const queryWs = params.get('ws');
  if (queryWs && queryWs.trim()) {
    const normalized = normalizeBridgeUrl(queryWs);
    persistBridgeUrl(normalized);
    return normalized;
  }

  const queryBridge = params.get('bridge');
  if (queryBridge && queryBridge.trim()) {
    const normalized = normalizeBridgeUrl(queryBridge);
    persistBridgeUrl(normalized);
    return normalized;
  }

  try {
    const saved = window.localStorage.getItem(BRIDGE_STORAGE_KEY);
    if (saved && saved.trim()) {
      return normalizeBridgeUrl(saved);
    }
  } catch {
    // ignore storage errors
  }

  if (isStaticHostingOrigin()) {
    return 'ws://127.0.0.1:8080/ws';
  }

  const wsProto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${wsProto}//${window.location.host}/ws`;
}

export function persistBridgeUrl(wsUrl: string): void {
  try {
    if (!wsUrl) {
      window.localStorage.removeItem(BRIDGE_STORAGE_KEY);
    } else {
      window.localStorage.setItem(BRIDGE_STORAGE_KEY, wsUrl);
    }
  } catch {
    // ignore storage errors
  }
}

export function loadSavedWifiSsid(): string {
  if (typeof window === 'undefined') return '';
  try {
    return (window.localStorage.getItem(WIFI_SSID_STORAGE_KEY) || '').trim();
  } catch {
    return '';
  }
}

export function persistWifiSsid(ssid: string): void {
  if (typeof window === 'undefined') return;
  try {
    const clean = ssid.trim();
    if (!clean) {
      window.localStorage.removeItem(WIFI_SSID_STORAGE_KEY);
    } else {
      window.localStorage.setItem(WIFI_SSID_STORAGE_KEY, clean);
    }
  } catch {
    // ignore storage errors
  }
}

export class CastClient {
  private worker: Worker | null = null;
  private callbacks: CastClientCallbacks;
  private wsUrl: string;
  private disposed = false;
  private qrReady = false;
  private qrSsid = '';
  private lastTelemetry: CastTelemetry;

  constructor(callbacks: CastClientCallbacks) {
    this.callbacks = callbacks;
    this.wsUrl = resolveInitialBridgeUrl();
    this.lastTelemetry = createEmptyTelemetry();
    this.publishTelemetryGlobal(this.lastTelemetry);
  }

  getBridgeUrl(): string {
    return this.wsUrl;
  }

  getBridgeDisplay(): string {
    return formatBridgeDisplay(this.wsUrl);
  }

  mount(canvas: HTMLCanvasElement, initialMode: CastMode = 'hu'): void {
    if (this.disposed || this.worker) return;

    if (typeof canvas.transferControlToOffscreen !== 'function') {
      this.callbacks.onError?.({
        message: 'OffscreenCanvas unavailable',
        retryable: false,
      });
      return;
    }

    const offscreen = canvas.transferControlToOffscreen();
    const baseHref = document.baseURI || window.location.href;
    const wasmUrl = new URL('./cast-core.wasm', baseHref).href;
    const standbyUrl = new URL('./standby-1024x600.h264', baseHref).href;

    const worker = new Worker(
      new URL('../worker/cast.worker.ts', import.meta.url),
      { type: 'module' }
    );
    this.worker = worker;

    worker.onmessage = (ev: MessageEvent) => {
      if (this.disposed) return;
      const msg = ev.data;
      if (!msg || typeof msg !== 'object') return;

      switch (msg.type) {
        case 'ready':
          this.callbacks.onReady?.({
            wasmReady: Boolean(msg.wasmReady),
            webCodecsSupported: Boolean(msg.webCodecsSupported),
          });
          break;
        case 'bridgeStatus':
          this.callbacks.onBridgeStatus?.({
            online: Boolean(msg.online),
            silent: Boolean(msg.silent),
            wsReconnectCount: Number(msg.wsReconnectCount) || 0,
          });
          break;
        case 'state':
          this.callbacks.onState?.(msg.state as ServerStateMsg);
          break;
        case 'logs':
          this.callbacks.onLogs?.({
            entries: Array.isArray(msg.entries) ? (msg.entries as LogEntry[]) : [],
            append: Boolean(msg.append),
          });
          break;
        case 'telemetry': {
          const telemetry = msg.telemetry as CastTelemetry;
          this.publishTelemetryGlobal(telemetry);
          this.callbacks.onTelemetry?.({
            telemetry,
            hasFrame: Boolean(msg.hasFrame),
            auraRgb: typeof msg.auraRgb === 'string' ? msg.auraRgb : null,
            serverMetrics: (msg.serverMetrics as ServerMetrics | null) ?? null,
          });
          break;
        }
        case 'error':
          this.callbacks.onError?.({
            message: String(msg.message || 'Error'),
            retryable: Boolean(msg.retryable),
          });
          break;
      }
    };

    worker.onerror = (err: ErrorEvent) => {
      if (this.disposed) return;
      this.callbacks.onError?.({
        message: err.message || 'Worker error',
        retryable: false,
      });
    };

    worker.postMessage(
      {
        type: 'init',
        canvas: offscreen,
        wsUrl: this.wsUrl,
        wasmUrl,
        standbyUrl,
        isStaticOrigin: isStaticHostingOrigin(),
        initialMode,
      },
      [offscreen]
    );
  }

  private publishTelemetryGlobal(t: CastTelemetry): void {
    const merged: CastTelemetry = {
      ...t,
      qrReady: this.qrReady,
      qrSsid: this.qrSsid,
    };
    this.lastTelemetry = merged;
    if (typeof window !== 'undefined') {
      window.__ZEEHO_TELEMETRY__ = Object.freeze({ ...merged });
    }
  }

  setQrTelemetry(qrReady: boolean, qrSsid: string): void {
    const cleanSsid = qrSsid.trim();
    if (this.qrReady === qrReady && this.qrSsid === cleanSsid) return;
    this.qrReady = qrReady;
    this.qrSsid = cleanSsid;
    this.publishTelemetryGlobal({ ...this.lastTelemetry, updatedAtMs: Date.now() });
  }

  setBridgeAddress(rawInput: string): string {
    const trimmed = rawInput.trim();
    const nextUrl = trimmed
      ? normalizeBridgeUrl(trimmed)
      : isStaticHostingOrigin()
        ? 'ws://127.0.0.1:8080/ws'
        : `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}/ws`;

    this.wsUrl = nextUrl;
    persistBridgeUrl(trimmed ? nextUrl : '');
    this.worker?.postMessage({
      type: 'setBridgeUrl',
      wsUrl: nextUrl,
      forceConnect: true,
    });
    return formatBridgeDisplay(nextUrl);
  }

  retryBridge(): void {
    this.worker?.postMessage({ type: 'retryBridge' });
  }

  setActiveMode(mode: CastMode, explicit = true): void {
    this.worker?.postMessage({ type: 'setActiveMode', mode, explicit });
  }

  start(): void {
    this.worker?.postMessage({ type: 'sendCmd', payload: { cmd: 'start' } });
  }

  stop(): void {
    this.worker?.postMessage({ type: 'sendCmd', payload: { cmd: 'stop' } });
  }

  reset(): void {
    this.worker?.postMessage({ type: 'sendCmd', payload: { cmd: 'reset' } });
  }

  setBridgeMode(mode: BridgeMode): void {
    this.worker?.postMessage({
      type: 'sendCmd',
      payload: { cmd: 'mode', mode },
    });
  }

  connectPhoneHost(phoneHost: string): void {
    this.worker?.postMessage({
      type: 'sendCmd',
      payload: { cmd: 'connect', phoneHost },
    });
  }

  setRecording(enabled: boolean): void {
    this.worker?.postMessage({
      type: 'sendCmd',
      payload: { cmd: 'record', enabled },
    });
  }

  patchConfig(patch: {
    probePort?: number;
    phoneHost?: string;
    dialBind?: string;
    maxStreamMb?: number;
    wifiSsid?: string;
    wifiPassword?: string;
  }): void {
    this.worker?.postMessage({
      type: 'sendCmd',
      payload: { cmd: 'config', ...patch },
    });
  }

  clearLogs(): void {
    this.worker?.postMessage({
      type: 'sendCmd',
      payload: { cmd: 'clearLogs' },
    });
  }

  sendTouch(
    action: number,
    nx: number,
    ny: number,
    slot = 0,
    keyValue = 0,
    timestampMs = Date.now()
  ): void {
    this.worker?.postMessage({
      type: 'touch',
      action,
      nx,
      ny,
      slot,
      keyValue,
      timestampMs,
    });
  }

  startDemo(): void {
    this.worker?.postMessage({ type: 'startDemo' });
  }

  stopDemo(): void {
    this.worker?.postMessage({ type: 'stopDemo' });
  }

  loadCustomH264(buffer: ArrayBuffer): void {
    this.worker?.postMessage({ type: 'loadCustomH264', buffer }, [buffer]);
  }

  dispose(): void {
    this.disposed = true;
    if (this.worker) {
      this.worker.postMessage({ type: 'dispose' });
      this.worker.terminate();
      this.worker = null;
    }
  }
}

function createEmptyTelemetry(): CastTelemetry {
  return {
    status: 'idle',
    mode: isStaticHostingOrigin() ? 'demo' : 'hu',
    endpoint: '',
    phoneAddr: '',
    mdnsActive: false,
    width: 1024,
    height: 600,
    fps: 0,
    bitrateMbps: 0,
    latencyMs: 0,
    rttMs: 0,
    decodeMs: 0,
    jitterMs: 0,
    gopFrames: 0,
    framesTotal: 0,
    decodedFrames: 0,
    renderedFrames: 0,
    closedFrames: 0,
    videoFrameLeaks: 0,
    idrCount: 0,
    droppedBeforeIDR: 0,
    droppedBackpressure: 0,
    droppedRenderFrames: 0,
    stallCount: 0,
    maxGapMs: 0,
    lastGapMs: 0,
    reconfigCount: 0,
    decoderErrorCount: 0,
    recoveryCount: 0,
    wsReconnectCount: 0,
    firstFrameMs: 0,
    lastFrameAtMs: 0,
    updatedAtMs: Date.now(),
    qrReady: false,
    qrSsid: '',
  };
}
