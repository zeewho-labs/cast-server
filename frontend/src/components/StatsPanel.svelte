<script lang="ts">
  import type { media } from "../../wailsjs/go/models";
  import { bytes, duration, int, kbps } from "../lib/format";
  import Metric from "./ui/Metric.svelte";
  import Panel from "./ui/Panel.svelte";

  export let stats: media.Stats;
  export let running = false;

  $: nals = stats.nalTypes || [];
  $: nalMax = nals.reduce((m, n) => (n.count > m ? n.count : m), 0);

  $: inst = kbps(stats.bitrateKbps);
  $: avg = kbps(stats.avgBitrateKbps);

  /** 这三个非 0 就意味着协议层出问题了，必须一眼看见。 */
  $: anomalies = stats.emptyResponses + stats.timeouts + stats.nonAnnexB;

  /** NAL 类型配色：参数集与关键帧要能从一堆 P 帧里跳出来。 */
  function nalTone(type: number): string {
    if (type === 5) return "var(--ok)";
    if (type === 7 || type === 8) return "var(--accent)";
    if (type === 1) return "#5c6b7d";
    if (type === 6 || type === 9) return "#6b5bd2";
    return "var(--fg-mute)";
  }

  const LAMPS: { key: "sawSps" | "sawPps" | "sawIdr"; label: string; hint: string }[] = [
    { key: "sawSps", label: "SPS", hint: "已收到序列参数集（NAL 7）。缺它解码器起不来。" },
    { key: "sawPps", label: "PPS", hint: "已收到图像参数集（NAL 8）。" },
    { key: "sawIdr", label: "IDR", hint: "已收到关键帧（NAL 5）。缺它画面永远出不来。" },
  ];
</script>

<Panel
  title="帧统计"
  sub="media.Stats"
  accent={anomalies > 0 ? "fail" : stats.sawIdr ? "ok" : running ? "active" : "none"}
