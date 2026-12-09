export const WIRE_MAGIC = 0x5a;
export const MSG_H264_AU = 0x01;
export const MSG_SERVER_METRICS = 0x02;
export const MSG_TOUCH = 0x10;
export const MSG_PING = 0x11;
export const MSG_PONG = 0x12;

export const FLAG_IDR = 0x01;
export const FLAG_STREAM_RESET = 0x02;
export const FLAG_LOOPBACK = 0x04;

export const TOUCH_UP = 1;
export const TOUCH_DOWN = 2;
export const TOUCH_MOVE = 3;
export const TOUCH_KEY = 4;

export const BRIDGE_STORAGE_KEY = 'zeeho.bridge';
export const WIFI_SSID_STORAGE_KEY = 'zeeho.wifiSsid';
export const USER_PREFS_STORAGE_KEY = 'zeeho.userPrefs';

export type CastStatus = 'idle' | 'listening' | 'connecting' | 'streaming' | 'error';
export type CastMode = 'hu' | 'loopback' | 'demo';
export type BridgeMode = 'hu' | 'loopback';
export type WifiSsidSource = 'auto' | 'manual' | 'empty';

const STATUS_BY_CODE: readonly CastStatus[] = [
  'idle',
  'listening',
  'connecting',
  'streaming',
  'error',
];

export interface EndpointInfo {
  iface: string;
  ip: string;
  port: number;
  tunnel: boolean;
}

export interface NetIfaceInfo {
  name: string;
  ip: string;
  cidr: string;
  mac: string;
  tunnel: boolean;
}

export type LogLevel = 'debug' | 'info' | 'warn' | 'error';

export interface LogEntry {
  seq: number;
  ts: number;
  level: LogLevel;
  role: string;
  tag: string;
  msg: string;
}

export interface ServerLogsMsg {
  type: 'logs';
  entries: LogEntry[];
  append?: boolean;
}

export interface BridgeConfig {
  mode: BridgeMode;
  probePort: number;
  phoneHost: string;
  dialBind?: string;
  maxStreamMb: number;
  recordStream: boolean;
}

export interface ServerStateMsg {
  type: 'state';
  status: CastStatus;
  running: boolean;
  mode: BridgeMode;
  recording: boolean;
  recordedBytes: number;
  serviceName: string;
  serviceType: string;
  mdnsActive: boolean;
  endpoint: string;
  endpoints: EndpointInfo[];
  probePort: number;
  probeShifted: boolean;
  phoneAddr: string;
  phoneSource: string;
  dialBind?: string;
  interfaces?: NetIfaceInfo[];
  captureW: number;
  captureH: number;
  config: BridgeConfig;
  error: string;
  wifiSsid?: string;
  wifiSsidSource?: WifiSsidSource;
  wifiPasswordSet?: boolean;
  qrMac?: string;
  qrPayload?: string;
}

export interface ServerErrorMsg {
  type: 'error';
  code: string;
  message: string;
}

export interface ServerMetrics {
  status: CastStatus;
  running: boolean;
  recording: boolean;
  probeShifted: boolean;
  loopback: boolean;
  mdnsActive: boolean;
  captureW: number;
  captureH: number;
  probePort: number;
  fps: number;
  bitrateKbps: number;
  firstFrameMs: number;
  framesTotal: number;
  bytesTotal: number;
  recordedBytes: number;
}

export interface WasmTelemetry {
  width: number;
  height: number;
  fps: number;
  bitrateMbps: number;
  jitterMs: number;
  decodeMs: number;
  gopFrames: number;
  lastFrameBytes: number;
  framesTotal: number;
  bytesTotal: number;
  idrCount: number;
  spsCount: number;
  ppsCount: number;
  nonAnnexBCount: number;
  droppedBeforeIDR: number;
  flags: number;
  profileIdc: number;
  levelIdc: number;
  stallCount: number;
  maxGapMs: number;
  reconfigCount: number;
  lastGapMs: number;
}

export interface CastTelemetry extends ZeehoTelemetrySnapshot {}

export interface IngestResult {
  avccLen: number;
  isKeyframe: boolean;
  configChanged: boolean;
  hasConfig: boolean;
  isError: boolean;
}

