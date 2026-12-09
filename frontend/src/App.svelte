<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { session } from "../wailsjs/go/models";
  import type { obs } from "../wailsjs/go/models";
  import { EventsOff, EventsOn } from "../wailsjs/runtime/runtime";
  import { api, emptySnapshot, errText, type PortVariant } from "./lib/api";
  import {
    config,
    interfaces,
    logs,
    mdnsResults,
    previewTools,
    snapshot,
    toast,
  } from "./lib/store";
  import ConfigPanel from "./components/ConfigPanel.svelte";
  import DiscoveryPanel from "./components/DiscoveryPanel.svelte";
  import LogPanel from "./components/LogPanel.svelte";
  import StatsPanel from "./components/StatsPanel.svelte";
  import StreamPanel from "./components/StreamPanel.svelte";
  import Timeline from "./components/Timeline.svelte";
  import TopBar from "./components/TopBar.svelte";
  import TouchPanel from "./components/TouchPanel.svelte";
  import Panel from "./components/ui/Panel.svelte";
  import Toasts from "./components/ui/Toasts.svelte";

  const EV_LOG = "cast:log";
  const EV_STATE = "cast:state";

  let ready = false;
  let bootError = "";
  let busy = false;
  let saving = false;
  let browsing = false;
  let probing = false;
  /** StreamPath() 的独立读数：首屏与停止后 stats 里可能还没有路径。 */
  let fetchedPath = "";

  /**
   * 监听要在拉历史之前挂好，否则那 ~120ms 的窗口里刷出的日志会丢。
   * 代价是可能与历史重叠，所以先缓存起来，等历史落地后按 seq 去重再补。
   */
  let earlyLogs: obs.Record[] = [];
  let historyLoaded = false;

  function onLogBatch(batch: unknown) {
    const recs = (batch || []) as obs.Record[];
    if (!Array.isArray(recs) || recs.length === 0) return;
    if (!historyLoaded) {
      earlyLogs = earlyLogs.concat(recs);
      return;
    }
    logs.append(recs);
  }

  /** 事件里是 JSON 原始对象，用生成的 createFrom 转成正经实例，字段名跟着后端走。 */
  function onStateEvent(payload: unknown) {
    if (!payload) return;
    snapshot.set(session.Snapshot.createFrom(payload));
  }

  async function bootstrap() {
    bootError = "";
    try {
      EventsOn(EV_LOG, onLogBatch);
      EventsOn(EV_STATE, onStateEvent);

      const [cfg, snap] = await Promise.all([api.getConfig(), api.getSnapshot()]);
      config.set(cfg);
      snapshot.set(snap);

      const history = await api.getLogHistory();
      logs.replace(history);
      const maxSeq = history.length > 0 ? history[history.length - 1].seq : 0;
      logs.append(earlyLogs.filter((r) => r.seq > maxSeq));
      earlyLogs = [];
      historyLoaded = true;

      ready = true;

      // 这几个不阻塞首屏：拿不到也只是少一点辅助信息。
      void refreshPreviewTools();
      void refreshInterfaces();
      void refreshStreamPath();
    } catch (e) {
      bootError = errText(e);
    }
  }

  onMount(() => {
    void bootstrap();
  });

  onDestroy(() => {
    EventsOff(EV_LOG, EV_STATE);
  });

  // ---- 配置 ----

  async function commitConfig(cfg: session.Config, label = "保存配置") {
    saving = true;
    try {
      const saved = await api.updateConfig(cfg);
      config.set(saved);
    } catch (e) {
      toast("error", `${label}失败：${errText(e)}`);
    } finally {
      saving = false;
    }
  }

  async function onVariant(variant: string) {
    saving = true;
    try {
      const saved = await api.applyPortVariant(variant as PortVariant);
      config.set(saved);
      toast("ok", `端口变体已切到 ${variant}：${saved.ctrlPort} · ${saved.dataPort}`);
    } catch (e) {
      toast("error", `切换端口变体失败：${errText(e)}`);
    } finally {
      saving = false;
    }
  }

  async function onDefaults() {
    saving = true;
    try {
      const def = await api.defaultConfig();
      const saved = await api.updateConfig(def);
      config.set(saved);
      toast("ok", "已恢复出厂配置");
    } catch (e) {
      toast("error", `恢复默认失败：${errText(e)}`);
    } finally {
      saving = false;
    }
  }

  // ---- 启停 ----

  async function onStart() {
    busy = true;
    try {
      await api.start();
      await refreshSnapshot();
      void refreshStreamPath();
      toast("ok", "已启动");
    } catch (e) {
      toast("error", `启动失败：${errText(e)}`);
      await refreshSnapshot();
    } finally {
      busy = false;
    }
  }

  async function onStop() {
    busy = true;
    try {
      await api.stop();
      await refreshSnapshot();
      void refreshStreamPath();
      toast("ok", "已停止");
    } catch (e) {
      toast("error", `停止失败：${errText(e)}`);
    } finally {
      busy = false;
    }
  }

  // ---- 辅助刷新 ----

  async function refreshSnapshot() {
    try {
      snapshot.set(await api.getSnapshot());
    } catch (e) {
      toast("error", `读取状态失败：${errText(e)}`);
    }
  }

  async function refreshInterfaces() {
    try {
      interfaces.set(await api.listInterfaces());
    } catch (e) {
      toast("error", `读取网卡失败：${errText(e)}`);
    }
  }

  async function refreshStreamPath() {
    try {
      fetchedPath = await api.streamPath();
    } catch {
      // 码流路径拿不到不值得打扰用户，面板里显示 — 即可
      fetchedPath = "";
    }
  }

  async function onBrowse() {
    browsing = true;
    try {
      const found = await api.browseMDNS(3000);
      mdnsResults.set(found || []);
      toast(found && found.length > 0 ? "ok" : "info", `mDNS 浏览完成：${found?.length || 0} 个实例`);
    } catch (e) {
      toast("error", `mDNS 浏览失败：${errText(e)}`);
    } finally {
      browsing = false;
    }
  }

  // ---- 网关探针 ----

  async function onProbeGateways() {
    probing = true;
    try {
      const scan = await api.probeGateways();
      await refreshSnapshot();
      if (scan.hits > 0) {
        const hit = (scan.results || []).find((r) => r.hit);
        toast("ok", `发现车机 ${hit?.ip}:${hit?.port}`);
      } else {
        // 探不到是常态（没连车机热点时），提示要能指导下一步而不是只报"失败"。
        toast("info", scan.hint || "未发现车机");
      }
    } catch (e) {
      toast("error", `网关探测失败：${errText(e)}`);
    } finally {
      probing = false;
    }
  }

  async function onAutoProbe(enabled: boolean) {
    try {
      config.set(await api.setAutoProbeGateway(enabled));
      toast("ok", enabled ? "已开启自动网关探测" : "已关闭自动网关探测");
    } catch (e) {
      toast("error", `切换自动探测失败：${errText(e)}`);
    }
  }

  async function onForgetPhones() {
    try {
      const state = await api.forgetPhones();
      await refreshSnapshot();
      toast("ok", state.effective ? `已清空，当前用 ${state.effective}` : "已清空，等手机重新来探");
    } catch (e) {
      toast("error", `清空学到的手机地址失败：${errText(e)}`);
    }
  }

  async function onClearLogs() {
    try {
      await api.clearLogs();
      logs.clear();
    } catch (e) {
      toast("error", `清空日志失败：${errText(e)}`);
    }
  }

  /**
   * 探测结果不留过夜：用户可能是开着这个工具才去 brew install ffmpeg 的，
   * 首屏那一次的结论过一会儿就不算数了。
   */
  async function refreshPreviewTools() {
    try {
      previewTools.set(await api.detectPreviewTools());
    } catch (e) {
      toast("error", `检测 ffplay/ffmpeg 失败：${errText(e)}`);
    }
  }

  async function onPreview() {
    try {
      // 后端在这一刻会重新解析 ffplay，所以首屏说没有也照样让用户点。
      await api.previewStream();
      toast("ok", "已交给 ffplay 播放");
    } catch (e) {
      toast("error", `ffplay 预览失败：${errText(e)}`);
    } finally {
      void refreshPreviewTools();
    }
  }

  async function onReveal() {
    try {
      await api.revealStream();
    } catch (e) {
      toast("error", `打开文件管理器失败：${errText(e)}`);
    }
  }

  async function onRefreshStream() {
    await Promise.all([refreshStreamPath(), refreshSnapshot(), refreshPreviewTools()]);
  }

  /** 后端 Stats 是值类型，理论上一定在；这里兜一层，免得一次异常 payload 就白屏。 */
  const FALLBACK_STATS = emptySnapshot().stats;

  $: stats = $snapshot.stats || FALLBACK_STATS;
  $: streamPath = stats.streamPath || fetchedPath;
  /** 浏览结果优先用刚拿到的返回值，避免等 200ms 的状态节流。 */
  $: mdns = $mdnsResults.length > 0 ? $mdnsResults : $snapshot.discovery || [];
