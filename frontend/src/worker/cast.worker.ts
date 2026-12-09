/// <reference lib="webworker" />

import { loadWasmCore, type WasmCoreExports } from '../lib/wasi';
import {
  WIRE_MAGIC,
  MSG_H264_AU,
  MSG_SERVER_METRICS,
  MSG_PONG,
  FLAG_STREAM_RESET,
  encodePingFrame,
  encodeTouchFallback,
  parseServerMetrics,
  readWasmTelemetry,
  unpackIngestResult,
  type CastMode,
  type CastStatus,
  type CastTelemetry,
  type ServerErrorMsg,
  type ServerLogsMsg,
  type ServerMetrics,
  type ServerStateMsg,
} from '../lib/protocol';
import { VideoRenderer } from '../lib/renderer';

type MainToWorkerMsg =
  | {
      type: 'init';
      canvas: OffscreenCanvas;
      wsUrl: string;
      wasmUrl: string;
      standbyUrl: string;
      isStaticOrigin: boolean;
      initialMode: CastMode;
    }
  | { type: 'setBridgeUrl'; wsUrl: string; forceConnect?: boolean }
  | { type: 'retryBridge' }
  | { type: 'sendCmd'; payload: Record<string, unknown> }
  | {
      type: 'touch';
      action: number;
      nx: number;
      ny: number;
      slot: number;
      keyValue: number;
      timestampMs: number;
    }
  | { type: 'startDemo' }
  | { type: 'stopDemo' }
  | { type: 'loadCustomH264'; buffer: ArrayBuffer }
  | { type: 'setActiveMode'; mode: CastMode; explicit?: boolean }
  | { type: 'dispose' };

const textDecoder = new TextDecoder();
const scheduleFrame: (cb: FrameRequestCallback) => number =
  typeof self.requestAnimationFrame === 'function'
    ? self.requestAnimationFrame.bind(self)
    : (cb: FrameRequestCallback) => self.setTimeout(() => cb(performance.now()), 16);

const webCodecsSupported = typeof VideoDecoder !== 'undefined';

let wasm: WasmCoreExports | null = null;
let wasmMemBuf: ArrayBuffer | null = null;
let wasmU8 = new Uint8Array(0);
let wasmInU8 = new Uint8Array(0);
let wasmDV = new DataView(new ArrayBuffer(0));
let inPtr = 0;
let inCap = 0;
let avccPtr = 0;
let telemPtr = 0;
let touchPtr = 0;

// Extreme backpressure cap: never blind-drop P-frames on small Wi-Fi bursts
// (dropping a single P-frame without waiting for an IDR corrupts H.264 DPB references).
const MAX_DECODE_QUEUE = 12;
const HW_FALLBACK_ERROR_THRESHOLD = 3;

let renderer: VideoRenderer | null = null;
let decoder: VideoDecoder | null = null;
let preferredAccel: HardwareAcceleration = 'prefer-hardware';
let hwConsecutiveErrors = 0;
let needsReconfigure = true;

let pendingFrame: VideoFrame | null = null;
let rafScheduled = false;
let hasFrame = false;
let lastFrameW = 0;
let lastFrameH = 0;

// Cached last IDR chunk for immediate HW->SW fallback recovery
let lastIdrAvcc: Uint8Array | null = null;
let lastIdrTsUs = 0;
let retriedCurrentIdr = false;
let lastIngestTsUs = 0;

// Decode latency tracking (timestamp -> performance.now())
const decodeSubmitTimes = new Map<number, number>();

// Cumulative counters for window.__ZEEHO_TELEMETRY__
let decodedFrames = 0;
let renderedFrames = 0;
let closedFrames = 0;
let droppedBackpressure = 0;
let droppedRenderFrames = 0;
let decoderErrorCount = 0;
let recoveryCount = 0;
let wsReconnectCount = 0;
let sessionStartMs = 0;
let firstFrameMs = 0;
let lastFrameAtMs = 0;
let rttMs = 0;

// Mode & Bridge state
let activeMode: CastMode = 'hu';
let userChoseDemo = false;
let wsUrl = '';
let standbyUrl = '';
let isStaticOrigin = false;
let ws: WebSocket | null = null;
let bridgeOnline = false;
let everConnectedBridge = false;
let manualReconnectPending = false;
let reconnectTimer: number | null = null;
let reconnectDelayMs = 1500;
let pingTimer: number | null = null;
let pingSeq = 0;
let telemTimer: number | null = null;
let disposed = false;

