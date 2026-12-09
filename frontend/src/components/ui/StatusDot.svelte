<script lang="ts">
  /** 状态灯。active 会呼吸，用来区分「正在等」和「已完成」。 */
  export let status: "pending" | "active" | "ok" | "fail" | "skipped" = "pending";
  export let size = 8;
  export let title = "";
</script>

<span
  class="dot"
  data-status={status}
  {title}
  style="--dot-size:{size}px"
/>

<style>
  .dot {
    display: inline-block;
    width: var(--dot-size);
    height: var(--dot-size);
    border-radius: 50%;
    flex: 0 0 auto;
    background: var(--pending);
    box-shadow: none;
  }

  .dot[data-status="ok"] {
    background: var(--ok);
    box-shadow: 0 0 5px rgba(53, 208, 127, 0.5);
  }

  .dot[data-status="active"] {
    background: var(--active);
    box-shadow: 0 0 6px rgba(240, 180, 41, 0.6);
    animation: breathe 1.1s ease-in-out infinite;
  }

  .dot[data-status="fail"] {
    background: var(--fail);
    box-shadow: 0 0 6px rgba(255, 84, 112, 0.6);
  }

  .dot[data-status="skipped"] {
    background: transparent;
    border: 1px solid var(--skip);
  }

  .dot[data-status="pending"] {
    background: transparent;
    border: 1px solid var(--pending);
  }

  @keyframes breathe {
    0%,
    100% {
      opacity: 1;
    }
    50% {
      opacity: 0.35;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .dot[data-status="active"] {
      animation: none;
    }
  }
</style>
