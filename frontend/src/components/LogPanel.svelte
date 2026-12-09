<script lang="ts">
  import { afterUpdate, createEventDispatcher } from "svelte";
  import type { obs } from "../../wailsjs/go/models";
  import { clockMs } from "../lib/format";
  import {
    LEVELS,
    MAX_LOGS,
    ROLES,
    TAGS,
    filters,
    logs,
    matches,
    defaultFilters,
  } from "../lib/store";

  const dispatch = createEventDispatcher<{ clear: void }>();

  /**
   * 行高必须由 JS 算得出来，虚拟滚动才能不测量 DOM。
   * 做法：正文强制单行 nowrap，hex 固定第二行 —— 于是行高只有两种取值。
   * 这两个常量与 theme.css 的 --log-row-h / --log-hex-h 必须一致。
   */
  const ROW_H = 22;
  const HEX_H = 17;
  /** 上下各多渲染几行，快速拖动滚动条时不至于露白。 */
  const OVERSCAN = 8;

  const LEVEL_SHORT: Record<string, string> = {
    debug: "DBG",
    info: "INF",
    warn: "WRN",
    error: "ERR",
  };

  /**
   * 比 store 的 ROLES 多一个 phone：那份是**过滤芯片**的清单，只列 GUI 里真会出现的角色，
   * 免得摆一个永远筛不出东西的按钮；这份是**渲染**用的，配合 `matches()` 放行未知角色的
   * 策略，万一后端哪天真写出一条 phone 日志，显示成 PH 而不是原始串。
   */
  const ROLE_SHORT: Record<string, string> = { hu: "HU", phone: "PH", sys: "SYS" };

  let viewport: HTMLDivElement | null = null;
  let scrollTop = 0;
  let viewportH = 320;

  /**
   * 自己接 ResizeObserver 而不用 bind:clientHeight —— Svelte 3 的实现会往元素里
   * 塞一个测量 iframe，这里是滚动容器，不想让它掺和进来。
   */
  function observeSize(node: HTMLElement) {
    viewportH = node.clientHeight;
    if (typeof ResizeObserver === "undefined") return {};
    const ro = new ResizeObserver(() => (viewportH = node.clientHeight));
    ro.observe(node);
    return { destroy: () => ro.disconnect() };
  }

  $: needle = $filters.keyword.trim().toLowerCase();
  $: showHex = $filters.showHex;

  // 一次 cast:log 批量事件只让这里重算一次，而不是每条日志重算一次。
  $: rows = $logs.items.filter((r) => matches(r, $filters, needle));

  /** offsets[i] = 第 i 行的顶端偏移，offsets[n] = 总高。变高行也能 O(log n) 定位。 */
  $: offsets = ((): Float64Array => {
    const out = new Float64Array(rows.length + 1);
    let acc = 0;
    for (let i = 0; i < rows.length; i += 1) {
      out[i] = acc;
      acc += ROW_H + (showHex && rows[i].hex ? HEX_H : 0);
    }
    out[rows.length] = acc;
    return out;
  })();

  $: total = offsets.length > 0 ? offsets[offsets.length - 1] : 0;

  /** 二分找到覆盖 y 的行下标。 */
  function rowAt(y: number): number {
    let lo = 0;
    let hi = rows.length - 1;
    if (hi < 0) return 0;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (offsets[mid] <= y) lo = mid;
      else hi = mid - 1;
    }
    return lo;
  }

  $: startIdx = Math.max(0, rowAt(scrollTop) - OVERSCAN);
  $: endIdx = Math.min(rows.length, rowAt(scrollTop + viewportH) + OVERSCAN + 1);
  $: slice = rows.slice(startIdx, endIdx);
  $: sliceTop = offsets[startIdx] || 0;

  function onScroll() {
    const el = viewport;
    if (!el) return;
    scrollTop = el.scrollTop;
    // 往上翻就松开跟随，回到底部再自动接上（tail -f 的常规手感）
    const atBottom = el.scrollHeight - (el.scrollTop + el.clientHeight) < 6;
    if (atBottom !== $filters.autoScroll) {
      filters.update((f) => ({ ...f, autoScroll: atBottom }));
    }
  }

  afterUpdate(() => {
    if (!viewport || !$filters.autoScroll) return;
    const target = Math.max(0, total - viewport.clientHeight);
    if (Math.abs(viewport.scrollTop - target) > 1) viewport.scrollTop = target;
  });

  // ---- 过滤器操作 ----

  type Bucket = "levels" | "tags" | "roles";

  function toggleKey(bucket: Bucket, key: string) {
    filters.update((f) => ({ ...f, [bucket]: { ...f[bucket], [key]: !f[bucket][key] } }));
  }

  function setBucket(bucket: Bucket, keys: readonly string[], on: boolean) {
    const next: Record<string, boolean> = {};
    for (const k of keys) next[k] = on;
    filters.update((f) => ({ ...f, [bucket]: next }));
  }

  /** 只留这一个：常用于「只看 CTRL」这种排查动作。 */
  function soloKey(bucket: Bucket, keys: readonly string[], key: string) {
    const next: Record<string, boolean> = {};
    for (const k of keys) next[k] = k === key;
    filters.update((f) => ({ ...f, [bucket]: next }));
  }

  const anyOff = (map: Record<string, boolean>, keys: readonly string[]): boolean =>
    keys.some((k) => map[k] === false);

  // 模板里的表达式不经 TS 预处理，类型断言只能写在 script 里
  function onKeyword(e: Event) {
    const v = (e.currentTarget as HTMLInputElement).value;
    filters.update((f) => ({ ...f, keyword: v }));
  }

  const toggleHex = () => filters.update((f) => ({ ...f, showHex: !f.showHex }));
  const toggleFollow = () => filters.update((f) => ({ ...f, autoScroll: !f.autoScroll }));

  $: filtered = anyOff($filters.levels, LEVELS) ||
    anyOff($filters.tags, TAGS) ||
    anyOff($filters.roles, ROLES) ||
    needle !== "";

  function resetFilters() {
    const cur = $filters;
    filters.set({ ...defaultFilters(), showHex: cur.showHex, autoScroll: cur.autoScroll });
  }

  // ---- 导出 ----

  function lineOf(r: obs.Record): string {
    const dir = r.dir === "tx" ? "->" : r.dir === "rx" ? "<-" : "  ";
    const head = `${clockMs(r.at)} ${(LEVEL_SHORT[r.level] || r.level).padEnd(3)} ${(
      ROLE_SHORT[r.role] || r.role
    ).padEnd(3)} ${(r.tag || "").padEnd(5)} ${dir} ${r.msg}`;
    return r.hex ? `${head}\n${" ".repeat(30)}hex ${r.hex}` : head;
  }

  function exportTxt() {
    const stamp = new Date();
    const p = (n: number) => String(n).padStart(2, "0");
    const name = `cast-log-${stamp.getFullYear()}${p(stamp.getMonth() + 1)}${p(
      stamp.getDate()
    )}-${p(stamp.getHours())}${p(stamp.getMinutes())}${p(stamp.getSeconds())}.txt`;
    const header = [
      `# zeeho-cast-server 日志导出 ${stamp.toISOString()}`,
      `# 导出 ${rows.length} 条（当前过滤结果，缓冲共 ${$logs.items.length} 条，上限 ${MAX_LOGS}）`,
      "",
    ].join("\n");
    const blob = new Blob([header + rows.map(lineOf).join("\n") + "\n"], {
      type: "text/plain;charset=utf-8",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = name;
    a.click();
    // 交给下一轮事件循环再回收，Safari/WebKit 上立即 revoke 会取消下载
    setTimeout(() => URL.revokeObjectURL(url), 4000);
  }
</script>

<div class="log">
  <div class="tools">
    <div class="trow">
      <span class="eyebrow">LEVEL</span>
      {#each LEVELS as lv (lv)}
        <button
          class="chip"
          data-on={$filters.levels[lv] !== false}
          data-lv={lv}
          title={`${lv}（点击切换，双击只看这一项）`}
          on:click={() => toggleKey("levels", lv)}
          on:dblclick={() => soloKey("levels", LEVELS, lv)}>{LEVEL_SHORT[lv]}</button
        >
      {/each}
      <span class="sep" />
      <span class="eyebrow">ROLE</span>
      {#each ROLES as ro (ro)}
        <button
          class="chip"
          data-on={$filters.roles[ro] !== false}
          data-role={ro}
          title={`${ro}（双击只看这一项）`}
          on:click={() => toggleKey("roles", ro)}
          on:dblclick={() => soloKey("roles", ROLES, ro)}>{ROLE_SHORT[ro]}</button
        >
      {/each}
      <span class="spacer" />
      <button class="chip plain" title="全部 tag / level / role 打开，清空关键字" on:click={resetFilters}
        >重置过滤</button
      >
    </div>

    <div class="trow">
      <span class="eyebrow">TAG</span>
      {#each TAGS as tg (tg)}
        <button
          class="chip tag"
          data-on={$filters.tags[tg] !== false}
          data-t={tg}
          title={`${tg}（双击只看这一项）`}
          on:click={() => toggleKey("tags", tg)}
          on:dblclick={() => soloKey("tags", TAGS, tg)}>{tg}</button
        >
      {/each}
      <span class="spacer" />
      <button class="chip plain" on:click={() => setBucket("tags", TAGS, true)}>全开</button>
      <button class="chip plain" on:click={() => setBucket("tags", TAGS, false)}>全关</button>
    </div>

    <div class="trow">
      <input
        class="kw"
        type="text"
        placeholder="关键字过滤 msg + hex…"
        spellcheck="false"
        value={$filters.keyword}
        on:input={onKeyword}
      />
      <button
        class="chip"
        data-on={showHex}
        title="在 msg 下方显示 hex 预览"
        on:click={toggleHex}>hex</button
      >
      <button
        class="chip"
        data-on={$filters.autoScroll}
        title="跟随最新日志滚动；往上翻会自动松开"
        on:click={toggleFollow}>跟随</button
      >
      <button class="chip plain" title="导出当前过滤结果为 .txt" on:click={exportTxt}>导出</button>
      <button
        class="chip plain danger"
        title="清空后端缓冲与本地列表（ClearLogs）"
        on:click={() => dispatch("clear")}>清空</button
      >
    </div>

    <div class="counts">
      <span class="mono">{rows.length}</span>
      <span class="mute">/ {$logs.items.length}</span>
      {#if filtered}<span class="flt">已过滤</span>{/if}
      <span class="spacer" />
      {#if $logs.dropped > 0}
        <span class="drop mono" title={`前端只保留最近 ${MAX_LOGS} 条，更早的已丢弃`}
          >丢弃 {$logs.dropped}</span
        >
      {/if}
      {#if !$filters.autoScroll}<span class="paused">已暂停跟随</span>{/if}
    </div>
  </div>

  <div class="viewport" bind:this={viewport} use:observeSize on:scroll={onScroll}>
    {#if rows.length === 0}
      <div class="empty">
        {$logs.items.length === 0 ? "暂无日志 · 启动后这里会实时刷" : "当前过滤条件下没有匹配的日志"}
      </div>
    {:else}
      <div class="canvas" style="height:{total}px">
        <div class="slice" style="transform:translateY({sliceTop}px)">
          {#each slice as r (r.seq)}
            <div class="lrow" class:hashex={showHex && !!r.hex} data-lv={r.level}>
              <div class="main">
                <span class="t mono">{clockMs(r.at)}</span>
                <span class="lv mono" data-lv={r.level}>{LEVEL_SHORT[r.level] || r.level}</span>
                <span class="ro mono" data-role={r.role}>{ROLE_SHORT[r.role] || r.role}</span>
                <span class="tg mono" data-t={r.tag}>{r.tag}</span>
                <span class="dir mono" data-d={r.dir}
                  >{r.dir === "tx" ? "→" : r.dir === "rx" ? "←" : ""}</span
                >
                <span class="msg mono sel" title={r.msg}>{r.msg}</span>
              </div>
              {#if showHex && r.hex}
                <div class="hex mono sel" title={r.hex}>{r.hex}</div>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    {/if}
  </div>
</div>

<style>
  .log {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    height: 100%;
    min-height: 0;
  }

  .tools {
    display: flex;
    flex-direction: column;
    gap: 3px;
    padding: 5px 6px;
    background: var(--bg-head);
    border-bottom: 1px solid var(--line);
  }

  .trow {
    display: flex;
    align-items: center;
    gap: 3px;
    flex-wrap: wrap;
  }

  .sep {
    width: 1px;
    height: 12px;
    background: var(--line-strong);
    margin: 0 2px;
  }

  .chip {
    padding: 1px 5px;
    height: 16px;
    font-size: 9px;
    font-weight: 600;
    font-family: var(--mono);
    letter-spacing: 0.02em;
    border-radius: 2px;
    background: transparent;
    border: 1px solid var(--line);
    color: var(--fg-faint);
  }

  .chip:hover {
    background: var(--bg-hover);
    color: var(--fg-dim);
  }

  /* 关掉的 chip 保持存在但明显失活，避免「我到底关了什么」的疑惑 */
  .chip[data-on="true"] {
    color: var(--fg);
    border-color: var(--line-strong);
    background: var(--bg-raise);
  }

  .chip[data-on="true"][data-lv="warn"] {
    color: var(--active);
    border-color: rgba(240, 180, 41, 0.4);
  }
  .chip[data-on="true"][data-lv="error"] {
    color: var(--fail);
    border-color: rgba(255, 84, 112, 0.45);
  }
  .chip[data-on="true"][data-role="hu"] {
    color: var(--tx);
    border-color: rgba(34, 211, 238, 0.35);
  }

  .chip.plain {
    font-family: var(--sans);
    font-weight: 500;
    color: var(--fg-mute);
  }

  .chip.plain:hover {
    color: var(--fg);
  }

  .chip.plain.danger:hover {
    color: var(--fail);
    border-color: rgba(255, 84, 112, 0.45);
  }

  .kw {
    flex: 1 1 120px;
    min-width: 100px;
    height: 18px;
    padding: 0 5px;
    font-family: var(--sans);
    font-size: 10px;
  }

  .counts {
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 9px;
    color: var(--fg-mute);
  }

  .counts .mono {
    color: var(--fg-dim);
    font-weight: 600;
  }

  .flt {
    color: var(--amber);
  }

  .drop {
    color: var(--fail);
  }

  .paused {
    color: var(--amber);
  }

  .viewport {
    overflow-y: auto;
    overflow-x: hidden;
    min-height: 0;
    background: var(--bg-panel);
  }

  .canvas {
    position: relative;
    width: 100%;
  }

  .slice {
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
  }

  /* 行高固定：与 ROW_H / HEX_H 常量绑定，虚拟滚动的偏移量靠它成立 */
  .lrow {
    height: var(--log-row-h);
    padding: 0 6px;
    border-bottom: 1px solid rgba(255, 255, 255, 0.022);
    overflow: hidden;
  }

  .lrow.hashex {
    height: calc(var(--log-row-h) + var(--log-hex-h));
  }

  .lrow:hover {
    background: rgba(255, 255, 255, 0.028);
  }

  .lrow[data-lv="error"] {
    background: rgba(255, 84, 112, 0.07);
  }

  .lrow[data-lv="warn"] {
    background: rgba(240, 180, 41, 0.055);
  }

  .main {
    display: grid;
    grid-template-columns: 72px 24px 24px 38px 9px minmax(0, 1fr);
    align-items: center;
    gap: 5px;
    height: var(--log-row-h);
    font-size: 10px;
  }

  .t {
    color: var(--fg-faint);
    font-size: 9.5px;
  }

  .lv,
  .ro,
  .tg {
    font-size: 8.5px;
    font-weight: 700;
    letter-spacing: 0.02em;
    text-align: center;
    color: var(--fg-mute);
    overflow: hidden;
  }

  .lv[data-lv="info"] {
    color: #7f8fa4;
  }
  .lv[data-lv="warn"] {
    color: var(--active);
  }
  .lv[data-lv="error"] {
    color: var(--fail);
  }
  .lv[data-lv="debug"] {
    color: var(--fg-faint);
  }

  .ro[data-role="hu"] {
    color: var(--tx);
  }
  .ro[data-role="phone"] {
    color: var(--rx);
  }

  /* 每个 tag 一个色调，扫日志时靠颜色分通道 */
  .tg[data-t="SYS"] {
    color: #75808f;
  }
  .tg[data-t="MDNS"] {
    color: #4dd6b8;
  }
  .tg[data-t="PROBE"] {
    color: #f0b429;
  }
  .tg[data-t="PXC"] {
    color: #6ea8fe;
  }
  .tg[data-t="CTRL"] {
    color: #22d3ee;
  }
  .tg[data-t="DATA"] {
    color: #b98cff;
  }
  .tg[data-t="MEDIA"] {
    color: #35d07f;
  }
  .tg[data-t="PHONE"] {
    color: #ff7ab6;
  }
  .tg[data-t="TOUCH"] {
    color: #ff9f5a;
  }

  .dir {
    font-size: 10px;
    text-align: center;
    color: transparent;
  }

  .dir[data-d="tx"] {
    color: var(--tx);
  }
  .dir[data-d="rx"] {
    color: var(--rx);
  }

  .msg {
    color: var(--fg-dim);
    white-space: pre;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .lrow[data-lv="error"] .msg {
    color: #ff9aad;
  }

  .lrow[data-lv="warn"] .msg {
    color: #f7cd72;
  }

  /* hex 缩进到时间列之后：既和正文错开，又给 48 字节预览留出宽度 */
  .hex {
    height: var(--log-hex-h);
    line-height: var(--log-hex-h);
    margin-left: 77px;
    padding-left: 6px;
    border-left: 1px solid rgba(34, 211, 238, 0.16);
    font-size: 9.5px;
    color: #5f7d86;
    white-space: pre;
    overflow: hidden;
    text-overflow: ellipsis;
    letter-spacing: 0.02em;
  }
</style>
