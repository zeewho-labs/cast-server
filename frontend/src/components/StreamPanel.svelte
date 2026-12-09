<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import type { media } from "../../wailsjs/go/models";
  import { bytes } from "../lib/format";
  import { toast } from "../lib/store";
  import Badge from "./ui/Badge.svelte";
  import Panel from "./ui/Panel.svelte";

  /** 路径由 App 决定来源（快照里的 stats.streamPath 或单独调 StreamPath()）。 */
  export let path = "";
  export let sizeBytes = 0;
  export let frames = 0;
  export let tools: media.PreviewTools | null = null;
  /** config.recordStream：关掉时只统计不落盘，按钮要说清为什么没文件。 */
  export let recording = true;

  const dispatch = createEventDispatcher<{ preview: void; reveal: void; refresh: void }>();

  $: hasFfplay = !!tools?.ffplay;
  $: hasOpener = !!tools?.fileOpener;
  $: hasPath = !!path;

  /** 后端在没找到 ffplay 时回填的查找位置；找到了就是空的。 */
  $: searched = tools?.searched ?? [];
  /** PATH 长起来能有二三十项，正文只铺前几条，完整清单挂 title。 */
  $: searchedBrief =
    searched.slice(0, 4).join("、") + (searched.length > 4 ? ` …（共 ${searched.length} 处）` : "");
  $: ffplayTitle =
    tools?.ffplay || (searched.length > 0 ? `未找到，找过：\n${searched.join("\n")}` : "未找到");

  /**
   * 目录与文件名分开渲染：目录可省略号截断，文件名永远完整。
   * 比 direction:rtl 那个老套路可靠 —— 后者会把开头的 "/" 甩到视觉末尾。
   */
  $: cut = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
  $: dirPart = cut > 0 ? path.slice(0, cut + 1) : "";
  $: basePart = cut >= 0 ? path.slice(cut + 1) : path;

  async function copyPath() {
    const p = path;
    if (!p) return;
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(p);
      } else {
        // WebView 没给 clipboard API 时退回 execCommand
        const ta = document.createElement("textarea");
        ta.value = p;
        ta.style.position = "fixed";
        ta.style.opacity = "0";
        document.body.appendChild(ta);
        ta.select();
        document.execCommand("copy");
        document.body.removeChild(ta);
      }
      toast("ok", "码流路径已复制");
    } catch (e) {
      toast("error", `复制失败：${e instanceof Error ? e.message : String(e)}`);
    }
  }
</script>

