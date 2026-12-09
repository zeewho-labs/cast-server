/**
 * 对 wailsjs 绑定的薄封装：
 *  1. 把后端 error（Go 侧是字符串）统一成 Error(message)，调用方只需 catch 一种形状；
 *  2. 兜住「不在 Wails 运行时里」的同步抛错（window.go 不存在），避免白屏。
 * 绑定本身不改，这里只做转译。
 */
import {
  ApplyPortVariant as rawApplyPortVariant,
  BrowseMDNS as rawBrowseMDNS,
  ClearLogs as rawClearLogs,
  DefaultConfig as rawDefaultConfig,
  DetectPreviewTools as rawDetectPreviewTools,
  ForgetPhones as rawForgetPhones,
  GetConfig as rawGetConfig,
  GetGatewayScan as rawGetGatewayScan,
  GetLogHistory as rawGetLogHistory,
  GetPhoneAddr as rawGetPhoneAddr,
  GetSnapshot as rawGetSnapshot,
  ListGatewayCandidates as rawListGatewayCandidates,
  ListInterfaces as rawListInterfaces,
  PreviewStream as rawPreviewStream,
  ProbeGateways as rawProbeGateways,
  RevealStream as rawRevealStream,
  SendKey as rawSendKey,
  SendTap as rawSendTap,
  SendTouch as rawSendTouch,
  SetAutoProbeGateway as rawSetAutoProbeGateway,
  Start as rawStart,
  Stop as rawStop,
  StreamPath as rawStreamPath,
  UpdateConfig as rawUpdateConfig,
} from "../../wailsjs/go/main/App";
import { session } from "../../wailsjs/go/models";
import type { media, obs } from "../../wailsjs/go/models";

/** 端口变体标识，与后端 protocol.PortVariant 对齐。 */
export type PortVariant = "mediaProject" | "rv";
/**
 * 运行角色，与后端 session.Mode 对齐。后端三个角色都还在（loopback 自测与
 * `zeeho-serve -role phone` 都依赖），GUI 只暴露 hu。
 */
export type Mode = "hu" | "phone" | "loopback";
/** 触摸动作，与后端 engine.SendTouch 接受的字符串对齐。 */
export type TouchAction = "down" | "up" | "move";

/** 把任意 reject 值转成可直接显示的中文/原文错误串。 */
export function errText(e: unknown): string {
  if (e == null) return "未知错误";
  if (typeof e === "string") return e;
  if (e instanceof Error) return e.message || String(e);
  if (typeof e === "object") {
    const msg = (e as { message?: unknown }).message;
    if (typeof msg === "string" && msg) return msg;
    try {
      return JSON.stringify(e);
    } catch {
      return String(e);
    }
  }
  return String(e);
}

const NO_RUNTIME =
  "后端未就绪：window.go 不存在。请用 `wails dev` / 打包后的应用打开，而不是直接访问 vite 端口。";

function isMissingRuntime(): boolean {
  if (typeof window === "undefined") return true;
  return (window as unknown as Record<string, unknown>)["go"] == null;
}

/** 统一入口：同步抛错与异步 reject 都归一成 Error。 */
async function call<T>(fn: () => Promise<T>): Promise<T> {
  if (isMissingRuntime()) throw new Error(NO_RUNTIME);
  try {
    return await fn();
  } catch (e) {
    throw new Error(errText(e));
  }
}

export const api = {
  defaultConfig: (): Promise<session.Config> => call(() => rawDefaultConfig()),
  getConfig: (): Promise<session.Config> => call(() => rawGetConfig()),
  updateConfig: (cfg: session.Config): Promise<session.Config> =>
    call(() => rawUpdateConfig(cfg)),
  applyPortVariant: (variant: PortVariant): Promise<session.Config> =>
    call(() => rawApplyPortVariant(variant)),

  start: (): Promise<void> => call(() => rawStart()),
  stop: (): Promise<void> => call(() => rawStop()),

  getSnapshot: (): Promise<session.Snapshot> => call(() => rawGetSnapshot()),
  getLogHistory: (): Promise<obs.Record[]> => call(() => rawGetLogHistory()),
  clearLogs: (): Promise<void> => call(() => rawClearLogs()),

  sendTouch: (action: TouchAction, x: number, y: number): Promise<void> =>
    call(() => rawSendTouch(action, Math.round(x), Math.round(y))),
  sendTap: (x: number, y: number): Promise<void> =>
    call(() => rawSendTap(Math.round(x), Math.round(y))),
  sendKey: (keyValue: number): Promise<void> => call(() => rawSendKey(keyValue)),

  browseMDNS: (timeoutMs = 3000): Promise<session.MDNSRecord[]> =>
    call(() => rawBrowseMDNS(timeoutMs)),
  listInterfaces: (): Promise<session.NetInterface[]> => call(() => rawListInterfaces()),

  probeGateways: (): Promise<session.GatewayScan> => call(() => rawProbeGateways()),
  getGatewayScan: (): Promise<session.GatewayScan> => call(() => rawGetGatewayScan()),
  listGatewayCandidates: (): Promise<session.ProbeCandidate[]> =>
    call(() => rawListGatewayCandidates()),
  setAutoProbeGateway: (enabled: boolean): Promise<session.Config> =>
    call(() => rawSetAutoProbeGateway(enabled)),

  getPhoneAddr: (): Promise<session.PhoneAddrState> => call(() => rawGetPhoneAddr()),
  forgetPhones: (): Promise<session.PhoneAddrState> => call(() => rawForgetPhones()),

  detectPreviewTools: (): Promise<media.PreviewTools> => call(() => rawDetectPreviewTools()),
  previewStream: (): Promise<void> => call(() => rawPreviewStream()),
  revealStream: (): Promise<void> => call(() => rawRevealStream()),
  streamPath: (): Promise<string> => call(() => rawStreamPath()),
};