let lastServerState: ServerStateMsg | null = null;
let lastServerMetrics: ServerMetrics | null = null;

// Demo / Local H.264 playback state (drift-free 30fps monotonic deadline)
const DEMO_FRAME_MS = 1000 / 30;
let demoRunning = false;
let demoTimer: number | null = null;
let demoNextDeadlineMs = 0;
let demoStreamCache: Uint8Array | null = null;
let demoLoadedAuCount = 0;
let demoIdx = 0;
let customStreamLoaded = false;

function refreshWasmViews(): void {
  if (!wasm) return;
  const buf = wasm.memory.buffer;
  if (buf !== wasmMemBuf) {
    wasmMemBuf = buf;
    wasmU8 = new Uint8Array(buf);
    wasmInU8 = inCap > 0 ? new Uint8Array(buf, inPtr, inCap) : new Uint8Array(0);
    wasmDV = new DataView(buf);
  }
}

function readWasmString(ptr: number, len: number): string {
  if (!wasm || len <= 0) return '';
  refreshWasmViews();
  return textDecoder.decode(wasmU8.subarray(ptr >>> 0, (ptr >>> 0) + (len >>> 0)));
}

function dropPendingFrame(countAsDropped = true): void {
  if (pendingFrame) {
    pendingFrame.close();
    pendingFrame = null;
    closedFrames++;
    if (countAsDropped) {
      droppedRenderFrames++;
    }
  }
}

function closeDecoder(): void {
  if (decoder) {
    try {
      if (decoder.state !== 'closed') {
        decoder.close();
      }
    } catch {
      // ignore close errors
    }
    decoder = null;
  }
  needsReconfigure = true;
  decodeSubmitTimes.clear();
}

function createDecoder(): VideoDecoder | null {
  if (!webCodecsSupported) return null;
  closeDecoder();
  try {
    decoder = new VideoDecoder({
      output: onDecodedFrame,
      error: onDecoderError,
    });
    needsReconfigure = true;
    return decoder;
  } catch {
    decoder = null;
    return null;
  }
}

function onDecodedFrame(frame: VideoFrame): void {
  decodedFrames++;
  hwConsecutiveErrors = 0;
  if (lastIdrAvcc !== null) {
    lastIdrAvcc = null;
  }
  const nowPerf = performance.now();
  const submitted = decodeSubmitTimes.get(frame.timestamp);
  if (submitted !== undefined) {
    decodeSubmitTimes.delete(frame.timestamp);
    const decodeUs = Math.max(1, Math.round((nowPerf - submitted) * 1000));
    wasm?.wasm_record_decode_us(decodeUs);
  }
  if (decodeSubmitTimes.size > 32) {
    decodeSubmitTimes.clear();
  }

  if (firstFrameMs === 0 && sessionStartMs > 0) {
    firstFrameMs = Math.max(1, Math.round(nowPerf - sessionStartMs));
  }
  lastFrameAtMs = Date.now();

  if (pendingFrame !== null) {
    pendingFrame.close();
    closedFrames++;
    droppedRenderFrames++;
  }
  pendingFrame = frame;

  if (!rafScheduled) {
    rafScheduled = true;
    scheduleFrame(renderPendingFrame);
  }
}

function renderPendingFrame(): void {
  rafScheduled = false;
  const frame = pendingFrame;
  pendingFrame = null;
  if (!frame) return;

  try {
    const dw = frame.displayWidth || frame.codedWidth;
    const dh = frame.displayHeight || frame.codedHeight;
    if (dw > 0 && dh > 0) {
      lastFrameW = dw;
      lastFrameH = dh;
    }
    renderer?.present(frame, performance.now());
    renderedFrames++;
    hasFrame = true;
  } finally {
    frame.close();
    closedFrames++;
  }
}

