/** 全局 svelte store：配置 / 快照 / 日志环形缓冲 / 过滤器 / toast。 */
import { writable, type Readable, type Writable } from "svelte/store";
import type { media, obs, session } from "../../wailsjs/go/models";
import { emptySnapshot } from "./api";

/** 前端保留的日志上限。后端缓冲 4000，这里只留 2000：更老的对联调没意义。 */
export const MAX_LOGS = 2000;

export const LEVELS = ["debug", "info", "warn", "error"] as const;
export type LogLevel = (typeof LEVELS)[number];

/**
 * 与后端 obs.Tag* 常量对应，但只列车机角色会写出来的那些：obs.TagPhone 只有
 * `internal/phone` 在用，GUI 不跑那个角色，留着就是一个永远筛不出东西的按钮。
 * `matches()` 对不在表里的 tag/role 一律放行，所以真冒出一条也不会被吞掉。
 */
export const TAGS = ["SYS", "MDNS", "PROBE", "PXC", "CTRL", "DATA", "MEDIA", "TOUCH"] as const;
export type LogTag = (typeof TAGS)[number];

export const ROLES = ["hu", "sys"] as const;
export type LogRole = (typeof ROLES)[number];

export const ROLE_LABEL: Record<string, string> = {
  hu: "车机",
  sys: "系统",
};

// ---- 配置与快照 ----

export const config: Writable<session.Config | null> = writable(null);
export const snapshot: Writable<session.Snapshot> = writable(emptySnapshot());
export const previewTools: Writable<media.PreviewTools | null> = writable(null);
export const interfaces: Writable<session.NetInterface[]> = writable([]);
export const mdnsResults: Writable<session.MDNSRecord[]> = writable([]);

// ---- 日志 ----

export interface LogState {
  items: obs.Record[];
  /** 因超出 MAX_LOGS 而丢弃的条数，UI 需要如实告知用户看到的不是全量。 */
  dropped: number;
}

export interface LogStore extends Readable<LogState> {
  /** 追加一批（对应一次 cast:log 事件），整批只触发一次 store 通知。 */
  append(batch: obs.Record[] | null | undefined): void;
  /** 用历史记录整体替换，首屏回填用。 */
  replace(batch: obs.Record[] | null | undefined): void;
  clear(): void;
}

function createLogStore(): LogStore {
  // items 保存在闭包里，避免每条日志都走一次 store.update 的订阅者广播。
  let items: obs.Record[] = [];
  let dropped = 0;
  const inner = writable<LogState>({ items, dropped });

  const flush = () => inner.set({ items, dropped });

  const trim = () => {
    if (items.length > MAX_LOGS) {
      dropped += items.length - MAX_LOGS;
      items = items.slice(items.length - MAX_LOGS);
    }
  };

  return {
    subscribe: inner.subscribe,
    append(batch) {
      if (!batch || batch.length === 0) return;
      // concat 而非 push：换新数组引用才能让下游 $: 依赖重算。
      items = items.concat(batch);
      trim();
      flush();
    },
    replace(batch) {
      items = batch ? batch.slice() : [];
      dropped = 0;
      trim();
      flush();
    },
    clear() {
      items = [];
      dropped = 0;
      flush();
    },
  };
}

export const logs = createLogStore();

// ---- 日志过滤器 ----

export interface LogFilters {
  levels: Record<string, boolean>;
  tags: Record<string, boolean>;
  roles: Record<string, boolean>;
  keyword: string;
  showHex: boolean;
  autoScroll: boolean;
}

const allOn = (keys: readonly string[]): Record<string, boolean> =>
  keys.reduce<Record<string, boolean>>((acc, k) => ((acc[k] = true), acc), {});

export function defaultFilters(): LogFilters {
  return {
    levels: allOn(LEVELS),
    tags: allOn(TAGS),
    roles: allOn(ROLES),
    keyword: "",
    showHex: true,
    autoScroll: true,
  };
}

export const filters: Writable<LogFilters> = writable(defaultFilters());

/** 单条日志是否通过过滤。keyword 同时匹配 msg 与 hex，大小写不敏感。 */
export function matches(rec: obs.Record, f: LogFilters, needle: string): boolean {
  if (f.levels[rec.level] === false) return false;
  if (f.tags[rec.tag] === false) return false;
  if (f.roles[rec.role] === false) return false;
  if (needle) {
    const inMsg = rec.msg != null && rec.msg.toLowerCase().indexOf(needle) >= 0;
    const inHex = rec.hex != null && rec.hex.toLowerCase().indexOf(needle) >= 0;
    if (!inMsg && !inHex) return false;
  }
  return true;
}

// ---- Toast ----

export type ToastKind = "error" | "ok" | "info";

export interface Toast {
  id: number;
  kind: ToastKind;
  text: string;
}

let toastSeq = 0;

export const toasts: Writable<Toast[]> = writable([]);

export function dismissToast(id: number): void {
  toasts.update((list) => list.filter((t) => t.id !== id));
}

/** 弹一条提示。错误停留更久，因为里面通常有需要抄下来的后端报错。 */
export function toast(kind: ToastKind, text: string): void {
  const id = ++toastSeq;
  toasts.update((list) => {
    const next = list.concat({ id, kind, text });
    return next.length > 4 ? next.slice(next.length - 4) : next;
  });
  const ttl = kind === "error" ? 9000 : 2600;
  setTimeout(() => dismissToast(id), ttl);
}