<Panel title="码流文件" sub="裸 Annex-B H.264" accent={hasPath && sizeBytes > 0 ? "ok" : "none"}>
  <svelte:fragment slot="actions">
    <button
      class="mini"
      title="重新读取 StreamPath()，顺带重查一次 ffplay/ffmpeg"
      on:click={() => dispatch("refresh")}>刷新</button
    >
  </svelte:fragment>

  <div class="stack">
    <div class="pathbox">
      <div class="prow">
        <span class="eyebrow">PATH</span>
        <span class="spacer" />
        <button class="mini" disabled={!hasPath} title="复制完整路径" on:click={copyPath}>复制</button>
      </div>
      {#if hasPath}
        <div class="path mono sel" title={path}>
          <span class="pdir ell">{dirPart}</span><span class="pbase">{basePart}</span>
        </div>
      {:else}
        <div class="path mute" title="尚未创建文件">—</div>
      {/if}
    </div>

    <div class="row">
      <Badge
        tone={recording ? "ok" : "neutral"}
        text={recording ? "落盘开启" : "落盘关闭"}
        title={recording ? "recordStream = true" : "recordStream = false，只统计不写文件"}
      />
      <span class="size mono">{bytes(sizeBytes)}</span>
      <span class="hint">已写入</span>
      <span class="spacer" />
      <span class="hint mono">{frames > 0 ? `${frames} AU` : ""}</span>
    </div>

    <div class="btns">
      <!-- 只按「有没有文件」禁用：ffplay 在点下去的那一刻才重新查，
           装完 ffmpeg 不用重启本工具，找不到时报错会列出查过的位置。 -->
      <button
        class="act"
        disabled={!hasPath}
        title={hasFfplay
          ? `调用 ${tools?.ffplay} 播放已落盘的码流`
          : "上次没找到 ffplay，点一下会重新查一遍并给出详细位置"}
        on:click={() => dispatch("preview")}
      >
        ▶ 用 ffplay 预览
      </button>
      <button
        class="act"
        disabled={!hasPath}
        title={hasOpener ? "在系统文件管理器里定位文件" : "未检测到文件管理器命令，仍可尝试"}
        on:click={() => dispatch("reveal")}
      >
        在文件管理器中显示
      </button>
    </div>

    {#if !hasFfplay}
      <p class="warn">
        没找到 <span class="mono">ffplay</span>{#if searched.length > 0}，已经在这些位置找过：<span
            class="mono sel"
            title={searched.join("\n")}>{searchedBrief}</span
          >{/if}。装好 ffmpeg（<span class="mono">brew install ffmpeg</span
        >）后点上面的「刷新」或直接再点预览就行，不用重启本工具；装在别处就设
        <span class="mono sel">ZEEHO_FFPLAY=/path/to/ffplay</span> 指过去。
      </p>
    {/if}
    {#if !recording}
      <p class="warn">
        <span class="mono">recordStream</span> 已关闭，不会产生文件；预览需要先在配置里打开落盘。
      </p>
    {/if}

    <div class="tools">
      <span class="eyebrow">本机工具</span>
      <span class="tool" class:on={!!tools?.ffplay} title={ffplayTitle}>ffplay</span>
      <span class="tool" class:on={!!tools?.ffmpeg} title={tools?.ffmpeg || "未找到"}>ffmpeg</span>
      <span class="tool" class:on={hasOpener} title={tools?.fileOpener || "未找到"}>文件管理器</span>
    </div>
  </div>
</Panel>

<style>
  .stack {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .pathbox {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
    padding: 3px 5px 4px;
    background: var(--bg-input);
    border: 1px solid var(--line);
    border-radius: 3px;
  }

  .prow {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  /* 路径独占一行：面板窄的时候目录才有地方显示，不至于只剩文件名 */
  .path {
    display: flex;
    align-items: baseline;
    min-width: 0;
    font-size: 10px;
    color: var(--fg-dim);
  }

  .pdir {
    color: var(--fg-mute);
    flex: 0 1 auto;
  }

  /* 文件名不参与压缩：路径太长时先吃掉目录 */
  .pbase {
    color: var(--fg);
    flex: 0 0 auto;
  }

  .mini {
    flex: 0 0 auto;
    padding: 2px 6px;
    font-size: 10px;
  }

  .size {
    font-size: 13px;
    font-weight: 600;
    color: var(--fg);
  }

  .btns {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
    gap: 5px;
  }

  .act {
    height: 24px;
    font-size: 11px;
  }

  .act:first-child:not(:disabled) {
    color: var(--accent);
    border-color: rgba(34, 211, 238, 0.35);
    background: var(--accent-wash);
  }

  .warn {
    margin: 0;
    padding: 4px 6px;
    font-size: 9.5px;
    line-height: 1.45;
    color: #f7cd72;
    background: var(--active-wash);
    border: 1px solid rgba(240, 180, 41, 0.28);
    border-radius: 2px;
  }

  .tools {
    display: flex;
    align-items: center;
    gap: 5px;
  }

  .tool {
    font-size: 9px;
    font-family: var(--mono);
    padding: 0 4px;
    height: 14px;
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--line);
    border-radius: 2px;
    color: var(--fg-faint);
  }

  .tool.on {
    color: var(--ok);
    border-color: rgba(53, 208, 127, 0.32);
    background: var(--ok-wash);
  }
</style>