export function unpackIngestResult(packed: number): IngestResult {
  const u = packed >>> 0;
  return {
    avccLen: u & 0x00ffffff,
    isKeyframe: (u & (1 << 24)) !== 0,
    configChanged: (u & (1 << 25)) !== 0,
    hasConfig: (u & (1 << 26)) !== 0,
    isError: (u & (1 << 27)) !== 0,
  };
}

export function readWasmTelemetry(view: DataView, ptr: number): WasmTelemetry {
  const p = ptr >>> 0;
  return {
    width: view.getUint32(p + 0, true),
    height: view.getUint32(p + 4, true),
    fps: view.getFloat32(p + 8, true),
    bitrateMbps: view.getFloat32(p + 12, true),
    jitterMs: view.getFloat32(p + 16, true),
    decodeMs: view.getFloat32(p + 20, true),
    gopFrames: view.getUint32(p + 24, true),
    lastFrameBytes: view.getUint32(p + 28, true),
    framesTotal: Number(view.getBigUint64(p + 32, true)),
    bytesTotal: Number(view.getBigUint64(p + 40, true)),
    idrCount: view.getUint32(p + 48, true),
    spsCount: view.getUint32(p + 52, true),
    ppsCount: view.getUint32(p + 56, true),
    nonAnnexBCount: view.getUint32(p + 60, true),
    droppedBeforeIDR: view.getUint32(p + 64, true),
    flags: view.getUint32(p + 68, true),
    profileIdc: view.getUint32(p + 72, true),
    levelIdc: view.getUint32(p + 76, true),
    stallCount: view.getUint32(p + 80, true),
    maxGapMs: view.getUint32(p + 84, true),
    reconfigCount: view.getUint32(p + 88, true),
    lastGapMs: view.getUint32(p + 92, true),
  };
}

export function parseServerMetrics(buf: ArrayBuffer): ServerMetrics | null {
  if (buf.byteLength < 48) return null;
  const dv = new DataView(buf);
  if (dv.getUint8(0) !== WIRE_MAGIC || dv.getUint8(1) !== MSG_SERVER_METRICS) {
    return null;
  }
  const statusCode = dv.getUint8(2);
  const flags = dv.getUint8(3);
  return {
    status: STATUS_BY_CODE[statusCode] ?? 'idle',
    running: (flags & 0x01) !== 0,
    recording: (flags & 0x02) !== 0,
    probeShifted: (flags & 0x04) !== 0,
    loopback: (flags & 0x08) !== 0,
    mdnsActive: (flags & 0x10) !== 0,
    captureW: dv.getUint16(4, true),
    captureH: dv.getUint16(6, true),
    probePort: dv.getUint16(8, true),
    fps: dv.getUint32(12, true) / 10,
    bitrateKbps: dv.getUint32(16, true),
    firstFrameMs: dv.getUint32(20, true),
    framesTotal: Number(dv.getBigUint64(24, true)),
    bytesTotal: Number(dv.getBigUint64(32, true)),
    recordedBytes: Number(dv.getBigUint64(40, true)),
  };
}

export function encodePingFrame(seq: number, clientTsUs: bigint): Uint8Array {
  const out = new Uint8Array(12);
  const dv = new DataView(out.buffer);
  dv.setUint8(0, WIRE_MAGIC);
  dv.setUint8(1, MSG_PING);
  dv.setUint16(2, seq & 0xffff, true);
  dv.setBigUint64(4, clientTsUs, true);
  return out;
}

export function encodeTouchFallback(
  action: number,
  nx: number,
  ny: number,
  slot: number,
  keyValue: number,
  timestampMs: bigint
): Uint8Array {
  const out = new Uint8Array(22);
  const dv = new DataView(out.buffer);
  const cx = Math.max(0, Math.min(1, nx));
  const cy = Math.max(0, Math.min(1, ny));
  dv.setUint8(0, WIRE_MAGIC);
  dv.setUint8(1, MSG_TOUCH);
  dv.setUint8(2, 0);
  dv.setUint8(3, 18);
  dv.setUint16(4, action & 0xffff, true);
  dv.setUint16(6, Math.round(cx * 10000), true);
  dv.setUint16(8, Math.round(cy * 10000), true);
  dv.setUint16(10, slot & 0xffff, true);
  dv.setUint16(12, keyValue & 0xffff, true);
  dv.setBigUint64(14, timestampMs, true);
  return out;
}

