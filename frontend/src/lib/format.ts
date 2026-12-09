/** 展示层格式化工具。全部纯函数，便于在组件里直接用于 {} 插值。 */

const pad = (n: number, w = 2): string => String(n).padStart(w, "0");

/** HH:MM:SS.mmm —— 日志行时间戳，毫秒对协议时序分析很关键，不能省。 */
export function clockMs(unixMs: number): string {
  if (!unixMs) return "--:--:--.---";
  const d = new Date(unixMs);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(
    d.getMilliseconds(),
    3
  )}`;
}

/** HH:MM:SS —— 用于 mDNS 发现时间等粗粒度场景。 */
export function clock(unixMs: number): string {
  if (!unixMs) return "--:--:--";
  const d = new Date(unixMs);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** 运行计时：H:MM:SS（不足 1 小时显示 MM:SS）。 */
export function uptime(ms: number): string {
  if (ms < 0) ms = 0;
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}

/** 步骤耗时：<1000ms 显示整数 ms，否则显示秒。 */
export function duration(ms: number): string {
  if (!ms) return "0ms";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 2 : 1)}s`;
  return uptime(ms);
}

const UNITS = ["B", "KB", "MB", "GB", "TB"];

/** 人类可读字节数，1024 进制。 */
export function bytes(n: number): string {
  if (!n || n < 0) return "0 B";
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${v < 10 && i > 0 ? v.toFixed(2) : v < 100 && i > 0 ? v.toFixed(1) : Math.round(v)} ${UNITS[i]}`;
}

/** 千分位整数。 */
export function int(n: number): string {
  if (n == null || Number.isNaN(n)) return "0";
  return Math.round(n).toLocaleString("en-US");
}

/** 保留 n 位小数，去掉尾随 0 之外的噪声。 */
export function fixed(n: number, digits = 1): string {
  if (n == null || Number.isNaN(n)) return "0";
  return n.toFixed(digits);
}

/** 码率：kbps 超过 1000 时切到 Mbps，避免大数字挤爆卡片。 */
export function kbps(v: number): { value: string; unit: string } {
  if (!v || v < 0) return { value: "0", unit: "kbps" };
  if (v >= 1000) return { value: (v / 1000).toFixed(2), unit: "Mbps" };
  return { value: v < 10 ? v.toFixed(1) : String(Math.round(v)), unit: "kbps" };
}

/** 0x 前缀的定宽十六进制，用于 xorKey / token 这类线协议字段。 */
export function hex32(n: number, width = 8): string {
  const v = Number(n) >>> 0;
  return `0x${v.toString(16).toUpperCase().padStart(width, "0")}`;
}

/** 解析用户输入的十进制或 0x 十六进制，失败返回 null。 */
export function parseIntish(raw: string): number | null {
  const s = raw.trim();
  if (s === "") return null;
  const v = /^0[xX]/.test(s) ? Number.parseInt(s.slice(2), 16) : Number(s);
  return Number.isFinite(v) ? v : null;
}

/** bitRate 这类 bps 字段的辅助读数。 */
export function bps(n: number): string {
  if (!n) return "0 bps";
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)} Mbps`;
  if (n >= 1000) return `${(n / 1000).toFixed(0)} kbps`;
  return `${n} bps`;
}
