<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import type { session } from "../../wailsjs/go/models";
  import { GROUPS, type FieldDef } from "../lib/fields";
  import Badge from "./ui/Badge.svelte";
  import Field from "./ui/Field.svelte";

  export let config: session.Config;
  /** 运行中后端拒绝改配置，整块设为只读。 */
  export let locked = false;
  export let saving = false;

  const dispatch = createEventDispatcher<{ commit: session.Config; defaults: void }>();

  type CfgRecord = Record<string, string | number | boolean>;
  const rec = (c: session.Config): CfgRecord => c as unknown as CfgRecord;

  /** 本地草稿。文本/数字在 change（失焦或回车）时提交，开关与下拉即时提交。 */
  let draft: session.Config = { ...config };
  let synced: session.Config = config;

  // config prop 换了新引用（保存成功回填、切端口变体、恢复默认）就重置草稿。
  $: if (config !== synced) {
    synced = config;
    draft = { ...config };
  }

  $: dirtyKeys = ((): Record<string, boolean> => {
    const out: Record<string, boolean> = {};
    const a = rec(draft);
    const b = rec(config);
    for (const k of Object.keys(a)) {
      if (a[k] !== b[k]) out[k] = true;
    }
    return out;
  })();

  $: dirtyCount = Object.keys(dirtyKeys).length;

  function onFieldChange(e: CustomEvent<{ key: string; value: string | number | boolean }>) {
    const { key, value } = e.detail;
    if (rec(draft)[key] === value) return;
    draft = { ...draft, [key]: value } as session.Config;
    dispatch("commit", draft);
  }

  // ---- 折叠状态：默认只展开车机联调最常动的两组，其余按需展开 ----
  let open: Record<string, boolean> = { conn: true, capture: true };

  const toggleGroup = (id: string) => (open = { ...open, [id]: !open[id] });
  const setAll = (v: boolean) => {
    const next: Record<string, boolean> = {};
    for (const g of GROUPS) next[g.id] = v;
    open = next;
  };

  // ---- 字段检索：60+ 字段靠肉眼找太慢 ----
  let query = "";
  $: needle = query.trim().toLowerCase();

  function hit(f: FieldDef): boolean {
    if (!needle) return true;
    return (
      f.key.toLowerCase().indexOf(needle) >= 0 ||
      f.label.toLowerCase().indexOf(needle) >= 0 ||
      (f.hint || "").toLowerCase().indexOf(needle) >= 0
    );
  }

  $: view = GROUPS.map((g) => {
    const fields = needle ? g.fields.filter(hit) : g.fields;
    return {
      group: g,
      fields,
      // 检索时强制展开命中的分组，否则结果藏在折叠里等于没搜
      expanded: needle ? fields.length > 0 : open[g.id] === true,
      dirty: fields.some((f) => dirtyKeys[f.key]),
    };
  });
</script>

<div class="wrap">
  <div class="bar">
    <input
      class="q"
      type="text"
      placeholder="检索字段 / 说明…"
      spellcheck="false"
      bind:value={query}
    />
    {#if query}
      <button class="mini" title="清空检索" on:click={() => (query = "")}>✕</button>
    {/if}
    <button class="mini" title="展开全部分组" on:click={() => setAll(true)}>展开</button>
    <button class="mini" title="折叠全部分组" on:click={() => setAll(false)}>折叠</button>
    <button
      class="mini danger"
      title="拉取出厂配置并保存（DefaultConfig → UpdateConfig）"
      disabled={locked || saving}
      on:click={() => dispatch("defaults")}>恢复默认</button
    >
  </div>

  <div class="statusline">
    {#if locked}
      <Badge tone="active" text="只读" title="运行中不能改配置" />
      <span class="hint">运行中配置已锁定，停止后可编辑。</span>
    {:else if saving}
      <Badge tone="accent" text="保存中" />
      <span class="hint">UpdateConfig 进行中…</span>
    {:else if dirtyCount > 0}
      <Badge tone="fail" text={`未保存 ${dirtyCount}`} />
      <button class="mini" on:click={() => dispatch("commit", draft)}>重试保存</button>
      <span class="hint">上次保存被后端拒绝，值仍是你输入的。</span>
    {:else}
      <Badge tone="ok" text="已同步" />
      <span class="hint">失焦即保存，后端会归一化后回填。</span>
    {/if}
  </div>

  {#each view as v (v.group.id)}
    <section class="group">
      <button class="ghead" on:click={() => toggleGroup(v.group.id)} title={v.group.hint}>
        <span class="caret" class:open={v.expanded}>▸</span>
        <span class="gtitle">{v.group.title}</span>
        {#if v.dirty}<span class="dot" title="有未保存的改动" />{/if}
        <span class="spacer" />
        <span class="count mono">{v.fields.length}</span>
      </button>
      {#if v.expanded}
        <p class="ghint">{v.group.hint}</p>
        <div class="fields">
          {#each v.fields as f (f.key)}
            <Field
              def={f}
              value={rec(draft)[f.key]}
              disabled={locked || saving}
              on:change={onFieldChange}
            />
          {/each}
        </div>
      {/if}
    </section>
  {/each}

  {#if needle && view.every((v) => v.fields.length === 0)}
    <div class="empty">没有匹配「{query}」的字段</div>
  {/if}
</div>

<style>
  .wrap {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .bar {
    display: flex;
    align-items: center;
    gap: 4px;
    position: sticky;
    top: 0;
    z-index: 2;
    padding-bottom: 5px;
    margin-bottom: -1px;
    background: var(--bg-panel);
  }

  .q {
    flex: 1 1 auto;
    font-family: var(--sans);
  }

  .mini {
    flex: 0 0 auto;
    padding: 3px 6px;
    font-size: 10px;
  }

  .mini.danger:hover:not(:disabled) {
    color: var(--fail);
    border-color: rgba(255, 84, 112, 0.45);
  }

  .statusline {
    display: flex;
    align-items: center;
    gap: 5px;
    padding: 3px 5px;
    background: var(--bg-raise);
    border: 1px solid var(--line);
    border-radius: 3px;
    min-height: 22px;
  }

  .statusline .hint {
    flex: 1 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .group {
    border: 1px solid var(--line);
    border-radius: 3px;
    background: rgba(255, 255, 255, 0.008);
    overflow: hidden;
  }

  .ghead {
    display: flex;
    align-items: center;
    gap: 5px;
    width: 100%;
    padding: 4px 6px;
    background: var(--bg-head);
    border: none;
    border-radius: 0;
    text-align: left;
  }

  .ghead:hover {
    background: var(--bg-raise);
  }

  .gtitle {
    font-size: 11px;
    font-weight: 600;
    color: var(--fg);
    white-space: nowrap;
  }

  .caret {
    font-size: 8px;
    color: var(--fg-mute);
    width: 8px;
    display: inline-block;
    transition: transform 110ms ease-out;
  }

  .caret.open {
    transform: rotate(90deg);
  }

  .count {
    font-size: 9px;
    color: var(--fg-faint);
  }

  .dot {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--fail);
    flex: 0 0 auto;
  }

  .ghint {
    margin: 0;
    padding: 5px 7px 0;
    font-size: 9.5px;
    line-height: 1.4;
    color: var(--fg-faint);
  }

  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(118px, 1fr));
    gap: 7px 8px;
    padding: 6px 7px 8px;
  }
</style>
