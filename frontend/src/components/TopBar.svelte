<script lang="ts">
  import { createEventDispatcher, onDestroy } from "svelte";
  import type { session } from "../../wailsjs/go/models";
  import { emptySnapshot } from "../lib/api";
  import { uptime } from "../lib/format";
  import type { Segment } from "../lib/ui";
  import Badge from "./ui/Badge.svelte";
  import SegmentedControl from "./ui/SegmentedControl.svelte";

  export let config: session.Config;
  export let snapshot: session.Snapshot;
  /** 有请求在飞：禁掉启停按钮，避免重复提交。 */
  export let busy = false;

  const dispatch = createEventDispatcher<{
    variant: string;
    start: void;
    stop: void;
  }>();

  const VARIANTS: Segment[] = [
    { value: "mediaProject", label: "MediaProject", sub: "10921 · 10920", title: "03 速查里的默认端口组合" },
    { value: "rv", label: "RV", sub: "10711 · 10710", title: "projection-protocol §3.1 的 RV 端口组合" },
  ];

  // 运行计时：只在运行时开 tick，停下来就不再定时刷新。
  let now = Date.now();
  let timer: ReturnType<typeof setInterval> | null = null;

  $: running = snapshot.running;
  $: {
    if (running && timer == null) {
      timer = setInterval(() => (now = Date.now()), 250);
    } else if (!running && timer != null) {
      clearInterval(timer);
      timer = null;
    }
  }

  onDestroy(() => {
    if (timer != null) clearInterval(timer);
  });

  /** 这个窗口只跑车机模拟器，状态就看它一条。 */
  $: primary = snapshot.hu;
  $: roleError = snapshot.hu?.error || "";
  $: elapsed = snapshot.startedAt > 0 ? Math.max(0, now - snapshot.startedAt) : 0;

  $: statusTone = !running
    ? "pending"
    : snapshot.lastError || roleError
      ? "fail"
      : primary && (primary.phase === "streaming" || primary.phase === "pulling")
        ? "ok"
        : "active";

  $: statusText = !running
    ? "已停止"
    : statusTone === "fail"
      ? "异常"
      : statusTone === "ok"
        ? "出画中"
        : "握手中";

  const FALLBACK_PORTS = emptySnapshot().ports;
  $: ports = snapshot.ports || FALLBACK_PORTS;

  /**
   * 探针口顺延必须显眼，光写在日志里等于没说。
   * 配置口被占（最常见是上一个进程没退干净）会 +1 顺延最多 10 次，手机那边还按
   * 原端口探，结果就是「明明起来了却连不上」。所以这里显示实际 bind 到的端口，
   * 并在顺延时挂一个告警徽标，把手机侧该填的端口直接写出来。
   */
  $: probeActual = ports.probeActual || ports.probe;
  $: probeShifted = ports.probeShifted === true;
</script>

