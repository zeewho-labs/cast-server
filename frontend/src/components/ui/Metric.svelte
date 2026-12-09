<script lang="ts">
  /** 大数字读数卡。异常计数用 tone="fail" 高亮 —— 那代表协议层出问题了。 */
  export let label: string;
  export let value: string;
  export let unit = "";
  export let tone: "normal" | "accent" | "ok" | "fail" | "mute" = "normal";
  export let title = "";
</script>

<div class="metric" data-tone={tone} {title}>
  <div class="label">{label}</div>
  <div class="value mono">
    {value}{#if unit}<span class="unit">{unit}</span>{/if}
  </div>
</div>

<style>
  .metric {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 5px 7px;
    background: var(--bg-raise);
    border: 1px solid var(--line);
    border-radius: 3px;
    min-width: 0;
  }

  .label {
    font-size: 9px;
    letter-spacing: 0.06em;
    text-transform: uppercase;
    color: var(--fg-mute);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .value {
    font-size: 17px;
    font-weight: 600;
    line-height: 1.15;
    color: var(--fg);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .unit {
    font-size: 9px;
    font-weight: 500;
    color: var(--fg-mute);
    margin-left: 3px;
  }

  .metric[data-tone="accent"] .value {
    color: var(--accent);
  }
  .metric[data-tone="ok"] .value {
    color: var(--ok);
  }
  .metric[data-tone="mute"] .value {
    color: var(--fg-mute);
  }
  .metric[data-tone="fail"] {
    border-color: rgba(255, 84, 112, 0.45);
    background: var(--fail-wash);
  }
  .metric[data-tone="fail"] .value {
    color: var(--fail);
  }
  .metric[data-tone="fail"] .label {
    color: var(--fail);
    opacity: 0.8;
  }
</style>
