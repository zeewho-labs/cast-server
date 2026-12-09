<script lang="ts">
  import type { session } from "../../wailsjs/go/models";
  import { KEYS, api, errText } from "../lib/api";
  import { toast } from "../lib/store";
  import Badge from "./ui/Badge.svelte";
  import Panel from "./ui/Panel.svelte";
  import Toggle from "./ui/Toggle.svelte";

  export let config: session.Config;
  export let snapshot: session.Snapshot;

  /** 后端 SendTouch 只在 hu 角色存在时可用；Mirror Ctrl 没建立则会被 reject。 */
  $: huState = snapshot.hu;
  $: ctrlOk = (huState?.steps || []).some((s) => s.key === "ctrl" && s.status === "ok");
  $: enabled = snapshot.running && !!huState;
  $: ready = enabled && ctrlOk;

  $: width = config.width > 0 ? config.width : 1024;
  $: height = config.height > 0 ? config.height : 600;

  let lastX = -1;
  let lastY = -1;
  let lastMsg = "";
  let lastErr = "";
  /** 拖拽回注：按下发 down、移动发 move、松开发 up；关掉则点击直接走 SendTap。 */
  let dragMode = false;
  let dragging = false;
  let moveThrottle = 0;

  const clamp = (v: number, hi: number) => (v < 0 ? 0 : v > hi ? hi : v);

  /** 屏幕坐标 → 像素坐标。后端再按 value*10000/dimension 归一化。 */
  function toPixels(e: { clientX: number; clientY: number }, el: HTMLElement) {
    const r = el.getBoundingClientRect();
    const x = clamp(Math.round(((e.clientX - r.left) / r.width) * width), width);
    const y = clamp(Math.round(((e.clientY - r.top) / r.height) * height), height);
    return { x, y };
  }

  const norm = (v: number, dim: number) => (dim > 0 ? Math.floor((v * 10000) / dim) : 0);

  async function run(label: string, fn: () => Promise<void>) {
    try {
      await fn();
      lastMsg = label;
      lastErr = "";
    } catch (e) {
      lastErr = `${label} 失败：${errText(e)}`;
      toast("error", lastErr);
    }
  }

  function onPointerDown(e: PointerEvent) {
    if (!enabled) return;
    const el = e.currentTarget as HTMLElement;
    const { x, y } = toPixels(e, el);
    lastX = x;
    lastY = y;
    if (!dragMode) {
      void run(`SendTap(${x}, ${y})`, () => api.sendTap(x, y));
      return;
    }
    dragging = true;
    el.setPointerCapture(e.pointerId);
    void run(`down(${x}, ${y})`, () => api.sendTouch("down", x, y));
  }

  function onPointerMove(e: PointerEvent) {
    if (!enabled || !dragMode || !dragging) return;
    // 拖拽时限流到 ~60 次/秒，不然一次拖动能刷出上百条 TOUCH 日志
    const t = e.timeStamp;
    if (t - moveThrottle < 16) return;
    moveThrottle = t;
    const { x, y } = toPixels(e, e.currentTarget as HTMLElement);
    lastX = x;
    lastY = y;
    void run(`move(${x}, ${y})`, () => api.sendTouch("move", x, y));
  }

  function onPointerUp(e: PointerEvent) {
    if (!enabled || !dragMode || !dragging) return;
    dragging = false;
    const { x, y } = toPixels(e, e.currentTarget as HTMLElement);
    lastX = x;
    lastY = y;
    void run(`up(${x}, ${y})`, () => api.sendTouch("up", x, y));
  }

  const sendKey = (label: string, value: number) =>
    run(`SendKey(${value}) ${label}`, () => api.sendKey(value));
</script>

