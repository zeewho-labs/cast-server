<script lang="ts">
  /** 通用面板容器：标题栏 + 可折叠正文。scroll=true 时正文自己滚，不把外层撑高。 */
  export let title: string;
  export let sub = "";
  export let collapsible = false;
  export let collapsed = false;
  /** 正文内部滚动（日志、时序这类内容不定高的面板要开）。 */
  export let scroll = false;
  /** 去掉正文内边距，让子组件自己贴边（日志表格用）。 */
  export let flush = false;
  /** 在父级 grid 里占满剩余高度。 */
  export let grow = false;
  /** 标题左侧的状态色条，用来暗示这块的健康度。 */
  export let accent: "none" | "ok" | "active" | "fail" | "accent" = "none";

  const toggle = () => {
    if (collapsible) collapsed = !collapsed;
  };
</script>

<section class="panel" class:grow class:collapsed data-accent={accent}>
  <header>
    <!-- 折叠触发做成真 button：键盘可达，也不会把 actions 里的点击一起吞掉 -->
    <svelte:element
      this={collapsible ? "button" : "div"}
      class="htitle"
      class:clickable={collapsible}
      aria-expanded={collapsible ? !collapsed : undefined}
      on:click={toggle}
    >
      {#if collapsible}
        <span class="caret" class:open={!collapsed}>▸</span>
      {/if}
      <h3>{title}</h3>
      {#if sub}<span class="sub mono ell">{sub}</span>{/if}
    </svelte:element>
    <span class="spacer" />
    {#if $$slots.actions}
      <div class="actions">
        <slot name="actions" />
      </div>
    {/if}
  </header>
  {#if !collapsed}
    <div class="body" class:scroll class:flush>
      <slot />
    </div>
  {/if}
</section>

<style>
  .panel {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    background: var(--bg-panel);
    border: 1px solid var(--line);
    border-radius: 4px;
    min-height: 0;
    min-width: 0;
    overflow: hidden;
  }

  .panel.collapsed {
    grid-template-rows: auto;
  }

  .panel.grow {
    height: 100%;
  }

  header {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 5px 8px 5px 9px;
    background: var(--bg-head);
    border-bottom: 1px solid var(--line);
    min-height: 27px;
    position: relative;
  }

  .panel.collapsed header {
    border-bottom: none;
  }

  /* 左侧 2px 状态条：不占空间但能扫出哪块出事了 */
  header::before {
    content: "";
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    width: 2px;
    background: transparent;
  }

  .panel[data-accent="ok"] header::before {
    background: var(--ok);
  }
  .panel[data-accent="active"] header::before {
    background: var(--active);
  }
  .panel[data-accent="fail"] header::before {
    background: var(--fail);
  }
  .panel[data-accent="accent"] header::before {
    background: var(--accent);
  }

  .htitle {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    padding: 0;
    margin: 0;
    background: none;
    border: none;
    border-radius: 2px;
    color: inherit;
    text-align: left;
  }

  .htitle.clickable {
    cursor: pointer;
    padding: 1px 3px;
    margin: -1px -3px;
  }

  .htitle.clickable:hover {
    background: var(--bg-raise);
  }

  h3 {
    font-size: 11px;
    letter-spacing: 0.03em;
    color: var(--fg);
    white-space: nowrap;
  }

  .sub {
    font-size: 10px;
    color: var(--fg-mute);
  }

  .caret {
    font-size: 8px;
    color: var(--fg-mute);
    transition: transform 110ms ease-out;
    display: inline-block;
    width: 8px;
  }

  .caret.open {
    transform: rotate(90deg);
  }

  .actions {
    display: flex;
    align-items: center;
    gap: 5px;
    flex: 0 0 auto;
  }

  /* 操作区不参与压缩：窄面板下先牺牲副标题，别把按钮文字切一半 */
  .actions > :global(*) {
    flex: 0 0 auto;
  }

  .body {
    padding: 8px 9px 9px;
    min-height: 0;
    min-width: 0;
  }

  .body.flush {
    padding: 0;
  }

  .body.scroll {
    overflow: auto;
  }
</style>
