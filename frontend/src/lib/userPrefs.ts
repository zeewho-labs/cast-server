import type { PlatformId } from './bridgeInstall';
import {
  USER_PREFS_STORAGE_KEY,
  WIFI_SSID_STORAGE_KEY,
  type CastMode,
} from './protocol';

export type LogFilter = 'all' | 'warn' | 'err';

export interface UserPrefs {
  mode?: CastMode;
  platformId?: PlatformId;
  clientIp?: string;
  dialBind?: string;
  wifiSsid?: string;
  wifiPassword?: string;
  probePort?: number;
  maxStreamMb?: number;
  logFilter?: LogFilter;
}

const VALID_MODES = new Set<CastMode>(['hu', 'loopback', 'demo']);
const VALID_PLATFORMS = new Set<PlatformId>([
  'mac-arm64',
  'mac-x64',
  'win-x64',
  'linux-x64',
]);
const VALID_LOG_FILTERS = new Set<LogFilter>(['all', 'warn', 'err']);

function sanitizePrefs(raw: unknown): UserPrefs {
  if (!raw || typeof raw !== 'object') return {};
  const obj = raw as Record<string, unknown>;
  const out: UserPrefs = {};

  if (typeof obj.mode === 'string' && VALID_MODES.has(obj.mode as CastMode)) {
    out.mode = obj.mode as CastMode;
  }
  if (
    typeof obj.platformId === 'string' &&
    VALID_PLATFORMS.has(obj.platformId as PlatformId)
  ) {
    out.platformId = obj.platformId as PlatformId;
  }
  if (typeof obj.clientIp === 'string' && obj.clientIp.length > 0) {
    out.clientIp = obj.clientIp;
  }
  if (typeof obj.dialBind === 'string' && obj.dialBind.trim().length > 0) {
    out.dialBind = obj.dialBind.trim();
  }
  if (typeof obj.wifiSsid === 'string' && obj.wifiSsid.length > 0) {
    out.wifiSsid = obj.wifiSsid;
  }
  if (typeof obj.wifiPassword === 'string' && obj.wifiPassword.length > 0) {
    out.wifiPassword = obj.wifiPassword;
  }
  if (
    typeof obj.probePort === 'number' &&
    Number.isInteger(obj.probePort) &&
    obj.probePort >= 1 &&
    obj.probePort <= 65535
  ) {
    out.probePort = obj.probePort;
  }
  if (
    typeof obj.maxStreamMb === 'number' &&
    Number.isInteger(obj.maxStreamMb) &&
    obj.maxStreamMb >= 0 &&
    obj.maxStreamMb <= 100000
  ) {
    out.maxStreamMb = obj.maxStreamMb;
  }
  if (
    typeof obj.logFilter === 'string' &&
    VALID_LOG_FILTERS.has(obj.logFilter as LogFilter)
  ) {
    out.logFilter = obj.logFilter as LogFilter;
  }
  return out;
}

export function loadUserPrefs(): UserPrefs {
  if (typeof window === 'undefined') return {};
  let prefs: UserPrefs = {};
  try {
    const raw = window.localStorage.getItem(USER_PREFS_STORAGE_KEY);
    if (raw) {
      prefs = sanitizePrefs(JSON.parse(raw));
    }
  } catch {
    prefs = {};
  }

  // Backwards-compatible migration from legacy WIFI_SSID_STORAGE_KEY
  if (prefs.wifiSsid === undefined) {
    try {
      const legacySsid = window.localStorage.getItem(WIFI_SSID_STORAGE_KEY);
      if (legacySsid && legacySsid.trim().length > 0) {
        prefs.wifiSsid = legacySsid.trim();
      }
    } catch {
      // ignore storage errors
    }
  }

  return prefs;
}

export function saveUserPrefs(prefs: UserPrefs): UserPrefs {
  const clean = sanitizePrefs(prefs);
  if (typeof window === 'undefined') return clean;
  try {
    if (Object.keys(clean).length === 0) {
      window.localStorage.removeItem(USER_PREFS_STORAGE_KEY);
    } else {
      window.localStorage.setItem(USER_PREFS_STORAGE_KEY, JSON.stringify(clean));
    }
    if (clean.wifiSsid && clean.wifiSsid.trim().length > 0) {
      window.localStorage.setItem(WIFI_SSID_STORAGE_KEY, clean.wifiSsid.trim());
    } else {
      window.localStorage.removeItem(WIFI_SSID_STORAGE_KEY);
    }
  } catch {
    // ignore storage errors
  }
  return clean;
}

export function patchUserPrefs(patch: Partial<UserPrefs>): UserPrefs {
  const current = loadUserPrefs();
  const next: UserPrefs = { ...current };
  for (const key of Object.keys(patch) as (keyof UserPrefs)[]) {
    const val = patch[key];
    if (val === undefined || val === '') {
      delete next[key];
    } else {
      (next as Record<string, unknown>)[key] = val;
    }
  }
  return saveUserPrefs(next);
}