function onDecoderError(_err: DOMException): void {
  decoderErrorCount++;
  dropPendingFrame(false);
  closeDecoder();

  let switchedToSw = false;
  if (preferredAccel === 'prefer-hardware') {
    hwConsecutiveErrors++;
    // Only abandon hardware decoding when HW has never decoded a frame (unsupported
    // GPU/profile) or fails repeatedly on consecutive streams without any output.
    // A single mid-stream glitch/packet loss should reset the HW decoder, not
    // permanently downgrade the session to software decoding.
    if (decodedFrames === 0 || hwConsecutiveErrors >= HW_FALLBACK_ERROR_THRESHOLD) {
      preferredAccel = 'prefer-software';
      switchedToSw = true;
    }
  }

  createDecoder();
  recoveryCount++;

  // If hardware acceleration failed on the first IDR, retry immediately on software
  // without arming Wasm's IDR gate so following P-frames decode uninterrupted.
  if (switchedToSw && lastIdrAvcc && !retriedCurrentIdr && wasm) {
    retriedCurrentIdr = true;
    if (configureDecoderFromWasm() && submitChunkToDecoder(lastIdrAvcc, true, lastIdrTsUs)) {
      return;
    }
  }

  wasm?.wasm_arm_idr_gate();
}

function configureDecoderFromWasm(): boolean {
  if (!wasm || !webCodecsSupported) return false;
  if (!decoder || decoder.state === 'closed') {
    createDecoder();
  }
  if (!decoder) return false;

  const codecPtr = wasm.wasm_codec_ptr() >>> 0;
  const codecLen = wasm.wasm_codec_len() >>> 0;
  const descPtr = wasm.wasm_desc_ptr() >>> 0;
  const descLen = wasm.wasm_desc_len() >>> 0;
  if (codecLen === 0 || descLen === 0) return false;

  const codec = readWasmString(codecPtr, codecLen);
  refreshWasmViews();
  const description = wasmU8.slice(descPtr, descPtr + descLen);

  const attempt = (accel: HardwareAcceleration): boolean => {
    if (!decoder || decoder.state === 'closed') {
      createDecoder();
    }
    if (!decoder) return false;
    try {
      decoder.configure({
        codec,
        description,
        optimizeForLatency: true,
        hardwareAcceleration: accel,
      });
      needsReconfigure = false;
      return true;
    } catch {
      return false;
    }
  };

  if (attempt(preferredAccel)) {
    return true;
  }
  if (preferredAccel !== 'prefer-software') {
    decoderErrorCount++;
    preferredAccel = 'prefer-software';
    createDecoder();
    recoveryCount++;
    return attempt('prefer-software');
  }
  return false;
}

function submitChunkToDecoder(
  avccBytes: Uint8Array,
  isKeyframe: boolean,
  tsUs: number
): boolean {
  if (!decoder || decoder.state !== 'configured') return false;

  const qSize = decoder.decodeQueueSize;
  if (qSize > MAX_DECODE_QUEUE) {
    if (!isKeyframe) {
      // Drop remaining P-frames of the lagged GOP cleanly by arming the IDR gate
      // so we never feed delta frames with missing reference pictures.
      wasm?.wasm_arm_idr_gate();
      droppedBackpressure++;
      return false;
    }
    // Fresh IDR arrived while decoder queue is heavily backed up: flush stale
    // backlog and reconfigure immediately so playback snaps straight to live.
    try {
      decoder.reset();
      decodeSubmitTimes.clear();
      needsReconfigure = true;
    } catch {
      createDecoder();
    }
    if (!configureDecoderFromWasm()) {
      wasm?.wasm_arm_idr_gate();
      droppedBackpressure++;
      return false;
    }
  }

  try {
    const chunk = new EncodedVideoChunk({
      type: isKeyframe ? 'key' : 'delta',
      timestamp: tsUs,
      data: avccBytes,
    });
    decodeSubmitTimes.set(tsUs, performance.now());
    decoder.decode(chunk);
    return true;
  } catch {
    decoderErrorCount++;
    wasm?.wasm_arm_idr_gate();
    createDecoder();
    recoveryCount++;
    return false;
  }
}

