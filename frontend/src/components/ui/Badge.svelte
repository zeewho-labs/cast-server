<script lang="ts">
  /** 等宽小徽标，用于 level / role / tag / 状态词。tone 控制配色。 */
  export let tone:
    | "neutral"
    | "accent"
    | "ok"
    | "active"
    | "fail"
    | "skip"
    | "tx"
    | "rx"
    | "debug" = "neutral";
  export let text = "";
  export let title = "";
  /** solid：填充色块（强调）；否则是描边 + 淡底。 */
  export let solid = false;
</script>

<span class="badge mono" class:solid data-tone={tone} {title}>{text}<slot /></span>

<style>
  .badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    height: 14px;
    padding: 0 4px;
    font-size: 9px;
    font-weight: 600;
    letter-spacing: 0.03em;
    border-radius: 2px;
    border: 1px solid;
    white-space: nowrap;
    flex: 0 0 auto;
  }

  .badge[data-tone="neutral"] {
    color: var(--fg-dim);
    border-color: var(--line-strong);
    background: rgba(255, 255, 255, 0.02);
  }
  .badge[data-tone="debug"] {
    color: var(--fg-mute);
    border-color: var(--line);
    background: transparent;
  }
  .badge[data-tone="accent"] {
    color: var(--accent);
    border-color: rgba(34, 211, 238, 0.35);
    background: var(--accent-wash);
  }
  .badge[data-tone="ok"] {
    color: var(--ok);
    border-color: rgba(53, 208, 127, 0.35);
    background: var(--ok-wash);
  }
  .badge[data-tone="active"] {
    color: var(--active);
    border-color: rgba(240, 180, 41, 0.38);
    background: var(--active-wash);
  }
  .badge[data-tone="fail"] {
    color: var(--fail);
    border-color: rgba(255, 84, 112, 0.4);
    background: var(--fail-wash);
  }
  .badge[data-tone="skip"] {
    color: #9b8dff;
    border-color: rgba(155, 141, 255, 0.32);
    background: rgba(155, 141, 255, 0.1);
  }
  .badge[data-tone="tx"] {
    color: var(--tx);
    border-color: rgba(34, 211, 238, 0.3);
    background: rgba(34, 211, 238, 0.08);
  }
  .badge[data-tone="rx"] {
    color: var(--rx);
    border-color: rgba(185, 140, 255, 0.3);
    background: rgba(185, 140, 255, 0.08);
  }

  .badge.solid[data-tone="ok"] {
    color: #04180d;
    background: var(--ok);
    border-color: var(--ok);
  }
  .badge.solid[data-tone="fail"] {
    color: #1d0409;
    background: var(--fail);
    border-color: var(--fail);
  }
  .badge.solid[data-tone="active"] {
    color: #1c1302;
    background: var(--active);
    border-color: var(--active);
  }
  .badge.solid[data-tone="accent"] {
    color: #021317;
    background: var(--accent);
    border-color: var(--accent);
  }
</style>