<header class="topbar">
  <div class="line1">
    <div class="brand">
      <div class="name mono">ZEEHO<span class="dotsep">·</span>CAST</div>
      <div class="tag">EasyConnection 投屏协议测试台</div>
    </div>

    <div class="divider" />

    <!-- 角色是固定的，不是待选项：这个窗口只当接收端。做成静态标识而不是禁用的
         选择器，免得看起来「现在切不了，停下来就能切」。 -->
    <div class="ctl">
      <span class="eyebrow">角色</span>
      <div
        class="role"
        title="扮演车机：监听探针 10930，从入站探针学到手机 IP 后主动连它的 PXC / Ctrl / Data 并用 114 拉流。手机模拟器与 loopback 自测在 CLI 里：zeeho-serve -role phone / go run ./cmd/loopback"
      >
        <span class="rmain">HU · 车机模拟器</span>
        <span class="rsub mono">接收真机 · 等手机来探</span>
      </div>
    </div>

    <div class="ctl">
      <span class="eyebrow">端口变体</span>
      <SegmentedControl
        options={VARIANTS}
        value={config.portVariant}
        disabled={running || busy}
        on:select={(e) => dispatch("variant", e.detail)}
      />
    </div>

    <span class="spacer" />

    <div class="status" data-tone={statusTone}>
      <span class="lamp" />
      <div class="stack">
        <div class="row">
          <strong>{statusText}</strong>
          <span class="clock mono">{running ? uptime(elapsed) : "--:--"}</span>
        </div>
        <div class="phase mono ell" title={primary?.detail || ""}>
          {#if primary}
            {primary.phase}{primary.detail ? ` · ${primary.detail}` : ""}
          {:else}
            idle · 车机模拟器未启动
          {/if}
        </div>
      </div>
    </div>

    <button
      class="run"
      class:stop={running}
      disabled={busy}
      on:click={() => dispatch(running ? "stop" : "start")}
    >
      {busy ? "···" : running ? "■ 停止" : "▶ 启动"}
    </button>
  </div>

  <div class="line2">
    <span class="eyebrow">生效端口</span>
    <span
      class="chip mono"
      class:shift={probeShifted}
      title={probeShifted
        ? `配置的 ${ports.probe} 被占用（多半是上一个进程没退干净），已顺延到 ${probeActual}；手机侧必须改填 ${probeActual}，否则探不到`
        : "车机侧监听，一次性探针握手"}
    >
      probe <b>{probeActual}</b>
    </span>
    {#if probeShifted}
      <Badge
        tone="active"
        solid
        text={`探针口顺延 ${ports.probe} → ${probeActual}`}
        title={`配置口 ${ports.probe} 被别的进程占着。用 lsof -nP -iTCP:${ports.probe} -sTCP:LISTEN 看是谁，或把手机侧的端口改成 ${probeActual}`}
      />
    {/if}
    <span class="chip mono" title="PXC C2P + P2C，手机侧监听">PXC <b>{ports.pxc}</b></span>
    <span class="chip mono" title="命令通道，手机侧监听">{ports.ctrlName} <b>{ports.ctrl}</b></span>
    <span class="chip mono" title="码流通道，手机侧监听">{ports.dataName} <b>{ports.data}</b></span>
    <Badge tone="neutral" text={ports.variant} title="当前端口变体" />
    {#if running}
      <Badge tone="accent" text="配置已锁定" title="运行中不能改配置，停止后可编辑" />
    {/if}
    <span class="spacer" />
    {#if snapshot.lastError}
      <span class="err mono sel ell" title={snapshot.lastError}>⚠ {snapshot.lastError}</span>
    {:else if roleError}
      <span class="err mono sel ell" title={roleError}>⚠ {roleError}</span>
    {/if}
  </div>
</header>

<style>
  .topbar {
    display: flex;
    flex-direction: column;
    background: linear-gradient(180deg, #10141c 0%, #0c0f15 100%);
    border-bottom: 1px solid var(--line-strong);
  }

  .line1 {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 7px 12px;
    min-height: 46px;
  }

  .line2 {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 12px 4px;
    border-top: 1px solid var(--line-soft);
    background: rgba(0, 0, 0, 0.25);
    min-height: 22px;
  }

  .brand {
    display: flex;
    flex-direction: column;
    gap: 0;
    flex: 0 0 auto;
  }

  .name {
    font-size: 14px;
    font-weight: 700;
    letter-spacing: 0.06em;
    color: var(--fg);
    line-height: 1.1;
  }

  .dotsep {
    color: var(--accent);
    margin: 0 2px;
  }

  .tag {
    font-size: 9px;
    color: var(--fg-mute);
    letter-spacing: 0.02em;
  }

  .divider {
    width: 1px;
    height: 26px;
    background: var(--line-strong);
    flex: 0 0 auto;
  }

  .ctl {
    display: flex;
    flex-direction: column;
    gap: 2px;
    flex: 0 0 auto;
  }

  /* 静态角色标识：与 SegmentedControl 同一套盒子尺寸，但没有可点的暗示 */
  .role {
    display: flex;
    flex-direction: column;
    padding: 4px 10px;
    border: 1px solid var(--line);
    border-left: 2px solid var(--accent);
    border-radius: 4px;
    background: var(--bg-input);
    line-height: 1.3;
  }

  .rmain {
    font-size: 11px;
    font-weight: 600;
    color: var(--fg);
    white-space: nowrap;
  }

  .rsub {
    font-size: 9px;
    color: var(--fg-mute);
    white-space: nowrap;
  }

  .status {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 3px 9px 3px 8px;
    border: 1px solid var(--line);
    border-radius: 4px;
    background: var(--bg-input);
    min-width: 190px;
    max-width: 300px;
    flex: 0 1 auto;
  }

  .status .stack {
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 0;
  }

  .status strong {
    font-size: 11px;
    font-weight: 600;
    white-space: nowrap;
  }

  .clock {
    font-size: 11px;
    color: var(--fg-dim);
  }

  .phase {
    font-size: 9px;
    color: var(--fg-mute);
  }

  .lamp {
    width: 9px;
    height: 9px;
    border-radius: 50%;
    flex: 0 0 auto;
    background: var(--pending);
  }

  .status[data-tone="pending"] .lamp {
    background: transparent;
    border: 1px solid var(--pending);
  }
  .status[data-tone="pending"] strong {
    color: var(--fg-mute);
  }

  .status[data-tone="active"] {
    border-color: rgba(240, 180, 41, 0.4);
  }
  .status[data-tone="active"] .lamp {
    background: var(--active);
    box-shadow: 0 0 7px rgba(240, 180, 41, 0.65);
    animation: pulse 1.1s ease-in-out infinite;
  }
  .status[data-tone="active"] strong {
    color: var(--active);
  }

  .status[data-tone="ok"] {
    border-color: rgba(53, 208, 127, 0.4);
  }
  .status[data-tone="ok"] .lamp {
    background: var(--ok);
    box-shadow: 0 0 7px rgba(53, 208, 127, 0.65);
  }
  .status[data-tone="ok"] strong {
    color: var(--ok);
  }

  .status[data-tone="fail"] {
    border-color: rgba(255, 84, 112, 0.45);
    background: var(--fail-wash);
  }
  .status[data-tone="fail"] .lamp {
    background: var(--fail);
    box-shadow: 0 0 7px rgba(255, 84, 112, 0.7);
  }
  .status[data-tone="fail"] strong {
    color: var(--fail);
  }

  @keyframes pulse {
    0%,
    100% {
      opacity: 1;
    }
    50% {
      opacity: 0.4;
    }
  }

  .run {
    flex: 0 0 auto;
    min-width: 96px;
    height: 32px;
    font-size: 13px;
    font-weight: 700;
    letter-spacing: 0.04em;
    color: #021317;
    background: var(--accent);
    border-color: var(--accent);
    border-radius: 4px;
  }

  .run:hover:not(:disabled) {
    background: #4de3f7;
    border-color: #4de3f7;
    color: #021317;
  }

  .run.stop {
    color: #1d0409;
    background: var(--fail);
    border-color: var(--fail);
  }

  .run.stop:hover:not(:disabled) {
    background: #ff7189;
    border-color: #ff7189;
    color: #1d0409;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 10px;
    color: var(--fg-mute);
    padding: 1px 6px;
    border: 1px solid var(--line);
    border-radius: 2px;
    background: rgba(255, 255, 255, 0.015);
    white-space: nowrap;
  }

  .chip b {
    color: var(--fg-dim);
    font-weight: 600;
  }

  .chip.shift {
    border-color: rgba(240, 180, 41, 0.45);
    background: var(--active-wash);
  }

  .chip.shift b {
    color: var(--active);
  }

  .err {
    font-size: 10px;
    color: var(--fail);
    max-width: 52%;
  }

  @media (max-width: 1320px) {
    .tag {
      display: none;
    }
    .line1 {
      gap: 9px;
    }
  }
</style>