function handleIngestedResult(packed: number, tsUs: number): void {
  if (!wasm) return;
  const res = unpackIngestResult(packed);
  if (res.isError) return;
  if (res.configChanged) {
    needsReconfigure = true;
  }
  if (res.avccLen === 0) return;

  if (!webCodecsSupported) {
    // Keep Wasm telemetry active and render sleek Canvas2D signal fallback
    hasFrame = true;
    lastFrameAtMs = Date.now();
    wasm.wasm_read_telemetry(BigInt(Math.round(performance.now() * 1000)));
    refreshWasmViews();
    const t = readWasmTelemetry(wasmDV, telemPtr);
    if (t.width > 0 && t.height > 0) {
      lastFrameW = t.width;
      lastFrameH = t.height;
    }
    renderer?.drawSignalFallback(t.width, t.height, t.fps, t.bitrateMbps);
    return;
  }

  if (res.configChanged || needsReconfigure || !decoder || decoder.state !== 'configured') {
    if (!res.hasConfig || !res.isKeyframe) {
      return;
    }
    if (!configureDecoderFromWasm()) {
      return;
    }
  }

  refreshWasmViews();
  const avccView = wasmU8.subarray(avccPtr, avccPtr + res.avccLen);

  // Only retain a single IDR copy during initial HW decode probe so hot-path IDR frames allocate 0 bytes
  if (res.isKeyframe && preferredAccel === 'prefer-hardware' && decodedFrames === 0) {
    lastIdrAvcc = avccView.slice();
    lastIdrTsUs = tsUs;
    retriedCurrentIdr = false;
  }

  submitChunkToDecoder(avccView, res.isKeyframe, tsUs);
}

function nextMonotonicTsUs(): number {
  const nowUs = Math.max(1, Math.round(performance.now() * 1000));
  lastIngestTsUs = nowUs > lastIngestTsUs ? nowUs : lastIngestTsUs + 1;
  return lastIngestTsUs;
}

function ingestBridgeFrame(buf: ArrayBuffer): void {
  if (!wasm || activeMode === 'demo' || demoRunning || buf.byteLength <= 16) return;
  const dv = new DataView(buf);
  const flags = dv.getUint8(2);
  const isReset = (flags & FLAG_STREAM_RESET) !== 0;

  if (isReset) {
    dropPendingFrame(true);
    wasm.wasm_arm_idr_gate();
    lastIdrAvcc = null;
    if (decoder && decoder.state !== 'closed') {
      try {
        decoder.reset();
        needsReconfigure = true;
      } catch {
        createDecoder();
      }
    } else {
      needsReconfigure = true;
    }
    if (decodedFrames > 0) {
      recoveryCount++;
    }
    sessionStartMs = performance.now();
  }

  if (sessionStartMs === 0) {
    sessionStartMs = performance.now();
  }

  const payloadLen = buf.byteLength - 16;
  if (payloadLen <= 0 || payloadLen > inCap) return;

  // Use local monotonic clock matching publishTelemetry() so Wasm FPS/Mbps
  // window decays cleanly to 0 during lock-screen stalls and decodeSubmitTimes stays unique.
  const ingestTsUs = nextMonotonicTsUs();

  // Copy payload directly from incoming WS ArrayBuffer into static Wasm IN_BUF slice
  refreshWasmViews();
  wasmInU8.set(new Uint8Array(buf, 16, payloadLen), 0);
  const packed = wasm.wasm_ingest_annexb(payloadLen, BigInt(ingestTsUs)) >>> 0;
  handleIngestedResult(packed, ingestTsUs);
}

function resetVideoSurface(resetWasmState = false): void {
  dropPendingFrame(false);
  closeDecoder();
  lastIdrAvcc = null;
  hasFrame = false;
  lastFrameW = 0;
  lastFrameH = 0;
  sessionStartMs = 0;
  if (resetWasmState && wasm) {
    wasm.wasm_reset();
    demoLoadedAuCount = 0;
    customStreamLoaded = false;
  }
  renderer?.clear();
}

// --- Demo / Local H.264 Playback ---

async function ensureStandbyStreamLoaded(): Promise<boolean> {
  if (!wasm) return false;
  if (demoLoadedAuCount > 0 && !customStreamLoaded) return true;

  if (!demoStreamCache) {
    const resp = await fetch(standbyUrl);
    if (!resp.ok) {
      self.postMessage({ type: 'error', message: `Demo asset HTTP ${resp.status}` });
      return false;
    }
    demoStreamCache = new Uint8Array(await resp.arrayBuffer());
  }

  const len = Math.min(demoStreamCache.byteLength, inCap);
  wasm.wasm_reset();
  refreshWasmViews();
  wasmU8.set(demoStreamCache.subarray(0, len), inPtr);
  demoLoadedAuCount = wasm.wasm_load_stream(len) >>> 0;
  customStreamLoaded = false;
  demoIdx = 0;
  return demoLoadedAuCount > 0;
}

function stopDemoInternal(clearSurface = true): void {
  demoRunning = false;
  if (demoTimer !== null) {
    self.clearTimeout(demoTimer);
    demoTimer = null;
  }
  if (clearSurface) {
    resetVideoSurface(true);
  }
}

