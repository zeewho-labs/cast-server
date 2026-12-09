<script lang="ts">
  import { afterUpdate, createEventDispatcher, onDestroy } from 'svelte';
  import { copyTextToClipboard } from '../lib/bridgeInstall';
  import type { LogEntry } from '../lib/protocol';

  export let open = false;
  export let entries: LogEntry[] = [];

  type LogFilter = 'all' | 'warn' | 'err';

  const dispatch = createEventDispatcher<{
    clear: void;
    close: void;
  }>();

  let filter: LogFilter = 'all';
  let bodyEl: HTMLDivElement | null = null;
  let stickToBottom = true;
  let copied = false;
  let copyTimer: number | null = null;

  $: if (open) {
    stickToBottom = true;
  }

  $: filtered =
    filter === 'err'
      ? entries.filter((e) => e.level === 'error')
      : filter === 'warn'
        ? entries.filter((e) => e.level === 'warn' || e.level === 'error')
        : entries;

  function formatTs(tsMs: number): string {
    const d = new Date(tsMs);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    const ms = String(d.getMilliseconds()).padStart(3, '0');
    return `${hh}:${mm}:${ss}.${ms}`;
  }

  function tagColorClass(tag: string): string {
    const u = tag.toUpperCase();
    if (u === 'PROBE') return 'tag-probe';
    if (u === 'MDNS') return 'tag-mdns';
    if (u === 'PXC' || u === 'CTRL' || u === 'TOUCH') return 'tag-cyan';
    if (u === 'DATA' || u === 'MEDIA') return 'tag-media';
    return 'tag-sys';
  }

  function handleScroll(): void {
    if (!bodyEl) return;
    const distanceFromBottom =
      bodyEl.scrollHeight - bodyEl.scrollTop - bodyEl.clientHeight;
    stickToBottom = distanceFromBottom <= 20;
  }

  async function copyLogs(): Promise<void> {
    if (filtered.length === 0) return;
    const text = filtered
      .map(
        (e) =>
          `${formatTs(e.ts)} [${e.level.toUpperCase()}] [${e.tag || 'SYS'}] ${e.msg}`
      )
      .join('\n');
    await copyTextToClipboard(text);
    copied = true;
    if (copyTimer !== null) window.clearTimeout(copyTimer);
    copyTimer = window.setTimeout(() => {
      copied = false;
      copyTimer = null;
    }, 1200);
  }

  afterUpdate(() => {
    if (open && bodyEl && stickToBottom) {
      bodyEl.scrollTop = bodyEl.scrollHeight;
    }
  });

  onDestroy(() => {
    if (copyTimer !== null) window.clearTimeout(copyTimer);
  });
</script>