/**
 * 首屏与停止后需要一个结构完整的 Snapshot 占位，否则模板里到处要写 ?.。
 * 用生成的 createFrom 构造，字段名跟着后端走，不会漂。
 * 默认角色跟着 GUI 出厂值走 hu，免得首屏那一瞬间显示的是另一个角色。
 */
export function emptySnapshot(mode: Mode = "hu"): session.Snapshot {
  return session.Snapshot.createFrom({
    running: false,
    mode,
    startedAt: 0,
    lastError: "",
    discovery: [],
    stats: {
      frames: 0,
      bytes: 0,
      idrCount: 0,
      spsCount: 0,
      ppsCount: 0,
      nonAnnexB: 0,
      emptyResponses: 0,
      timeouts: 0,
      pulls: 0,
      fps: 0,
      bitrateKbps: 0,
      avgBitrateKbps: 0,
      firstFrameMs: 0,
      lastFrameBytes: 0,
      maxFrameBytes: 0,
      elapsedMs: 0,
      sawSps: false,
      sawPps: false,
      sawIdr: false,
      nalTypes: [],
      streamPath: "",
      streamBytes: 0,
    },
    ports: {
      variant: "mediaProject",
      probe: 10930,
      probeActual: 10930,
      probeShifted: false,
      pxc: 10922,
      ctrl: 10921,
      data: 10920,
      ctrlName: "Mirror Ctrl",
      dataName: "Mirror Data",
    },
    gateway: emptyGatewayScan(),
    phoneAddr: emptyPhoneAddr(),
  });
}

/** 首屏占位：车机还没跑起来时也要能显示「等待探针」。 */
export function emptyPhoneAddr(): session.PhoneAddrState {
  return session.PhoneAddrState.createFrom({
    effective: "",
    source: "pending",
    policy: "learnFirst",
    manual: "",
    learned: [],
    note: "",
  });
}

/** 手机地址来源 → 中文标签，与后端 PhoneAddrSource.Label 一致。 */
export const ADDR_SOURCE_LABEL: Record<string, string> = {
  learned: "自动学习",
  manual: "手动填写",
  pending: "等待探针",
};

/** 地址策略 → 中文标签，与后端 PhoneAddrPolicy.Label 一致。 */
export const ADDR_POLICY_LABEL: Record<string, string> = {
  learnFirst: "自动学习优先",
  manualFirst: "手填优先",
  learnOnly: "仅自动学习",
  manualOnly: "仅手填",
};

/** 首屏还没探过时的占位，字段齐全，模板里不用到处判空。 */
export function emptyGatewayScan(): session.GatewayScan {
  return session.GatewayScan.createFrom({
    running: false,
    at: 0,
    durationMs: 0,
    portFrom: 10930,
    portTo: 10939,
    timeoutMs: 600,
    ssid: "",
    ssidState: "unavailable",
    results: [],
    hits: 0,
    selfHits: 0,
    error: "",
    hint: "",
    trigger: "",
  });
}

/** 候选来源 → 中文标签，与后端 CandidateSource.Label 保持一致。 */
export const SOURCE_LABEL: Record<string, string> = {
  defaultRoute: "默认路由",
  subnetGuess: "网段推断",
  known: "已知值",
  manual: "手动填写",
};

export function sourceLabel(source: string): string {
  return SOURCE_LABEL[source] || source;
}

/** 常用按键回注（Android KeyEvent 值）。 */
export const KEYS: { label: string; value: number; hint: string }[] = [
  { label: "HOME", value: 3, hint: "KEYCODE_HOME = 3" },
  { label: "BACK", value: 4, hint: "KEYCODE_BACK = 4" },
  { label: "◀ LEFT", value: 21, hint: "KEYCODE_DPAD_LEFT = 21" },
  { label: "RIGHT ▶", value: 22, hint: "KEYCODE_DPAD_RIGHT = 22" },
  { label: "PLAY", value: 85, hint: "KEYCODE_MEDIA_PLAY_PAUSE = 85" },
  { label: "NEXT", value: 87, hint: "KEYCODE_MEDIA_NEXT = 87" },
  { label: "PREV", value: 88, hint: "KEYCODE_MEDIA_PREVIOUS = 88" },
];