function scheduleNextDemoTick(): void {
  if (!demoRunning) return;
  const now = performance.now();
  if (demoNextDeadlineMs < now - DEMO_FRAME_MS * 2) {
    demoNextDeadlineMs = now;
  }
  const delay = Math.max(0, demoNextDeadlineMs - now);
  demoTimer = self.setTimeout(runDemoTick, delay);
}

function runDemoTick(): void {
  demoTimer = null;
  if (!demoRunning || !wasm || demoLoadedAuCount === 0) return;
  demoNextDeadlineMs += DEMO_FRAME_MS;
  const tsUs = nextMonotonicTsUs();
  const packed = wasm.wasm_step_stream(demoIdx >>> 0, BigInt(tsUs)) >>> 0;
  demoIdx = (demoIdx + 1) >>> 0;
  handleIngestedResult(packed, tsUs);
  scheduleNextDemoTick();
}

async function startDemoInternal(): Promise<void> {
  if (!wasm) {
    self.postMessage({ type: 'error', message: 'WASM unavailable' });
    return;
  }
  stopDemoInternal(false);
  resetVideoSurface(false);

  if (!customStreamLoaded || demoLoadedAuCount === 0) {
    const ok = await ensureStandbyStreamLoaded();
    if (!ok) return;
  }

  activeMode = 'demo';
  userChoseDemo = true;
  demoRunning = true;
  sessionStartMs = performance.now();
  firstFrameMs = 0;
  createDecoder();

  demoNextDeadlineMs = performance.now();
  runDemoTick();
}

function loadCustomH264(buffer: ArrayBuffer): void {
  if (!wasm || buffer.byteLength === 0) return;
  stopDemoInternal(false);
  resetVideoSurface(false);

  const raw = new Uint8Array(buffer);
  const len = Math.min(raw.byteLength, inCap);
  wasm.wasm_reset();
  refreshWasmViews();
  wasmU8.set(raw.subarray(0, len), inPtr);
  demoLoadedAuCount = wasm.wasm_load_stream(len) >>> 0;
  demoIdx = 0;

  if (demoLoadedAuCount === 0) {
    self.postMessage({ type: 'error', message: 'Invalid H.264 stream' });
    return;
  }
  customStreamLoaded = true;
  void startDemoInternal();
}

// --- WebSocket Bridge ---

function clearReconnectTimer(): void {
  if (reconnectTimer !== null) {
    self.clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }
}

function stopPingTimer(): void {
  if (pingTimer !== null) {
    self.clearInterval(pingTimer);
    pingTimer = null;
  }
}

function startPingTimer(): void {
  stopPingTimer();
  pingTimer = self.setInterval(() => {
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    pingSeq = (pingSeq + 1) & 0xffff;
    const nowUs = BigInt(Math.round(performance.now() * 1000));
    ws.send(encodePingFrame(pingSeq, nowUs));
  }, 1000);
}

function scheduleReconnect(): void {
  if (disposed || !wsUrl) return;
  clearReconnectTimer();
  const delay = reconnectDelayMs;
  reconnectDelayMs = Math.min(isStaticOrigin ? 15000 : 8000, Math.round(reconnectDelayMs * 1.6));
  reconnectTimer = self.setTimeout(() => {
    reconnectTimer = null;
    connectWebSocket(false);
  }, delay);
}