export function normalizeBridgeUrl(input: string): string {
  const raw = input.trim();
  if (!raw) return '';
  if (/^wss?:\/\//i.test(raw)) {
    try {
      const u = new URL(raw);
      if (!u.pathname || u.pathname === '/') {
        u.pathname = '/ws';
      }
      return u.toString();
    } catch {
      return raw;
    }
  }
  if (/^https?:\/\//i.test(raw)) {
    try {
      const u = new URL(raw);
      u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:';
      if (!u.pathname || u.pathname === '/') {
        u.pathname = '/ws';
      }
      return u.toString();
    } catch {
      return raw;
    }
  }
  const stripped = raw.replace(/\/+$/, '');
  if (stripped.includes('/')) {
    return `ws://${stripped}`;
  }
  return `ws://${stripped}/ws`;
}

export function formatBridgeDisplay(wsUrl: string): string {
  try {
    const u = new URL(wsUrl);
    if (u.protocol === 'ws:' && (u.pathname === '/ws' || u.pathname === '/')) {
      return u.host;
    }
    return wsUrl;
  } catch {
    return wsUrl;
  }
}

export function isValidClientHost(value: string): boolean {
  const trimmed = value.trim();
  if (!trimmed) return true;
  if (/[\s/\\]/.test(trimmed)) return false;

  // IPv4 check
  if (/^\d+(\.\d+){3}$/.test(trimmed)) {
    const parts = trimmed.split('.');
    return parts.every((p) => {
      if (p.length > 3) return false;
      const n = Number(p);
      return Number.isInteger(n) && n >= 0 && n <= 255;
    });
  }

  // Reject malformed dotted-numeric strings like "192.168.1" or "999.1.2.3"
  if (/^[\d.]+$/.test(trimmed)) {
    return false;
  }

  // IPv6 check (bare literal without brackets/port)
  if (trimmed.includes(':')) {
    // Reject host:port patterns (single colon with trailing digits)
    const colonCount = (trimmed.match(/:/g) || []).length;
    if (colonCount === 1) return false;
    return /^[0-9a-fA-F:]+$/.test(trimmed);
  }

  // Hostname / interface name
  return /^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$/.test(trimmed);
}

export function splitEndpoint(endpoint: string): { host: string; port: string } {
  const idx = endpoint.lastIndexOf(':');
  if (idx <= 0 || idx === endpoint.length - 1) {
    return { host: endpoint, port: '' };
  }
  return {
    host: endpoint.slice(0, idx),
    port: endpoint.slice(idx + 1),
  };
}

export function encodeRFC3986(value: string): string {
  return encodeURIComponent(value).replace(
    /[!'()*]/g,
    (ch) => '%' + ch.charCodeAt(0).toString(16).toUpperCase()
  );
}

export function buildOfficialQRPayload(
  ssid: string,
  password = '',
  auth = 'wpa2-psk',
  mac = '02:00:00:00:00:01',
  sn = 'ZEEHO-CAST'
): string {
  const cleanSsid = ssid.trim();
  if (!cleanSsid) return '';
  const cleanAuth = auth.trim() || 'wpa2-psk';
  const authLower = cleanAuth.toLowerCase();
  const effectivePwd =
    password || (authLower === 'open' || authLower === 'none' ? '' : '00000000');
  const cleanMac = mac.trim().toUpperCase() || '02:00:00:00:00:01';
  const cleanSn = sn.trim() || 'ZEEHO-CAST';

  return (
    'https://zhbackend.zeehoev.com/app_download/?modelid=49901' +
    `&sn=${encodeRFC3986(cleanSn)}` +
    '&action=9' +
    `&ssid=${encodeRFC3986(cleanSsid)}` +
    `&pwd=${encodeRFC3986(effectivePwd)}` +
    `&auth=${encodeRFC3986(cleanAuth)}` +
    `&mac=${encodeRFC3986(cleanMac)}` +
    `&name=${encodeRFC3986(cleanSsid)}`
  );
}