</script>

{#if !ready}
  <div class="boot">
    <div class="bootbox">
      <div class="bootname mono">ZEEHO<span class="dotsep">·</span>CAST</div>
      {#if bootError}
        <p class="booterr mono sel">{bootError}</p>
        <button on:click={() => void bootstrap()}>重试</button>
      {:else}
        <p class="bootmsg">正在连接后端…</p>
      {/if}
    </div>
  </div>
{:else if $config}
  <div class="app">
    <TopBar
      config={$config}
      snapshot={$snapshot}
      busy={busy || saving}
      on:variant={(e) => void onVariant(e.detail)}
      on:start={() => void onStart()}
      on:stop={() => void onStop()}
    />

    <div class="main">
      <div class="col left">
        <Panel title="连接配置" sub="UpdateConfig" scroll grow>
          <ConfigPanel
            config={$config}
            locked={$snapshot.running}
            {saving}
            on:commit={(e) => void commitConfig(e.detail)}
            on:defaults={() => void onDefaults()}
          />
        </Panel>
      </div>

      <div class="col mid">
        <Timeline snapshot={$snapshot} />
        <div class="subgrid">
          <StatsPanel {stats} running={$snapshot.running} />
          <StreamPanel
            path={streamPath}
            sizeBytes={stats.streamBytes || 0}
            frames={stats.frames || 0}
            tools={$previewTools}
            recording={$config.recordStream}
            on:preview={() => void onPreview()}
            on:reveal={() => void onReveal()}
            on:refresh={() => void onRefreshStream()}
          />
          <TouchPanel config={$config} snapshot={$snapshot} />
          <!-- 发现面板内容是地址表，横向铺开比挤在半栏里可读 -->
          <div class="span2">
            <DiscoveryPanel
              snapshot={$snapshot}
              interfaces={$interfaces}
              {mdns}
              {browsing}
              {probing}
              autoProbe={$config.autoProbeGateway}
              on:browse={() => void onBrowse()}
              on:interfaces={() => void refreshInterfaces()}
              on:probe={() => void onProbeGateways()}
              on:autoProbe={(e) => void onAutoProbe(e.detail)}
              on:forgetPhones={() => void onForgetPhones()}
            />
          </div>
        </div>
      </div>

      <div class="col right">
        <Panel title="实时日志" sub="cast:log" flush grow scroll={false}>
          <LogPanel on:clear={() => void onClearLogs()} />
        </Panel>
      </div>
    </div>
  </div>
{/if}

<Toasts />

<style>
  .app {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    height: 100vh;
    min-width: 1080px;
  }

  /* 三列 dashboard：左配置 / 中观测 / 右日志。每列各自滚，页面本身不滚。 */
  .main {
    display: grid;
    grid-template-columns: 306px minmax(0, 1.12fr) minmax(352px, 1fr);
    gap: 7px;
    padding: 7px;
    min-height: 0;
    overflow: hidden;
  }

  .col {
    min-width: 0;
    min-height: 0;
  }

  .col.left,
  .col.right {
    display: grid;
    grid-template-rows: minmax(0, 1fr);
  }

  .col.mid {
    display: flex;
    flex-direction: column;
    gap: 7px;
    overflow-y: auto;
    overflow-x: hidden;
    padding-right: 2px;
  }

  /* 中列是滚动容器：子项必须保持自然高度，否则 flex 会把它们压扁而不是溢出滚动 */
  .col.mid > :global(*) {
    flex: 0 0 auto;
  }

  /* 中列的次级面板：宽度够就两栏，不够自动落成一栏 */
  .subgrid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(268px, 1fr));
    gap: 7px;
    align-items: start;
  }

  .span2 {
    grid-column: 1 / -1;
    min-width: 0;
  }

  .boot {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100vh;
    background: var(--bg-app);
  }

  .bootbox {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 9px;
    padding: 22px 28px;
    border: 1px solid var(--line);
    border-radius: 4px;
    background: var(--bg-panel);
    max-width: 620px;
  }

  .bootname {
    font-size: 17px;
    font-weight: 700;
    letter-spacing: 0.08em;
  }

  .dotsep {
    color: var(--accent);
    margin: 0 2px;
  }

  .bootmsg {
    margin: 0;
    font-size: 11px;
    color: var(--fg-mute);
  }

  .booterr {
    margin: 0;
    font-size: 11px;
    line-height: 1.5;
    color: var(--fail);
    text-align: center;
    word-break: break-word;
  }

  @media (max-width: 1240px) {
    .main {
      grid-template-columns: 274px minmax(0, 1fr) minmax(330px, 0.95fr);
    }
  }
</style>