function connectWebSocket(isExplicitRetry: boolean): void {
  if (disposed || !wsUrl) return;
  clearReconnectTimer();

  if (ws) {
    try {
      ws.onopen = null;
      ws.onmessage = null;
      ws.onerror = null;
      ws.onclose = null;
      ws.close();
    } catch {
      // ignore
    }
    ws = null;
  }

  let socket: WebSocket;
  try {
    socket = new WebSocket(wsUrl);
  } catch {
    bridgeOnline = false;
    self.postMessage({
      type: 'bridgeStatus',
      online: false,
      silent: !isExplicitRetry && !everConnectedBridge,
      wsReconnectCount,
    });
    scheduleReconnect();
    return;
  }

  socket.binaryType = 'arraybuffer';
  ws = socket;

  socket.onopen = () => {
    if (ws !== socket) return;
    const wasConnectedBefore = everConnectedBridge;
    everConnectedBridge = true;
    if (wasConnectedBefore) {
      wsReconnectCount++;
    }
    bridgeOnline = true;
    manualReconnectPending = false;
    reconnectDelayMs = 1500;
    startPingTimer();
    self.postMessage({
      type: 'bridgeStatus',
      online: true,
      silent: false,
      wsReconnectCount,
    });
  };

  socket.onmessage = (ev: MessageEvent) => {
    if (ws !== socket) return;
    if (typeof ev.data === 'string') {
      handleJsonMessage(ev.data);
      return;
    }
    if (ev.data instanceof ArrayBuffer) {
      handleBinaryMessage(ev.data);
    }
  };

  socket.onerror = () => {
    // handled cleanly in onclose
  };

  socket.onclose = () => {
    if (ws !== socket) return;
    ws = null;
    stopPingTimer();
    const droppedMidSession = bridgeOnline;
    bridgeOnline = false;
    rttMs = 0;

    if (droppedMidSession && !demoRunning) {
      dropPendingFrame(false);
      wasm?.wasm_arm_idr_gate();
      needsReconfigure = true;
    }

    const silent = !droppedMidSession && !isExplicitRetry && !manualReconnectPending;
    manualReconnectPending = false;
    self.postMessage({
      type: 'bridgeStatus',
      online: false,
      silent,
      wsReconnectCount,
    });
    scheduleReconnect();
  };
}

function handleJsonMessage(raw: string): void {
  try {
    const msg = JSON.parse(raw) as ServerStateMsg | ServerErrorMsg | ServerLogsMsg;
    if (msg.type === 'state') {
      const prevRunning = lastServerState?.running ?? false;
      lastServerState = msg;
      // Synchronously align activeMode with bridge before any immediate cached IDR 0x01 arrives
      if (!demoRunning && !userChoseDemo) {
        activeMode = msg.mode === 'loopback' ? 'loopback' : 'hu';
      }
      if (!demoRunning && prevRunning && !msg.running) {
        resetVideoSurface(false);
      }
      if (!demoRunning && msg.running && !prevRunning) {
        sessionStartMs = performance.now();
        firstFrameMs = 0;
        wasm?.wasm_arm_idr_gate();
        needsReconfigure = true;
      }
      self.postMessage({ type: 'state', state: msg });
    } else if (msg.type === 'logs') {
      self.postMessage({
        type: 'logs',
        entries: Array.isArray(msg.entries) ? msg.entries : [],
        append: Boolean(msg.append),
      });
    } else if (msg.type === 'error' && msg.message) {
      self.postMessage({ type: 'error', message: msg.message, retryable: false });
    }
  } catch {
    // ignore malformed JSON
  }
}

function handleBinaryMessage(buf: ArrayBuffer): void {
  if (buf.byteLength < 2) return;
  const header = new Uint8Array(buf, 0, 2);
  if (header[0] !== WIRE_MAGIC) return;

  const msgType = header[1];
  if (msgType === MSG_H264_AU) {
    ingestBridgeFrame(buf);
    return;
  }
  if (msgType === MSG_SERVER_METRICS) {
    const metrics = parseServerMetrics(buf);
    if (metrics) {
      lastServerMetrics = metrics;
      if (!demoRunning && !metrics.running && hasFrame) {
        resetVideoSurface(false);
      }
    }
    return;
  }
  if (msgType === MSG_PONG && buf.byteLength >= 12) {
    const dv = new DataView(buf);
    const sentUs = Number(dv.getBigUint64(4, true));
    const nowUs = Math.round(performance.now() * 1000);
    const sample = Math.max(0, (nowUs - sentUs) / 1000);
    rttMs = rttMs === 0 ? sample : rttMs * 0.7 + sample * 0.3;
  }
}

function sendJsonCommand(payload: Record<string, unknown>): void {
  if (!ws || ws.readyState !== WebSocket.OPEN) {
    self.postMessage({ type: 'error', message: 'Bridge offline', retryable: true });
    return;
  }
  ws.send(JSON.stringify(payload));
}

function handleTouch(
  action: number,
  nx: number,
  ny: number,
  slot: number,
  keyValue: number,
  timestampMs: number
): void {
  let packet: Uint8Array | null = null;
  if (wasm) {
    const len =
      wasm.wasm_encode_touch(
        action >>> 0,
        nx,
        ny,
        slot >>> 0,
        keyValue >>> 0,
        BigInt(Math.max(0, Math.round(timestampMs)))
      ) >>> 0;
    if (len > 0) {
      refreshWasmViews();
      packet = wasmU8.subarray(touchPtr, touchPtr + len);
    }
  } else {
    packet = encodeTouchFallback(
      action,
      nx,
      ny,
      slot,
      keyValue,
      BigInt(Math.max(0, Math.round(timestampMs)))
    );
  }

  if (packet && !demoRunning && ws && ws.readyState === WebSocket.OPEN) {
    ws.send(packet);
  }
}

