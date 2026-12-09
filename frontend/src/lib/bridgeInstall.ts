export const RELEASE_BASE =
  'https://github.com/zeewho-labs/cast-server/releases/latest/download';
export const PAGES_BASE = 'https://zeewho-labs.github.io/cast-server';

export type PlatformId = 'mac-arm64' | 'mac-x64' | 'win-x64' | 'linux-x64';

export interface BridgePlatformTarget {
  id: PlatformId;
  label: string;
  filename: string;
  downloadUrl: string;
  command: string;
  prompt: '$' | '>';
}

const UNIX_CMD = `curl -fsSL ${PAGES_BASE}/install.sh | sh`;
const WIN_CMD = `irm ${PAGES_BASE}/install.ps1 | iex`;

export const BRIDGE_TARGETS: readonly BridgePlatformTarget[] = [
  {
    id: 'mac-arm64',
    label: 'Mac M',
    filename: 'zeeho-web-darwin-arm64',
    downloadUrl: `${RELEASE_BASE}/zeeho-web-darwin-arm64`,
    command: UNIX_CMD,
    prompt: '$',
  },
  {
    id: 'mac-x64',
    label: 'Mac x64',
    filename: 'zeeho-web-darwin-amd64',
    downloadUrl: `${RELEASE_BASE}/zeeho-web-darwin-amd64`,
    command: UNIX_CMD,
    prompt: '$',
  },
  {
    id: 'win-x64',
    label: 'Win',
    filename: 'zeeho-web-windows-amd64.exe',
    downloadUrl: `${RELEASE_BASE}/zeeho-web-windows-amd64.exe`,
    command: WIN_CMD,
    prompt: '>',
  },
  {
    id: 'linux-x64',
    label: 'Linux',
    filename: 'zeeho-web-linux-amd64',
    downloadUrl: `${RELEASE_BASE}/zeeho-web-linux-amd64`,
    command: UNIX_CMD,
    prompt: '$',
  },
];

export function getBridgeTarget(id: PlatformId): BridgePlatformTarget {
  return BRIDGE_TARGETS.find((t) => t.id === id) ?? BRIDGE_TARGETS[0];
}

interface NavigatorUADataLike {
  platform?: string;
  getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string }>;
}

function getUAData(): NavigatorUADataLike | undefined {
  if (typeof navigator === 'undefined') return undefined;
  return (navigator as Navigator & { userAgentData?: NavigatorUADataLike }).userAgentData;
}

export function detectDefaultPlatform(): PlatformId {
  if (typeof navigator === 'undefined') return 'mac-arm64';
  const uaData = getUAData();
  const raw = `${uaData?.platform || ''} ${navigator.platform || ''} ${navigator.userAgent || ''}`.toLowerCase();

  if (raw.includes('win')) return 'win-x64';
  if (raw.includes('mac')) return 'mac-arm64';
  if (raw.includes('linux') || raw.includes('x11')) return 'linux-x64';
  return 'mac-arm64';
}

export function refineMacPlatform(
  current: PlatformId,
  onRefine: (next: PlatformId) => void
): void {
  if (current !== 'mac-arm64') return;
  const uaData = getUAData();
  if (!uaData?.getHighEntropyValues) return;
  uaData
    .getHighEntropyValues(['architecture'])
    .then((vals) => {
      if (vals?.architecture && vals.architecture.toLowerCase() === 'x86') {
        onRefine('mac-x64');
      }
    })
    .catch(() => {
      // ignore UA hints rejection
    });
}

export async function copyTextToClipboard(text: string): Promise<void> {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    document.body.removeChild(ta);
  }
}