>
  <svelte:fragment slot="actions">
    <span class="hint">{stats.frames > 0 ? `已收 ${int(stats.frames)} 帧` : "尚无帧"}</span>
  </svelte:fragment>

  <div class="stack">
    <div class="metrics">
      <Metric
        label="fps"
        value={stats.fps > 0 ? stats.fps.toFixed(1) : "0"}
        tone={stats.fps > 0 ? "accent" : "mute"}
        title="最近窗口的实测帧率"
      />
      <Metric
        label="瞬时码率"
        value={inst.value}
        unit={inst.unit}
        tone={stats.bitrateKbps > 0 ? "accent" : "mute"}
        title="最近窗口的码率"
      />
      <Metric
        label="平均码率"
        value={avg.value}
        unit={avg.unit}
        tone="normal"
        title="整段会话的平均码率"
      />
      <Metric label="总帧数" value={int(stats.frames)} title="累计收到的 Access Unit 数" />
      <Metric
        label="首帧延迟"
        value={stats.firstFrameMs > 0 ? int(stats.firstFrameMs) : "—"}
        unit={stats.firstFrameMs > 0 ? "ms" : ""}
        tone={stats.firstFrameMs > 0 ? "ok" : "mute"}
        title="从开始拉流到第一个 Access Unit 落地的耗时"
      />
    </div>

    <div class="lamps">
      <span class="eyebrow">参数集 / 关键帧</span>
      {#each LAMPS as l (l.key)}
        <span class="lamp" class:on={stats[l.key]} title={l.hint}>
          <span class="bulb" />
          <span class="mono">{l.label}</span>
        </span>
      {/each}
      <span class="spacer" />
      <span class="hint mono"
        >SPS {int(stats.spsCount)} · PPS {int(stats.ppsCount)} · IDR {int(stats.idrCount)}</span
      >
    </div>

    <div class="metrics anom">
      <Metric
        label="空应答"
        value={int(stats.emptyResponses)}
        tone={stats.emptyResponses > 0 ? "fail" : "mute"}
        title="114 返回了 0 字节：手机侧没帧可给，或首帧被故障注入吞掉"
      />
      <Metric
        label="拉流超时"
        value={int(stats.timeouts)}
        tone={stats.timeouts > 0 ? "fail" : "mute"}
        title="单个 114 在 pullTimeoutMs 内没等到应答"
      />
      <Metric
        label="非 AnnexB"
        value={int(stats.nonAnnexB)}
        tone={stats.nonAnnexB > 0 ? "fail" : "mute"}
        title="载荷没有 00 00 00 01 起始码：可能是长度前缀格式或 XOR 掩码没对上"
      />
      <Metric label="114 请求数" value={int(stats.pulls)} tone="mute" title="累计发出的拉流请求" />
    </div>

    <div class="nal">
      <div class="nalhead">
        <span class="eyebrow">NAL 类型分布</span>
        <span class="hint">按 count 归一化</span>
      </div>
      {#if nals.length === 0}
        <div class="empty">尚未解析到任何 NAL 单元</div>
      {:else}
        <div class="bars">
          {#each nals as n (n.type)}
            <div class="bar" title={`NAL type ${n.type} · ${n.name} · ${n.count} 个`}>
              <span class="btype mono">{n.type}</span>
              <span class="bname ell">{n.name}</span>
              <span class="btrack">
                <span
                  class="bfill"
                  style="width:{nalMax > 0 ? (n.count / nalMax) * 100 : 0}%;background:{nalTone(
                    n.type
                  )}"
                />
              </span>
              <span class="bcount mono">{int(n.count)}</span>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <table class="kv-table">
      <tbody>
        <tr>
          <td class="k">累计字节</td>
          <td class="v mono">{bytes(stats.bytes)}</td>
          <td class="k">会话时长</td>
          <td class="v mono">{duration(stats.elapsedMs)}</td>
        </tr>
        <tr>
          <td class="k">末帧大小</td>
          <td class="v mono">{bytes(stats.lastFrameBytes)}</td>
          <td class="k">最大帧</td>
          <td class="v mono">{bytes(stats.maxFrameBytes)}</td>
        </tr>
      </tbody>
    </table>
  </div>
</Panel>

<style>
  .stack {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .metrics {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(78px, 1fr));
    gap: 5px;
  }

  .lamps {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    row-gap: 2px;
    padding: 4px 6px;
    border: 1px solid var(--line);
    border-radius: 3px;
    background: var(--bg-raise);
  }

  .lamp {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 10px;
    font-weight: 600;
    color: var(--fg-faint);
  }

  .bulb {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    border: 1px solid var(--pending);
    background: transparent;
  }

  .lamp.on {
    color: var(--ok);
  }

  .lamp.on .bulb {
    background: var(--ok);
    border-color: var(--ok);
    box-shadow: 0 0 6px rgba(53, 208, 127, 0.6);
  }

  .nal {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .nalhead {
    display: flex;
    align-items: baseline;
    gap: 6px;
  }

  .bars {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }

  .bar {
    display: grid;
    grid-template-columns: 16px 74px minmax(40px, 1fr) 48px;
    align-items: center;
    gap: 5px;
    height: 15px;
  }

  .btype {
    font-size: 9px;
    color: var(--fg-faint);
    text-align: right;
  }

  .bname {
    font-size: 9.5px;
    color: var(--fg-dim);
  }

  .btrack {
    height: 7px;
    background: rgba(255, 255, 255, 0.035);
    border-radius: 1px;
    overflow: hidden;
  }

  .bfill {
    display: block;
    height: 100%;
    border-radius: 1px;
    transition: width 180ms ease-out;
    min-width: 1px;
  }

  .bcount {
    font-size: 9.5px;
    color: var(--fg-dim);
    text-align: right;
  }

  .kv-table .k {
    color: var(--fg-mute);
    font-size: 9.5px;
    width: 1%;
    white-space: nowrap;
  }

  .kv-table .v {
    color: var(--fg-dim);
    font-size: 10px;
  }
</style>
