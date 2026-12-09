<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import type { session } from "../../wailsjs/go/models";
  import {
    ADDR_POLICY_LABEL,
    ADDR_SOURCE_LABEL,
    emptyGatewayScan,
    emptyPhoneAddr,
    sourceLabel,
  } from "../lib/api";
  import { clock } from "../lib/format";
  import Badge from "./ui/Badge.svelte";
  import Panel from "./ui/Panel.svelte";

  export let snapshot: session.Snapshot;
  export let interfaces: session.NetInterface[] = [];
  export let mdns: session.MDNSRecord[] = [];
  export let browsing = false;
  export let probing = false;
  export let autoProbe = true;

  const dispatch = createEventDispatcher<{
    browse: void;
    interfaces: void;
    probe: void;
    autoProbe: boolean;
    forgetPhones: void;
  }>();

  type Tone = "ok" | "accent" | "neutral";

  $: phoneAddr = snapshot.phoneAddr || emptyPhoneAddr();
  $: phoneHistory = phoneAddr.learned || [];
  $: addrTone = ((): Tone => {
    if (phoneAddr.source === "learned") return "ok";
    if (phoneAddr.source === "manual") return "accent";
    return "neutral";
  })();

  $: gateway = snapshot.gateway || emptyGatewayScan();
  $: results = gateway.results || [];
  /** 命中本机自己的行不算发现车机：那是本进程扮演车机时自家探针口在应答。 */
  $: hits = results.filter((r) => r.hit && !r.self);
  $: selfHits = results.filter((r) => r.hit && r.self);
  /** 探到过就一定有 at；没探过时不显示时间与耗时，避免出现 1970。 */
  $: scanned = gateway.at > 0;

  /** phoneStart 那个来源不列：GUI 不跑手机模拟器，它只会出现在 CLI 的日志里。 */
  const TRIGGER_LABEL: Record<string, string> = {
    startup: "启动自动探测",
    manual: "手动重探",
    netChange: "网络变化重探",
    cli: "命令行",
  };

  /** 只有车机一个角色，`snapshot.phone` 恒为 nil，所以不再按角色分列。 */
  $: listening = snapshot.hu?.listening || [];
  $: peers = snapshot.hu?.peers || [];

  /**
   * TUN/VPN 虚拟卡。Clash 的 TUN 模式在 macOS 上插的就是 utun*，它上面的地址手机
   * 根本到不了 —— 不标出来，用户会照着列表里的第一个地址往 iPhone 里填。
   * 判定规则与后端 discovery.IsVirtualIface 保持一致。
   */
  const TUNNEL_PREFIXES = ["utun", "tun", "tap", "ppp", "ipsec", "wg", "zt", "tailscale"];
  const isTunnel = (name: string) =>
    TUNNEL_PREFIXES.some((p) => name.toLowerCase().startsWith(p));

  /** 手机要连的就是这些地址里的一个。IPv4 排前面，IPv6 留着但不抢眼。 */
  $: usable = interfaces
    .filter((i) => i.up && (i.addrs || []).length > 0)
    .map((i) => ({
      name: i.name,
      tunnel: isTunnel(i.name),
      addrs: (i.addrs || [])
        .slice()
        .sort((a, b) => (a.indexOf(":") >= 0 ? 1 : 0) - (b.indexOf(":") >= 0 ? 1 : 0)),
    }));

  $: hiddenNics = interfaces.length - usable.length;
  $: tunnelNics = usable.filter((n) => n.tunnel);
</script>

