<script lang="ts">
  import { onDestroy } from "svelte";
  import type { obs, session } from "../../wailsjs/go/models";
  import { duration } from "../lib/format";
  import Badge from "./ui/Badge.svelte";
  import Panel from "./ui/Panel.svelte";
  import StatusDot from "./ui/StatusDot.svelte";

  export let snapshot: session.Snapshot;

  type Status = "pending" | "active" | "ok" | "fail" | "skipped";

  /** 只有车机一条轨道：GUI 不跑手机模拟器，snapshot.phone 恒为 nil。 */
  const TRACK_HINT = "监听探针 → 主动连手机三口 → 114 拉流";
  $: state = snapshot.hu;
  $: steps = state?.steps || [];

  // active 步骤的 durationMs 后端还没写，只能前端按 startedAt 自己走秒。
  let now = Date.now();
  let timer: ReturnType<typeof setInterval> | null = null;

  $: hasActive = steps.some((s) => s.status === "active");
  $: {
    if (hasActive && timer == null) {
      timer = setInterval(() => (now = Date.now()), 200);
    } else if (!hasActive && timer != null) {
      clearInterval(timer);
      timer = null;
    }
  }

  onDestroy(() => {
    if (timer != null) clearInterval(timer);
  });

  const asStatus = (s: string): Status =>
    s === "ok" || s === "fail" || s === "active" || s === "skipped" ? s : "pending";

  /** 步骤右侧的耗时读数：pending 不显示，active 显示实时秒表。 */
  function stepTime(step: obs.Step, tick: number): string {
    const st = asStatus(step.status);
    if (st === "pending") return "";
    if (st === "active") {
      return step.startedAt > 0 ? `${duration(Math.max(0, tick - step.startedAt))}…` : "…";
    }
    if (st === "skipped") return "skip";
    return duration(step.durationMs);
  }

  interface Summary {
    ok: number;
    fail: number;
    skipped: number;
    total: number;
    sumMs: number;
  }

  function summarize(list: obs.Step[]): Summary {
    let ok = 0;
    let fail = 0;
    let skipped = 0;
    let sumMs = 0;
    for (const s of list) {
      const st = asStatus(s.status);
      if (st === "ok") ok += 1;
      else if (st === "fail") fail += 1;
      else if (st === "skipped") skipped += 1;
      sumMs += s.durationMs || 0;
    }
    return { ok, fail, skipped, total: list.length, sumMs };
  }

  $: sum = summarize(steps);
</script>

<Panel
  title="协议时序"
  sub="握手每一步的状态与耗时"
  accent={sum.fail > 0 ? "fail" : snapshot.running ? "active" : "none"}