<Panel title="触控回注" sub={`${width}×${height} 等比映射`} accent={ready ? "ok" : "none"}>
  <svelte:fragment slot="actions">
    <Toggle
      checked={dragMode}
      disabled={!enabled}
      label="拖拽模式"
      title="开：按下/移动/松开分别发 down / move / up。关：点击发 SendTap（down+up）"
      on:change={(e) => (dragMode = e.detail)}
    />
  </svelte:fragment>

  <div class="stack">
    {#if !enabled}
      <p class="gate">
        需要<b>车机模拟器处于 Mirror Ctrl 已建立状态</b>。
        {#if !snapshot.running}
          当前未运行 —— 请先启动。
        {:else}
          已在运行但快照里还没有车机状态，稍等一下或看日志里的启动失败原因。
        {/if}
      </p>
    {:else if !ctrlOk}
      <p class="gate warnish">
        车机已启动但 Mirror Ctrl 还没建立（时序里 <span class="mono">ctrl</span> 步骤未 ok），
        现在点击后端会 reject。可以点着试，失败原因会显示在下方。
      </p>
    {/if}

    <div class="screenwrap">
      <div
        class="screen"
        class:live={ready}
        class:off={!enabled}
        style="aspect-ratio:{width} / {height}"
        title={enabled ? "点击回注触摸" : "未就绪"}
        on:pointerdown={onPointerDown}
        on:pointermove={onPointerMove}
        on:pointerup={onPointerUp}
        on:pointercancel={onPointerUp}
      >
        <span class="cross v" />
        <span class="cross h" />
        <span class="corner tl" />
        <span class="corner tr" />
        <span class="corner bl" />
        <span class="corner br" />
        <span class="res mono">{width}×{height}</span>
        {#if lastX >= 0}
          <span
            class="marker"
            style="left:{(lastX / width) * 100}%;top:{(lastY / height) * 100}%"
          />
        {/if}
      </div>
    </div>

    <div class="coords">
      <span class="eyebrow">坐标</span>
      {#if lastX >= 0}
        <span class="mono big">{lastX}, {lastY}</span>
        <span class="hint mono" title="后端按 value × 10000 / dimension 归一化后上线">
          → norm {norm(lastX, width)}, {norm(lastY, height)}
        </span>
      {:else}
        <span class="hint">尚未点击</span>
      {/if}
      <span class="spacer" />
      <Badge
        tone={ready ? "ok" : enabled ? "active" : "neutral"}
        text={ready ? "可回注" : enabled ? "等 ctrl" : "不可用"}
      />
    </div>

    <div class="keys">
      <span class="eyebrow">按键</span>
      <div class="kgrid">
        {#each KEYS as k (k.value)}
          <button disabled={!enabled} title={k.hint} on:click={() => sendKey(k.label, k.value)}>
            <span class="klabel">{k.label}</span>
            <span class="kcode mono">{k.value}</span>
          </button>
        {/each}
      </div>
    </div>

    {#if lastErr}
      <p class="err mono sel">⚠ {lastErr}</p>
    {:else if lastMsg}
      <p class="ok mono">✓ {lastMsg}</p>
    {/if}
  </div>
</Panel>

<style>
  .stack {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .gate {
    margin: 0;
    padding: 5px 6px;
    font-size: 9.5px;
    line-height: 1.5;
    color: var(--fg-mute);
    background: rgba(255, 255, 255, 0.02);
    border: 1px solid var(--line);
    border-left: 2px solid var(--pending);
    border-radius: 2px;
  }

  .gate b {
    color: var(--fg-dim);
  }

  .gate.warnish {
    color: #d9b25f;
    border-left-color: var(--active);
    background: var(--active-wash);
  }

  .screenwrap {
    display: flex;
    justify-content: center;
  }

  /* 等比映射的点击区：靠 aspect-ratio 跟着 config.width/height 走，不写死像素 */
  .screen {
    position: relative;
    width: 100%;
    max-width: 340px;
    background: radial-gradient(circle at 50% 45%, #101720 0%, #0a0d12 100%);
    border: 1px solid var(--line-strong);
    border-radius: 3px;
    overflow: hidden;
    cursor: crosshair;
    touch-action: none;
  }

  .screen.off {
    cursor: not-allowed;
    opacity: 0.5;
  }

  .screen.live {
    border-color: rgba(34, 211, 238, 0.35);
    box-shadow: inset 0 0 22px rgba(34, 211, 238, 0.06);
  }

  .cross {
    position: absolute;
    background: rgba(255, 255, 255, 0.055);
  }

  .cross.v {
    left: 50%;
    top: 0;
    bottom: 0;
    width: 1px;
  }

  .cross.h {
    top: 50%;
    left: 0;
    right: 0;
    height: 1px;
  }

  .corner {
    position: absolute;
    width: 9px;
    height: 9px;
    border: 1px solid rgba(34, 211, 238, 0.32);
  }

  .corner.tl {
    top: 3px;
    left: 3px;
    border-right: none;
    border-bottom: none;
  }
  .corner.tr {
    top: 3px;
    right: 3px;
    border-left: none;
    border-bottom: none;
  }
  .corner.bl {
    bottom: 3px;
    left: 3px;
    border-right: none;
    border-top: none;
  }
  .corner.br {
    bottom: 3px;
    right: 3px;
    border-left: none;
    border-top: none;
  }

  .res {
    position: absolute;
    left: 50%;
    top: 50%;
    transform: translate(-50%, -50%);
    font-size: 10px;
    color: var(--fg-faint);
    pointer-events: none;
  }

  .marker {
    position: absolute;
    width: 9px;
    height: 9px;
    margin: -5px 0 0 -5px;
    border-radius: 50%;
    background: rgba(34, 211, 238, 0.28);
    border: 1px solid var(--accent);
    box-shadow: 0 0 8px rgba(34, 211, 238, 0.6);
    pointer-events: none;
  }

  .coords {
    display: flex;
    align-items: baseline;
    gap: 6px;
  }

  .big {
    font-size: 13px;
    font-weight: 600;
    color: var(--accent);
  }

  .keys {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .kgrid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(64px, 1fr));
    gap: 4px;
  }

  .kgrid button {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0;
    padding: 3px 4px;
    line-height: 1.25;
  }

  .klabel {
    font-size: 10px;
    font-weight: 600;
  }

  .kcode {
    font-size: 8.5px;
    color: var(--fg-faint);
  }

  .err {
    margin: 0;
    padding: 4px 6px;
    font-size: 9.5px;
    color: var(--fail);
    background: var(--fail-wash);
    border: 1px solid rgba(255, 84, 112, 0.32);
    border-radius: 2px;
    word-break: break-word;
  }

  .ok {
    margin: 0;
    font-size: 9.5px;
    color: var(--ok);
  }
</style>