<Panel title="连接与发现" sub="网关探针 / 监听 / mDNS / 网卡" collapsible>
  <svelte:fragment slot="actions">
    <button
      class="mini"
      disabled={probing}
      title="ProbeGateways()：探候选网关的 10930..10939"
      on:click={() => dispatch("probe")}
    >
      {probing ? "探测中…" : "重探网关"}
    </button>
    <button class="mini" disabled={browsing} title="BrowseMDNS(3000)" on:click={() => dispatch("browse")}>
      {browsing ? "浏览中…" : "浏览 mDNS"}
    </button>
  </svelte:fragment>

  <div class="stack">
    <!-- 车机只能从探针入站连接的源地址得知手机在哪，所以生效地址与来源必须显式展示，
         否则用户没法判断「现在到底会连到哪台设备」。 -->
    <section>
      <div class="shead">
        <span class="eyebrow">手机地址</span>
        <span class="hint">{ADDR_POLICY_LABEL[phoneAddr.policy] || phoneAddr.policy}</span>
        <span class="spacer" />
        {#if phoneHistory.length > 0}
          <button
            class="mini"
            title="ForgetPhones()：清空学到的地址，换设备联调时用"
            on:click={() => dispatch("forgetPhones")}
          >
            忘记
          </button>
        {/if}
      </div>

      <div class="addrline">
        <Badge tone={addrTone} text={ADDR_SOURCE_LABEL[phoneAddr.source] || phoneAddr.source} />
        {#if phoneAddr.effective}
          <span class="addr mono sel">{phoneAddr.effective}</span>
        {:else}
          <span class="addr waiting">等手机来探 10930</span>
        {/if}
        {#if phoneAddr.manual && phoneAddr.source !== "manual"}
          <span class="meta mono">手填 {phoneAddr.manual}</span>
        {/if}
      </div>

      {#if phoneAddr.note}
        <div class="note">{phoneAddr.note}</div>
      {/if}

      {#if phoneHistory.length > 0}
        <div class="rows">
          {#each phoneHistory as p, i (p.ip)}
            <div class="r2" class:hitrow={p.ip === phoneAddr.effective}>
              <div class="r2a">
                <Badge tone={i === 0 ? "ok" : "neutral"} text={i === 0 ? "最近" : "历史"} />
                <span class="ip mono sel">{p.ip}</span>
                <span class="spacer" />
                <span class="rtt mono">×{p.count}</span>
                <span class="seen mono">{clock(p.lastAt)}</span>
              </div>
              <div class="r2b miss">
                {p.phoneType || "?"}{p.packageName ? ` · ${p.packageName}` : ""} · transport={p.transport} ·
                探针口 {p.probePort}
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <!-- 网关探针是发现真车的主路径：车机连上后就是 DHCP 网关，且对外只开探针口。 -->
    <section>
      <div class="shead">
        <span class="eyebrow">网关探针</span>
        <span class="tagprimary">主路径</span>
        <span class="hint mono">{gateway.portFrom}–{gateway.portTo} · {gateway.timeoutMs}ms</span>
        <span class="spacer" />
        <!-- 这个开关在 GUI 里改不出可见行为：扮演车机时启动与网络变化那两轮自动探测
             整轮跳过（README §7.3），关掉它只是把日志里的原因从「角色」换成「你关了」。
             留着是因为它就是 autoProbeGateway 唯一能在运行中改的入口，标题必须说实话。 -->
        <label
          class="autobox"
          title="自动探测开关 autoProbeGateway。车机角色下启动与网络变化那两轮本来就跳过（自己没必要探自己），所以在这里只影响日志措辞；真正会发探针的是左边的「重探网关」"
        >
          <input
            type="checkbox"
            checked={autoProbe}
            on:change={(e) => dispatch("autoProbe", e.currentTarget.checked)}
          />
          自动
        </label>
      </div>

      <div class="scanline">
        {#if gateway.running || probing}
          <Badge tone="active" text="探测中" />
        {:else if hits.length > 0}
          <Badge tone="ok" text={`命中 ${hits.length}`} />
        {:else if scanned}
          <Badge tone="fail" text="未发现" />
        {:else}
          <Badge tone="neutral" text="未探测" />
        {/if}
        {#if selfHits.length > 0}
          <Badge tone="neutral" text={`本机自己 ${selfHits.length}`} />
        {/if}
        {#if scanned}
          <span class="meta mono">
            {results.length} 候选 · {gateway.durationMs}ms · {clock(gateway.at)}
          </span>
          {#if gateway.trigger}
            <span class="meta">{TRIGGER_LABEL[gateway.trigger] || gateway.trigger}</span>
          {/if}
        {/if}
      </div>

      {#if gateway.ssidState === "vehicleHotspot"}
        <div class="ssid hot">已在车机热点 <span class="mono">{gateway.ssid}</span></div>
      {:else if gateway.ssidState === "other"}
        <div class="ssid">当前 Wi-Fi <span class="mono">{gateway.ssid}</span>，不像车机热点</div>
      {:else if scanned}
        <div class="ssid dim">读不到 SSID（平台/权限限制），仅按探针结果判断</div>
      {/if}

      {#if results.length === 0}
        <div class="empty">{scanned ? gateway.error || "没有候选地址" : "尚未探测"}</div>
      {:else}
        <div class="rows">
          {#each results as r (`${r.ip}-${r.source}`)}
            <div class="r2" class:hitrow={r.hit && !r.self} class:selfrow={r.hit && r.self}>
              <div class="r2a">
                <Badge tone={r.hit && !r.self ? "ok" : "neutral"} text={sourceLabel(r.source)} />
                <span class="ip mono sel">{r.ip}</span>
                {#if r.hit}
                  <span class="port mono">:{r.port}</span>
                  <span class="rtt mono">{r.rttMs}ms</span>
                {/if}
                <span class="spacer" />
                <!-- 命中行没有可执行动作：这个窗口固定当车机接收端，探到另一台车机
                     只是诊断结论（「这个网络里确实有车在应答 10930」）。要拿本机扮演
                     手机去连它得跑 zeeho-serve -role phone，那是 CLI 的事。 -->
                {#if r.hit && r.self}
                  <span class="selftag">本机自己</span>
                {/if}
              </div>
              {#if r.hit && r.self}
                <!-- 应答方是本进程自己（扮演车机时会 listen 探针口），拿它联调只会自己连自己。 -->
                <div class="r2b miss">
                  应答者在本机网卡 {r.selfIface} 上，不是车机；常见于 VPN 隧道被系统列成默认路由
                </div>
              {:else if r.hit}
                <div class="r2b mono sel">
                  ACK status={r.status || "—"} · reserved=0x{r.reserved.toString(16).padStart(8, "0")}{r.ackPayload
                    ? ` · ${r.ackPayload}`
                    : ""}
                </div>
              {:else}
                <div class="r2b miss">
                  {r.iface ? `${r.iface} · ` : ""}试了 {r.portsTried} 个端口：{r.error}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}

      {#if gateway.hint}
        <div class="hintbox" class:good={hits.length > 0}>{gateway.hint}</div>
      {/if}
    </section>

    <section>
      <div class="shead">
        <span class="eyebrow">监听端口</span>
        <span class="hint">{listening.length} 个</span>
      </div>
      {#if listening.length === 0}
        <div class="empty">未运行，没有监听</div>
      {:else}
        <div class="rows">
          {#each listening as l, i (`${l.label}-${i}`)}
            <div class="r2">
              <div class="r2a">
                <span class="lbl ell">{l.label}</span>
              </div>
              <div class="r2b mono sel">{l.addr}</div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section>
      <div class="shead">
        <span class="eyebrow">活跃连接</span>
        <span class="hint">local → remote</span>
      </div>
      {#if peers.length === 0}
        <div class="empty">没有已建立的连接</div>
      {:else}
        <div class="rows">
          {#each peers as p, i (`${p.label}-${i}`)}
            <div class="r2">
              <div class="r2a">
                <span class="lbl ell">{p.label}</span>
              </div>
              <div class="r2b mono sel">
                <span class="local">{p.local}</span>
                <span class="arrow">→</span>
                <span class="remote">{p.remote}</span>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section>
      <div class="shead">
        <span class="eyebrow">mDNS _EasyConn._tcp</span>
        <span class="hint">
          {mdns.length > 0 ? `${mdns.length} 个实例` : "点右上按钮浏览局域网"}
        </span>
      </div>
      {#if mdns.length === 0}
        <div class="empty">尚未浏览 / 没发现服务</div>
      {:else}
        <div class="rows">
          {#each mdns as m, i (`${m.instance}-${i}`)}
            <div class="r2">
              <div class="r2a">
                <Badge tone="accent" text={m.instance} />
                <span class="lbl mono ell">{m.host || ""}</span>
                <span class="spacer" />
                <span class="port mono">:{m.port}</span>
                <span class="seen mono">{clock(m.seenAt)}</span>
              </div>
              <div class="r2b mono sel">{(m.addrs || []).join("  ") || "—"}</div>
              {#if m.txt && m.txt.length > 0}
                <div class="r2b txt mono sel" title={m.txt.join("\n")}>TXT {m.txt.join(" · ")}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </section>

    <section>
      <div class="shead">
        <span class="eyebrow">本机网卡</span>
        <span class="hint">
          手机应该连这里的某个 IP{hiddenNics > 0 ? ` · 已隐藏 ${hiddenNics} 个无地址/未启用` : ""}
        </span>
        <span class="spacer" />
        <button class="mini" on:click={() => dispatch("interfaces")}>刷新</button>
      </div>
      {#if usable.length === 0}
        <div class="empty">没有可用网卡</div>
      {:else}
        <div class="rows">
          {#each usable as nic (nic.name)}
            <div class="r2" class:dimrow={nic.tunnel}>
              <div class="r2a">
                <span class="nic mono">{nic.name}</span>
                {#if nic.tunnel}
                  <span class="selftag">隧道</span>
                {/if}
              </div>
              <div class="r2b mono sel">{nic.addrs.join("  ") || "—"}</div>
            </div>
          {/each}
        </div>
      {/if}
      {#if tunnelNics.length > 0}
        <!-- 隧道卡上的地址手机连不到，回连时被系统挑成源地址也一样发不出去。 -->
        <div class="hintbox">
          标了「隧道」的是 Clash / VPN 的 TUN 网卡：别把它的地址填进手机。回连手机一直超时时，
          在配置里把「回连源地址」设成真实网卡（如 en0），或启动前设 ZEEHO_CAST_DIAL_BIND=en0。
        </div>
      {/if}
    </section>
  </div>
</Panel>

<style>
  /* 四个小节在宽度够时并排，窄了自动落成一列 */
  .stack {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(228px, 1fr));
    gap: 9px 12px;
    align-items: start;
  }

  .shead {
    display: flex;
    align-items: baseline;
    gap: 6px;
    padding-bottom: 3px;
    border-bottom: 1px solid var(--line);
    margin-bottom: 2px;
  }

  .mini {
    padding: 2px 6px;
    font-size: 10px;
  }

  /* 两行式条目：第一行是「谁 + 什么」，第二行是地址。
     面板可能只有 200px 宽，用表格排会把 IP 截断，这里让地址独占一行并允许折行。 */
  .rows {
    display: flex;
    flex-direction: column;
  }

  .r2 {
    padding: 2px 0 3px;
    border-bottom: 1px solid var(--line-soft);
  }

  .r2:last-child {
    border-bottom: none;
  }

  .r2a {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  .r2b {
    padding-left: 4px;
    font-size: 10px;
    color: var(--fg-dim);
    word-break: break-all;
  }

  .lbl {
    font-size: 10px;
    color: var(--fg-mute);
    min-width: 0;
  }

  .port {
    font-size: 10px;
    color: var(--accent);
  }

  .seen {
    font-size: 9px;
    color: var(--fg-faint);
  }

  .local {
    color: var(--fg-mute);
  }

  .arrow {
    color: var(--accent);
    margin: 0 2px;
  }

  .remote {
    color: var(--fg);
  }

  .nic {
    font-size: 10px;
    color: var(--fg-dim);
    font-weight: 600;
  }

  .txt {
    font-size: 9px;
    color: var(--fg-faint);
  }

  /* ---- 网关探针 ---- */

  .tagprimary {
    font-size: 8px;
    letter-spacing: 0.06em;
    padding: 0 3px;
    border: 1px solid var(--accent);
    border-radius: 2px;
    color: var(--accent);
    text-transform: uppercase;
  }

  .autobox {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 10px;
    color: var(--fg-mute);
    cursor: pointer;
    user-select: none;
  }

  .autobox input {
    width: 11px;
    height: 11px;
    accent-color: var(--accent);
    cursor: pointer;
  }

  .scanline {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
    flex-wrap: wrap;
  }

  .meta {
    font-size: 9px;
    color: var(--fg-faint);
  }

  .ssid {
    font-size: 10px;
    color: var(--fg-mute);
    padding: 1px 0 2px;
  }

  .ssid.hot {
    color: var(--ok);
  }

  .ssid.dim {
    color: var(--fg-faint);
  }

  /* 隧道网卡列在这里只是为了让人认出它，别和真正能用的网卡抢注意力。 */
  .dimrow {
    opacity: 0.55;
  }

  /* 探到自己不是命中，用中性色标出来，别和真车抢注意力。 */
  .selfrow {
    border-left: 2px solid var(--line);
    padding-left: 4px;
    margin-left: -4px;
  }

  .selftag {
    font-size: 9px;
    padding: 0 4px;
    border: 1px solid var(--line);
    border-radius: 2px;
    color: var(--fg-faint);
  }

  /* 命中的行要一眼看到：这是整个自动发现流程的目标。 */
  .hitrow {
    background: color-mix(in srgb, var(--ok) 9%, transparent);
    border-left: 2px solid var(--ok);
    padding-left: 4px;
    margin-left: -4px;
  }

  .ip {
    font-size: 10px;
    color: var(--fg);
  }

  .rtt {
    font-size: 9px;
    color: var(--fg-faint);
  }

  .miss {
    font-size: 9px;
    color: var(--fg-faint);
  }

  .hintbox {
    margin-top: 3px;
    padding: 3px 5px;
    border: 1px solid var(--line);
    border-left: 2px solid var(--warn);
    border-radius: 2px;
    font-size: 10px;
    line-height: 1.45;
    color: var(--fg-mute);
    background: var(--bg-sunken, transparent);
  }

  .hintbox.good {
    border-left-color: var(--ok);
  }

  /* ---- 手机地址 ---- */

  .addrline {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
    flex-wrap: wrap;
  }

  .addr {
    font-size: 12px;
    font-weight: 600;
    color: var(--fg);
  }

  .addr.waiting {
    font-size: 10px;
    font-weight: 400;
    color: var(--fg-faint);
  }

  .note {
    font-size: 9px;
    line-height: 1.45;
    color: var(--fg-faint);
    padding-bottom: 2px;
  }
</style>