>
  <svelte:fragment slot="actions">
    <span class="hint">失败步骤会展开 detail</span>
  </svelte:fragment>

  <div class="track">
    <div class="thead">
      <StatusDot
        status={state?.error ? "fail" : state?.running ? "active" : sum.ok > 0 ? "ok" : "pending"}
        size={7}
      />
      <span class="ttitle mono">HU · 车机模拟器</span>
      <span class="spacer" />
      {#if steps.length > 0}
        <span class="prog mono" title="已完成 / 总步数">
          {sum.ok}<span class="mute">/{sum.total}</span>
        </span>
        {#if sum.fail > 0}
          <Badge tone="fail" text={`fail ${sum.fail}`} />
        {/if}
        {#if sum.skipped > 0}
          <Badge tone="skip" text={`skip ${sum.skipped}`} title="按配置跳过的步骤" />
        {/if}
        <span class="total mono" title="所有已完成步骤的耗时之和">Σ {duration(sum.sumMs)}</span>
      {/if}
    </div>

    {#if steps.length === 0}
      <div class="empty">
        {state ? "尚无时序数据" : "未运行 · 启动后显示握手时序"}
        <div class="hint" style="margin-top:4px">{TRACK_HINT}</div>
      </div>
    {:else}
      <ol class="steps">
        {#each steps as step, i (step.key)}
          {@const st = asStatus(step.status)}
          <li class="step" data-status={st}>
            <div class="rail">
              <span class="idx mono">{String(i + 1).padStart(2, "0")}</span>
              <span class="line top" class:hidden={i === 0} />
              <StatusDot status={st} size={9} title={st} />
              <span class="line bot" class:hidden={i === steps.length - 1} />
            </div>
            <div class="content">
              <div class="labelrow">
                <span class="label mono" title={step.label}>{step.label}</span>
                <span class="dur mono" data-status={st}>{stepTime(step, now)}</span>
              </div>
              {#if step.detail}
                <div class="detail mono sel" class:open={st === "fail"} title={step.detail}>
                  {step.detail}
                </div>
              {/if}
            </div>
          </li>
        {/each}
      </ol>
    {/if}

    {#if state?.error}
      <div class="roleerr mono sel">⚠ {state.error}</div>
    {/if}
  </div>
</Panel>

<style>
  .track {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .thead {
    display: flex;
    align-items: center;
    gap: 6px;
    row-gap: 2px;
    flex-wrap: wrap;
    padding-bottom: 4px;
    border-bottom: 1px solid var(--line);
  }

  .ttitle {
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.04em;
    color: var(--fg-dim);
    white-space: nowrap;
  }

  .prog {
    font-size: 11px;
    font-weight: 600;
    color: var(--ok);
  }

  .total {
    font-size: 9px;
    color: var(--fg-mute);
  }

  .steps {
    list-style: none;
    margin: 0;
    padding: 0;
  }

  .step {
    display: grid;
    grid-template-columns: 34px minmax(0, 1fr);
    gap: 7px;
    padding: 1px 0;
    min-height: 26px;
  }

  /* 轨道：序号 + 上下连接线 + 状态点，竖向阶梯 */
  .rail {
    display: grid;
    grid-template-columns: 15px 9px;
    grid-template-rows: 1fr auto 1fr;
    align-items: center;
    justify-items: center;
    row-gap: 0;
  }

  .idx {
    grid-column: 1;
    grid-row: 1 / -1;
    font-size: 9px;
    color: var(--fg-faint);
    align-self: center;
  }

  .rail :global(.dot) {
    grid-column: 2;
    grid-row: 2;
  }

  .line {
    grid-column: 2;
    width: 1px;
    background: var(--line-strong);
    justify-self: center;
    align-self: stretch;
    min-height: 4px;
  }

  .line.top {
    grid-row: 1;
  }

  .line.bot {
    grid-row: 3;
  }

  .line.hidden {
    background: transparent;
  }

  .step[data-status="ok"] .line.top,
  .step[data-status="ok"] .line.bot {
    background: rgba(53, 208, 127, 0.4);
  }

  .step[data-status="fail"] .line.top {
    background: rgba(255, 84, 112, 0.45);
  }

  .content {
    min-width: 0;
    display: flex;
    flex-direction: column;
    justify-content: center;
    gap: 1px;
    padding: 3px 5px 3px 0;
    border-radius: 2px;
  }

  .labelrow {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }

  .label {
    font-size: 10.5px;
    color: var(--fg-dim);
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .dur {
    font-size: 9.5px;
    color: var(--fg-mute);
    flex: 0 0 auto;
  }

  .dur[data-status="active"] {
    color: var(--active);
  }
  .dur[data-status="fail"] {
    color: var(--fail);
  }
  .dur[data-status="ok"] {
    color: var(--fg-dim);
  }

  .step[data-status="ok"] .label {
    color: var(--fg);
  }

  .step[data-status="pending"] .label {
    color: var(--fg-faint);
  }

  .step[data-status="active"] .label {
    color: var(--active);
    font-weight: 600;
  }

  .step[data-status="skipped"] .label {
    color: var(--fg-mute);
    text-decoration: line-through;
    text-decoration-color: var(--fg-faint);
  }

  /* 失败步骤：红色底 + 左边条，detail 常驻展开 */
  .step[data-status="fail"] .content {
    background: var(--fail-wash);
    border-left: 2px solid var(--fail);
    padding-left: 6px;
  }

  .step[data-status="fail"] .label {
    color: var(--fail);
    font-weight: 600;
    white-space: normal;
  }

  .detail {
    font-size: 9.5px;
    line-height: 1.35;
    color: var(--fg-faint);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .detail.open {
    color: #ff9aad;
    white-space: normal;
    word-break: break-word;
  }

  .step[data-status="active"] .detail {
    color: var(--fg-mute);
  }

  .roleerr {
    margin-top: 4px;
    padding: 4px 6px;
    font-size: 10px;
    color: var(--fail);
    background: var(--fail-wash);
    border: 1px solid rgba(255, 84, 112, 0.35);
    border-radius: 2px;
    word-break: break-word;
  }
</style>