{#if open}
  <section class="log-drawer" aria-label="Log">
    <div class="drawer-head">
      <span class="head-title">Log</span>

      <div class="filter-seg" role="group" aria-label="Filter">
        <button
          type="button"
          class="filter-btn"
          class:active={filter === 'all'}
          aria-pressed={filter === 'all'}
          on:click={() => {
            filter = 'all';
            stickToBottom = true;
          }}
        >
          All
        </button>
        <button
          type="button"
          class="filter-btn filter-warn"
          class:active={filter === 'warn'}
          aria-pressed={filter === 'warn'}
          on:click={() => {
            filter = 'warn';
            stickToBottom = true;
          }}
        >
          Warn
        </button>
        <button
          type="button"
          class="filter-btn filter-err"
          class:active={filter === 'err'}
          aria-pressed={filter === 'err'}
          on:click={() => {
            filter = 'err';
            stickToBottom = true;
          }}
        >
          Err
        </button>
      </div>

      <div class="head-actions">
        <button
          type="button"
          class="action-pill"
          class:copied
          disabled={filtered.length === 0}
          on:click={copyLogs}
        >
          {#if copied}
            <svg viewBox="0 0 12 12" width="11" height="11" fill="none" aria-hidden="true">
              <path
                d="M2.2 6.4L4.7 8.9L9.8 3.3"
                stroke="currentColor"
                stroke-width="1.5"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          {:else}
            <span>Copy</span>
          {/if}
        </button>

        <button
          type="button"
          class="action-pill clear-pill"
          disabled={entries.length === 0}
          on:click={() => dispatch('clear')}
        >
          Clear
        </button>

        <button
          type="button"
          class="close-btn"
          aria-label="Close"
          on:click={() => dispatch('close')}
        >
          <svg viewBox="0 0 12 12" width="11" height="11" fill="none" aria-hidden="true">
            <path
              d="M3 3L9 9M9 3L3 9"
              stroke="currentColor"
              stroke-width="1.5"
              stroke-linecap="round"
            />
          </svg>
        </button>
      </div>
    </div>

    <div class="log-body mono" bind:this={bodyEl} on:scroll={handleScroll}>
      {#if filtered.length === 0}
        <div class="empty-state">--</div>
      {:else}
        {#each filtered as entry (entry.seq)}
          <div
            class="log-row"
            class:row-warn={entry.level === 'warn'}
            class:row-err={entry.level === 'error'}
          >
            <span class="col-ts">{formatTs(entry.ts)}</span>
            <span
              class="col-bar"
              class:lvl-debug={entry.level === 'debug'}
              class:lvl-info={entry.level === 'info'}
              class:lvl-warn={entry.level === 'warn'}
              class:lvl-err={entry.level === 'error'}
            />
            <span class="col-tag {tagColorClass(entry.tag || 'SYS')}">
              {(entry.tag || 'SYS').toUpperCase()}
            </span>
            <span class="col-msg">{entry.msg}</span>
          </div>
        {/each}
      {/if}
    </div>
  </section>
{/if}

<style>
  .log-drawer {
    position: fixed;
    bottom: 70px;
    left: 50%;
    transform: translate3d(-50%, 0, 0);
    z-index: 34;
    width: min(760px, calc(100vw - 32px));
    height: 220px;
    border-radius: 16px;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    background: var(--hud-popover);
    backdrop-filter: blur(24px) saturate(160%);
    -webkit-backdrop-filter: blur(24px) saturate(160%);
    border: 1px solid var(--hairline-strong);
    box-shadow:
      0 24px 64px rgba(0, 0, 0, 0.86),
      inset 0 1px 0 var(--hairline-specular);
    animation: drawer-in 170ms var(--ease-expo) forwards;
    will-change: transform, opacity;
  }

  @keyframes drawer-in {
    from {
      opacity: 0;
      transform: translate3d(-50%, 8px, 0) scale(0.985);
    }
    to {
      opacity: 1;
      transform: translate3d(-50%, 0, 0) scale(1);
    }
  }

  .drawer-head {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 34px;
    padding: 0 8px 0 12px;
    border-bottom: 1px solid var(--hairline);
    flex-shrink: 0;
  }

  .head-title {
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .filter-seg {
    display: inline-flex;
    align-items: center;
    height: 22px;
    padding: 2px;
    border-radius: 9999px;
    background: var(--hud-well);
    border: 1px solid rgba(255, 255, 255, 0.06);
    gap: 2px;
  }

  .filter-btn {
    height: 16px;
    padding: 0 8px;
    border-radius: 9999px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    transition:
      background 140ms ease,
      color 140ms ease;
  }

  .filter-btn:hover:not(.active) {
    color: var(--ink-primary);
  }

  .filter-btn.active {
    background: var(--hud-well-active);
    color: var(--ink-primary);
  }

  .filter-btn.filter-warn.active {
    background: rgba(245, 183, 49, 0.18);
    color: var(--state-listening);
  }

  .filter-btn.filter-err.active {
    background: rgba(255, 71, 102, 0.2);
    color: #ff8fa3;
  }

  .head-actions {
    margin-left: auto;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .action-pill {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 44px;
    height: 22px;
    padding: 0 8px;
    border-radius: 9999px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--hud-well);
    border: 1px solid transparent;
    transition:
      background 140ms ease,
      color 140ms ease,
      border-color 140ms ease,
      opacity 140ms ease;
  }

  .action-pill:hover:not(:disabled) {
    background: var(--hud-well-active);
    color: var(--ink-primary);
  }

  .action-pill:disabled {
    opacity: 0.35;
  }

  .action-pill.copied {
    color: var(--state-streaming);
    border-color: rgba(46, 229, 157, 0.48);
  }

  .action-pill.clear-pill:hover:not(:disabled) {
    color: var(--state-error);
    border-color: rgba(255, 71, 102, 0.35);
  }

  .close-btn {
    width: 22px;
    height: 22px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    transition:
      background 140ms ease,
      color 140ms ease;
  }

  .close-btn:hover {
    background: var(--hud-well);
    color: var(--ink-primary);
  }

  .log-body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: 6px 0;
    user-select: text;
    -webkit-user-select: text;
  }

  .empty-state {
    height: 100%;
    display: grid;
    place-items: center;
    font-size: 12px;
    color: var(--ink-ghost);
  }

  .log-row {
    display: grid;
    grid-template-columns: 76px 3px 44px minmax(0, 1fr);
    align-items: start;
    gap: 8px;
    padding: 2px 12px;
    font-size: 11px;
    line-height: 1.48;
  }

  .log-row.row-warn {
    background: rgba(245, 183, 49, 0.055);
  }

  .log-row.row-err {
    background: rgba(255, 71, 102, 0.08);
  }

  .col-ts {
    font-size: 10.5px;
    color: var(--ink-muted);
    white-space: nowrap;
  }

  .col-bar {
    width: 3px;
    height: 10px;
    margin-top: 3px;
    border-radius: 9999px;
    background: var(--state-idle);
  }

  .col-bar.lvl-debug {
    background: var(--ink-ghost);
  }

  .col-bar.lvl-warn {
    background: var(--state-listening);
  }

  .col-bar.lvl-err {
    background: var(--state-error);
  }

  .col-tag {
    font-size: 10px;
    font-weight: 600;
    letter-spacing: 0.02em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tag-probe {
    color: var(--state-listening);
  }

  .tag-mdns {
    color: var(--state-streaming);
  }

  .tag-cyan {
    color: var(--accent-cyan);
  }

  .tag-media {
    color: #b98cff;
  }

  .tag-sys {
    color: var(--ink-muted);
  }

  .col-msg {
    color: var(--ink-secondary);
    white-space: pre-wrap;
    word-break: break-word;
  }

  .log-row.row-warn .col-msg {
    color: #f7d07a;
  }

  .log-row.row-err .col-msg {
    color: #ff98aa;
  }
</style>
