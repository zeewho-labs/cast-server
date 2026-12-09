<script lang="ts">
  import { createEventDispatcher } from "svelte";

  /** 布尔开关。受控组件：只发 change，由父级决定要不要真的改。 */
  export let checked = false;
  export let disabled = false;
  export let label = "";
  export let title = "";

  const dispatch = createEventDispatcher<{ change: boolean }>();

  function flip() {
    if (disabled) return;
    dispatch("change", !checked);
  }
</script>

<button
  type="button"
  class="toggle"
  class:on={checked}
  {disabled}
  {title}
  role="switch"
  aria-checked={checked}
  on:click={flip}
>
  <span class="track"><span class="knob" /></span>
  {#if label}<span class="label">{label}</span>{/if}
</button>

<style>
  .toggle {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    background: none;
    border: none;
    padding: 1px 0;
    color: var(--fg-dim);
    font-size: 11px;
  }

  .toggle:hover:not(:disabled) {
    background: none;
    color: var(--fg);
  }

  .track {
    position: relative;
    width: 24px;
    height: 13px;
    flex: 0 0 auto;
    border-radius: 7px;
    background: #161c26;
    border: 1px solid var(--line-strong);
    transition: background 110ms linear, border-color 110ms linear;
  }

  .knob {
    position: absolute;
    top: 1px;
    left: 1px;
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: var(--fg-mute);
    transition: transform 110ms cubic-bezier(0.3, 0.7, 0.4, 1), background 110ms linear;
  }

  .toggle.on .track {
    background: rgba(34, 211, 238, 0.18);
    border-color: var(--accent-deep);
  }

  .toggle.on .knob {
    transform: translateX(11px);
    background: var(--accent);
  }

  .toggle:disabled {
    opacity: 0.4;
  }

  .label {
    text-align: left;
  }
</style>