// --- 5 Hz Telemetry Publisher ---

function publishTelemetry(): void {
  let wt = {
    width: 0,
    height: 0,
    fps: 0,
    bitrateMbps: 0,
    jitterMs: 0,
    decodeMs: 0,
    gopFrames: 0,
    lastFrameBytes: 0,
    framesTotal: 0,
    bytesTotal: 0,
    idrCount: 0,
    spsCount: 0,
    ppsCount: 0,
    nonAnnexBCount: 0,
    droppedBeforeIDR: 0,
    flags: 0,
    profileIdc: 0,
    levelIdc: 0,
    stallCount: 0,
    maxGapMs: 0,
    reconfigCount: 0,
    lastGapMs: 0,
  };

  if (wasm) {
    const nowUs = BigInt(Math.round(performance.now() * 1000));
    wasm.wasm_read_telemetry(nowUs);
    refreshWasmViews();
    wt = readWasmTelemetry(wasmDV, telemPtr);
  }

  const nowMs = Date.now();
  const inDemo = activeMode === 'demo' || demoRunning;
  const serverStatus: CastStatus =
    lastServerMetrics?.status ?? lastServerState?.status ?? 'idle';
  const serverRunning = lastServerMetrics?.running ?? lastServerState?.running ?? false;

  let effectiveStatus: CastStatus;
  if (inDemo) {
    effectiveStatus = demoRunning ? (hasFrame ? 'streaming' : 'connecting') : 'idle';
  } else if (!bridgeOnline) {
    effectiveStatus = 'idle';
  } else if (hasFrame && serverRunning) {
    effectiveStatus = 'streaming';
  } else {
    effectiveStatus = serverStatus;
  }

  const width =
    lastFrameW ||
    wt.width ||
    lastServerMetrics?.captureW ||
    lastServerState?.captureW ||
    1024;
  const height =
    lastFrameH ||
    wt.height ||
    lastServerMetrics?.captureH ||
    lastServerState?.captureH ||
    600;

  const isStreamingNow = effectiveStatus === 'streaming';
  const fps = isStreamingNow ? wt.fps : 0;
  const bitrateMbps = isStreamingNow ? wt.bitrateMbps : 0;
  const decodeMs = Number.isFinite(wt.decodeMs) ? wt.decodeMs : 0;
  const jitterMs = Number.isFinite(wt.jitterMs) ? wt.jitterMs : 0;
  const latencyMs = inDemo ? decodeMs : rttMs + decodeMs;
  const leaks = Math.max(0, decodedFrames - closedFrames - (pendingFrame ? 1 : 0));

  const endpoint = inDemo
    ? 'WASM'
    : activeMode === 'loopback'
      ? `127.0.0.1:${lastServerMetrics?.probePort ?? lastServerState?.probePort ?? 10930}`
      : lastServerState?.endpoint ?? '';

  const telemetry: CastTelemetry = {
    status: effectiveStatus,
    mode: inDemo ? 'demo' : activeMode,
    endpoint,
    phoneAddr: inDemo ? '' : lastServerState?.phoneAddr ?? '',
    mdnsActive: inDemo
      ? false
      : lastServerMetrics?.mdnsActive ?? lastServerState?.mdnsActive ?? false,
    width,
    height,
    fps: Number(fps.toFixed(1)),
    bitrateMbps: Number(bitrateMbps.toFixed(2)),
    latencyMs: Number(latencyMs.toFixed(1)),
    rttMs: Number(rttMs.toFixed(1)),
    decodeMs: Number(decodeMs.toFixed(2)),
    jitterMs: Number(jitterMs.toFixed(2)),
    gopFrames: wt.gopFrames,
    framesTotal: wt.framesTotal,
    decodedFrames,
    renderedFrames,
    closedFrames,
    videoFrameLeaks: leaks,
    idrCount: wt.idrCount,
    droppedBeforeIDR: wt.droppedBeforeIDR,
    droppedBackpressure,
    droppedRenderFrames,
    stallCount: wt.stallCount,
    maxGapMs: wt.maxGapMs,
    lastGapMs: wt.lastGapMs,
    reconfigCount: wt.reconfigCount,
    decoderErrorCount,
    recoveryCount,
    wsReconnectCount,
    firstFrameMs:
      inDemo ? firstFrameMs : lastServerMetrics?.firstFrameMs || firstFrameMs,
    lastFrameAtMs,
    updatedAtMs: nowMs,
    qrReady: false,
    qrSsid: '',
  };

  self.postMessage({
    type: 'telemetry',
    telemetry,
    hasFrame,
    auraRgb: hasFrame ? renderer?.getAuraRgb() ?? null : null,
    serverMetrics: lastServerMetrics,
  });
}

