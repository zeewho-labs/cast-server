<script lang="ts">
  import { createEventDispatcher } from "svelte";
  import type { FieldDef } from "../../lib/fields";
  import { parseIntish } from "../../lib/format";
  import Toggle from "./Toggle.svelte";

  /** 单个配置字段。受控组件：值变化只往上抛，保存与归一化都在 ConfigPanel 里做。 */
  export let def: FieldDef;
  export let value: string | number | boolean;
  export let disabled = false;

  const dispatch = createEventDispatcher<{
    change: { key: string; value: string | number | boolean };
  }>();

  const emit = (v: string | number | boolean) => dispatch("change", { key: def.key, value: v });

  $: numValue = typeof value === "number" ? value : 0;
  $: strValue = value == null ? "" : String(value);
  $: boolValue = value === true;
  /** select 的选项值可能是数字，需要在回写时转回去。 */
  $: numericSelect = def.options != null && typeof def.options[0]?.value === "number";

  function onText(e: Event) {
    emit((e.currentTarget as HTMLInputElement).value);
  }

  function onNumber(e: Event) {
    const el = e.currentTarget as HTMLInputElement;
    const n = el.valueAsNumber;
    if (Number.isNaN(n)) {
      // 清空输入框时回退成 0，交给后端 Normalize 补默认值
      emit(0);
      return;
    }
    emit(n);
  }

  /** hex 字段：十进制与 0x 两种写法都收，方便直接从抓包里粘。 */
  function onHex(e: Event) {
    const el = e.currentTarget as HTMLInputElement;
    const n = parseIntish(el.value);
    if (n == null) {
      el.value = String(numValue);
      return;
    }
    emit(n >>> 0);
  }

  function onSelect(e: Event) {
    const raw = (e.currentTarget as HTMLSelectElement).value;
    emit(numericSelect ? Number(raw) : raw);
  }
</script>

<div class="field" class:wide={def.wide} class:bool={def.kind === "bool"}>
  {#if def.kind === "bool"}
    <Toggle
      checked={boolValue}
      {disabled}
      label={def.label}
      title={def.hint || def.label}
      on:change={(e) => emit(e.detail)}
    />
  {:else}
    <div class="head">
      <span class="label ell" title={def.label}>{def.label}</span>
      {#if def.readout}
        <span class="readout mono" title="换算读数">{def.readout(numValue)}</span>
      {/if}
    </div>
    {#if def.kind === "select"}
      <select {disabled} value={strValue} on:change={onSelect} title={def.hint || ""}>
        {#each def.options || [] as opt (opt.value)}
          <option value={String(opt.value)}>{opt.label}</option>
        {/each}
      </select>
    {:else if def.kind === "number"}
      <input
        type="number"
        {disabled}
        min={def.min}
        max={def.max}
        value={numValue}
        placeholder={def.placeholder || ""}
        title={def.hint || ""}
        on:change={onNumber}
      />
    {:else if def.kind === "hex"}
      <input
        type="text"
        spellcheck="false"
        autocomplete="off"
        {disabled}
        value={numValue}
        placeholder={def.placeholder || "十进制或 0x…"}
        title={def.hint || ""}
        on:change={onHex}
      />
    {:else}
      <input
        type="text"
        spellcheck="false"
        autocomplete="off"
        {disabled}
        value={strValue}
        placeholder={def.placeholder || ""}
        title={def.hint || ""}
        on:change={onText}
      />
    {/if}
  {/if}
  {#if def.hint}
    <p class="hint">{def.hint}</p>
  {/if}
</div>

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .field.wide {
    grid-column: 1 / -1;
  }

  .field.bool {
    grid-column: 1 / -1;
    padding: 1px 0;
  }

  .head {
    display: flex;
    align-items: baseline;
    gap: 5px;
    min-width: 0;
  }

  .label {
    font-size: 10px;
    color: var(--fg-dim);
    flex: 1 1 auto;
  }

  .readout {
    font-size: 9px;
    color: var(--accent);
    opacity: 0.85;
    flex: 0 0 auto;
  }

  .hint {
    margin: 0;
    font-size: 9.5px;
    line-height: 1.35;
    color: var(--fg-faint);
  }

  /* 布尔字段的说明缩进，跟开关轨道对齐 */
  .field.bool .hint {
    padding-left: 30px;
  }
</style>