function startTelemetryLoop(): void {
  if (telemTimer !== null) return;
  telemTimer = self.setInterval(publishTelemetry, 200);
}

// --- Message Dispatch ---

self.onmessage = async (ev: MessageEvent<MainToWorkerMsg>) => {
  const msg = ev.data;
  switch (msg.type) {
    case 'init': {
      wsUrl = msg.wsUrl;
      standbyUrl = msg.standbyUrl;
      isStaticOrigin = msg.isStaticOrigin;
      activeMode = msg.initialMode;
      renderer = new VideoRenderer(msg.canvas, !webCodecsSupported);

      let wasmReady = false;
      try {
        wasm = await loadWasmCore(msg.wasmUrl);
        inPtr = wasm.wasm_in_ptr() >>> 0;
        inCap = wasm.wasm_in_cap() >>> 0;
        avccPtr = wasm.wasm_avcc_ptr() >>> 0;
        telemPtr = wasm.wasm_telem_ptr() >>> 0;
        touchPtr = wasm.wasm_touch_ptr() >>> 0;
        refreshWasmViews();
        wasmReady = true;
      } catch (err) {
        const text = err instanceof Error ? err.message : 'WASM init failed';
        self.postMessage({ type: 'error', message: text, retryable: false });
      }

      if (!webCodecsSupported) {
        self.postMessage({
          type: 'error',
          message: 'WebCodecs unavailable',
          retryable: false,
        });
      }

      self.postMessage({ type: 'ready', wasmReady, webCodecsSupported });
      startTelemetryLoop();
      connectWebSocket(false);
      break;
    }

    case 'setBridgeUrl': {
      if (msg.wsUrl && msg.wsUrl !== wsUrl) {
        wsUrl = msg.wsUrl;
        reconnectDelayMs = 1500;
        manualReconnectPending = Boolean(msg.forceConnect);
        connectWebSocket(Boolean(msg.forceConnect));
      } else if (msg.forceConnect && !bridgeOnline) {
        reconnectDelayMs = 1500;
        manualReconnectPending = true;
        connectWebSocket(true);
      }
      break;
    }

    case 'retryBridge': {
      reconnectDelayMs = 1500;
      manualReconnectPending = true;
      connectWebSocket(true);
      break;
    }

    case 'setActiveMode': {
      activeMode = msg.mode;
      if (msg.mode !== 'demo') {
        userChoseDemo = false;
        if (demoRunning) {
          stopDemoInternal(true);
        }
      } else if (msg.explicit !== false) {
        userChoseDemo = true;
      }
      break;
    }

    case 'sendCmd': {
      if (demoRunning && msg.payload.cmd !== 'key') {
        stopDemoInternal(true);
      }
      sendJsonCommand(msg.payload);
      break;
    }

    case 'touch': {
      handleTouch(
        msg.action,
        msg.nx,
        msg.ny,
        msg.slot,
        msg.keyValue,
        msg.timestampMs
      );
      break;
    }

    case 'startDemo': {
      await startDemoInternal();
      break;
    }

    case 'stopDemo': {
      stopDemoInternal(true);
      break;
    }

    case 'loadCustomH264': {
      loadCustomH264(msg.buffer);
      break;
    }

    case 'dispose': {
      disposed = true;
      stopDemoInternal(false);
      clearReconnectTimer();
      stopPingTimer();
      if (telemTimer !== null) {
        self.clearInterval(telemTimer);
        telemTimer = null;
      }
      if (ws) {
        try {
          ws.close();
        } catch {
          // ignore
        }
        ws = null;
      }
      dropPendingFrame(false);
      closeDecoder();
      renderer?.dispose();
      renderer = null;
      break;
    }
  }
};
