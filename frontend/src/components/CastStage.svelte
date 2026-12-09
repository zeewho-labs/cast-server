<script lang="ts">
  import { createEventDispatcher, onDestroy, onMount } from 'svelte';
  import {
    TOUCH_DOWN,
    TOUCH_MOVE,
    TOUCH_UP,
    isValidClientHost,
    splitEndpoint,
    type CastMode,
    type CastStatus,
  } from '../lib/protocol';

  export let status: CastStatus = 'idle';
  export let mode: CastMode = 'hu';
  export let running = false;
  export let hasFrame = false;
  export let aspectW = 1024;
  export let aspectH = 600;
  export let auraRgb: string | null = null;
  export let fullscreen = false;
  export let serviceName = 'EasyConn';
  export let mdnsActive = false;
  export let endpoint = '';
  export let probePort = 10930;
  export let probeShifted = false;
  export let clientIp = '';
  export let onCanvasReady: (canvas: HTMLCanvasElement) => void = () => {};

  const dispatch = createEventDispatcher<{
    touch: { action: number; nx: number; ny: number; slot: number };
    connect: { phoneHost: string };
    start: void;
    clientIpChange: { value: string };
    invalidIp: void;
    dropFile: { file: File };
  }>();

  let apertureEl: HTMLDivElement | null = null;
  let videoCanvas: HTMLCanvasElement | null = null;
  let fxCanvas: HTMLCanvasElement | null = null;
  let fxCtx: CanvasRenderingContext2D | null = null;

  let copied = false;
  let copyTimer: number | null = null;
  let ipInvalidPulse = false;
  let invalidPulseTimer: number | null = null;
  let dragOver = false;
  let pointerHeld = false;

  // Cached aperture geometry updated strictly via ResizeObserver / window resize
  let rectLeft = 0;
  let rectTop = 0;
  let rectWidth = 1024;
  let rectHeight = 600;
  let dpr = 1;
  let resizeObserver: ResizeObserver | null = null;

  // Zero-DOM Specular Touch Ripple Engine (rAF active ONLY while ripples or pointer active)
  interface Ripple {
    x: number;
    y: number;
    startMs: number;
    durationMs: number;
    r0: number;
    r1: number;
    kind: 'down' | 'up';
  }
  interface TrailPoint {
    x: number;
    y: number;
    t: number;
  }
  interface ActivePointer {
    id: number;
    x: number;
    y: number;
    trail: TrailPoint[];
  }

  let ripples: Ripple[] = [];
  let activePointer: ActivePointer | null = null;
  let pendingMove: { nx: number; ny: number } | null = null;
  let fxRafId: number | null = null;

  $: displayEndpoint =
    mode === 'loopback'
      ? `127.0.0.1:${probePort || 10930}`
      : endpoint || `127.0.0.1:${probePort || 10930}`;

  $: epParts = splitEndpoint(displayEndpoint);
  $: hasClientIp = clientIp.trim().length > 0;
  $: isListening = status === 'listening' || status === 'connecting';

  $: resolvedAuraRgb =
    status === 'error'
      ? '255, 71, 102'
      : status === 'streaming'
        ? auraRgb || '42, 232, 255'
        : isListening
          ? '245, 183, 49'
          : '90, 110, 145';

  $: auraOpacity = fullscreen
    ? 0
    : status === 'streaming'
      ? 0.58
      : status === 'error'
        ? 0.48
        : isListening
          ? 0.45
          : 0.22;

  function updateCachedRect(): void {
    if (!apertureEl) return;
    const r = apertureEl.getBoundingClientRect();
    rectLeft = r.left;
    rectTop = r.top;
    rectWidth = Math.max(1, r.width);
    rectHeight = Math.max(1, r.height);
    dpr = Math.min(window.devicePixelRatio || 1, 2);

    if (fxCanvas) {
      const targetW = Math.max(1, Math.round(rectWidth * dpr));
      const targetH = Math.max(1, Math.round(rectHeight * dpr));
      if (fxCanvas.width !== targetW || fxCanvas.height !== targetH) {
        fxCanvas.width = targetW;
        fxCanvas.height = targetH;
      }
      fxCtx = fxCanvas.getContext('2d');
    }
  }

  function clamp01(v: number): number {
    return v < 0 ? 0 : v > 1 ? 1 : v;
  }

  function startFxLoop(): void {
    if (fxRafId !== null) return;
    fxRafId = window.requestAnimationFrame(drawFxFrame);
  }

  function drawFxFrame(now: number): void {
    fxRafId = null;

    if (pendingMove) {
      const mv = pendingMove;
      pendingMove = null;
      dispatch('touch', {
        action: TOUCH_MOVE,
        nx: mv.nx,
        ny: mv.ny,
        slot: 0,
      });
    }

    if (fxCtx && fxCanvas) {
      const ctx = fxCtx;
      ctx.save();
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, rectWidth, rectHeight);

      // Draw active pointer trail & specular contact disc
      if (activePointer) {
        const ptr = activePointer;
        ptr.trail = ptr.trail.filter((pt) => now - pt.t <= 120);
        if (ptr.trail.length > 1) {
          for (let i = 0; i < ptr.trail.length - 1; i++) {
            const pt = ptr.trail[i];
            const age = (now - pt.t) / 120;
            const alpha = (1 - age) * 0.28;
            if (alpha <= 0.01) continue;
            ctx.beginPath();
            ctx.arc(pt.x, pt.y, 4.5 * (1 - age * 0.45), 0, Math.PI * 2);
            ctx.fillStyle = `rgba(42, 232, 255, ${alpha.toFixed(3)})`;
            ctx.fill();
          }
        }

        const grad = ctx.createRadialGradient(ptr.x, ptr.y, 0.5, ptr.x, ptr.y, 10);
        grad.addColorStop(0, 'rgba(255, 255, 255, 0.92)');
        grad.addColorStop(0.42, 'rgba(42, 232, 255, 0.52)');
        grad.addColorStop(1, 'rgba(42, 232, 255, 0)');
        ctx.beginPath();
        ctx.arc(ptr.x, ptr.y, 10, 0, Math.PI * 2);
        ctx.fillStyle = grad;
        ctx.fill();
      }

      // Draw expanding specular down/up rings
      const remaining: Ripple[] = [];
      for (const rip of ripples) {
        const t = (now - rip.startMs) / rip.durationMs;
        if (t >= 1) continue;
        remaining.push(rip);
        const eased = 1 - Math.pow(1 - t, 3);
        const radius = rip.r0 + (rip.r1 - rip.r0) * eased;
        const fade = 1 - eased;

        if (rip.kind === 'down') {
          // Outer cyan halo
          ctx.beginPath();
          ctx.arc(rip.x, rip.y, radius + 1.5, 0, Math.PI * 2);
          ctx.strokeStyle = `rgba(42, 232, 255, ${(0.45 * fade).toFixed(3)})`;
          ctx.lineWidth = 3;
          ctx.stroke();

          // Crisp white specular core ring
          ctx.beginPath();
          ctx.arc(rip.x, rip.y, radius, 0, Math.PI * 2);
          ctx.strokeStyle = `rgba(255, 255, 255, ${(0.85 * fade).toFixed(3)})`;
          ctx.lineWidth = 1.5;
          ctx.stroke();
        } else {
          ctx.beginPath();
          ctx.arc(rip.x, rip.y, radius, 0, Math.PI * 2);
          ctx.strokeStyle = `rgba(255, 255, 255, ${(0.5 * fade).toFixed(3)})`;
          ctx.lineWidth = 1.25;
          ctx.stroke();
        }
      }
      ripples = remaining;
      ctx.restore();
    }

    if (ripples.length > 0 || activePointer !== null || pendingMove !== null) {
      fxRafId = window.requestAnimationFrame(drawFxFrame);
    }
  }

  function handlePointerDown(ev: PointerEvent): void {
    if (!hasFrame || ev.button !== 0) return;
    if (apertureEl) {
      try {
        apertureEl.setPointerCapture(ev.pointerId);
      } catch {
        // ignore capture error
      }
    }

    const x = Math.max(0, Math.min(rectWidth, ev.clientX - rectLeft));
    const y = Math.max(0, Math.min(rectHeight, ev.clientY - rectTop));
    const nx = clamp01(x / rectWidth);
    const ny = clamp01(y / rectHeight);

    const now = performance.now();
    pointerHeld = true;
    activePointer = {
      id: ev.pointerId,
      x,
      y,
      trail: [{ x, y, t: now }],
    };
    ripples.push({
      x,
      y,
      startMs: now,
      durationMs: 280,
      r0: 6,
      r1: 26,
      kind: 'down',
    });

    dispatch('touch', { action: TOUCH_DOWN, nx, ny, slot: 0 });
    startFxLoop();
  }

  function handlePointerMove(ev: PointerEvent): void {
    if (!activePointer || ev.pointerId !== activePointer.id) return;
    const x = Math.max(0, Math.min(rectWidth, ev.clientX - rectLeft));
    const y = Math.max(0, Math.min(rectHeight, ev.clientY - rectTop));
    const nx = clamp01(x / rectWidth);
    const ny = clamp01(y / rectHeight);

    activePointer.x = x;
    activePointer.y = y;
    activePointer.trail.push({ x, y, t: performance.now() });
    if (activePointer.trail.length > 5) {
      activePointer.trail.shift();
    }

    pendingMove = { nx, ny };
    startFxLoop();
  }

  function finishPointer(ev: PointerEvent): void {
    if (!activePointer || ev.pointerId !== activePointer.id) return;
    const x = Math.max(0, Math.min(rectWidth, ev.clientX - rectLeft));
    const y = Math.max(0, Math.min(rectHeight, ev.clientY - rectTop));
    const nx = clamp01(x / rectWidth);
    const ny = clamp01(y / rectHeight);

    if (apertureEl) {
      try {
        if (apertureEl.hasPointerCapture(ev.pointerId)) {
          apertureEl.releasePointerCapture(ev.pointerId);
        }
      } catch {
        // ignore
      }
    }

    pendingMove = null;
    activePointer = null;
    pointerHeld = false;
    ripples.push({
      x,
      y,
      startMs: performance.now(),
      durationMs: 220,
      r0: 10,
      r1: 34,
      kind: 'up',
    });

    dispatch('touch', { action: TOUCH_UP, nx, ny, slot: 0 });
    startFxLoop();
  }

  async function copyEndpoint(): Promise<void> {
    if (!displayEndpoint) return;
    try {
      await navigator.clipboard.writeText(displayEndpoint);
    } catch {
      // Fallback copy if clipboard API restricted
      const ta = document.createElement('textarea');
      ta.value = displayEndpoint;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
    copied = true;
    if (copyTimer !== null) window.clearTimeout(copyTimer);
    copyTimer = window.setTimeout(() => {
      copied = false;
      copyTimer = null;
    }, 1200);
  }

  function triggerInvalidPulse(): void {
    ipInvalidPulse = true;
    if (invalidPulseTimer !== null) window.clearTimeout(invalidPulseTimer);
    invalidPulseTimer = window.setTimeout(() => {
      ipInvalidPulse = false;
      invalidPulseTimer = null;
    }, 700);
  }

  function onIpInput(ev: Event): void {
    const val = (ev.currentTarget as HTMLInputElement).value;
    dispatch('clientIpChange', { value: val });
  }

  function clearIp(): void {
    dispatch('clientIpChange', { value: '' });
    dispatch('connect', { phoneHost: '' });
  }

  function submitTarget(): void {
    const trimmed = clientIp.trim();
    if (!trimmed) {
      if (!running) {
        dispatch('start');
      }
      return;
    }
    if (!isValidClientHost(trimmed)) {
      triggerInvalidPulse();
      dispatch('invalidIp');
      return;
    }
    dispatch('connect', { phoneHost: trimmed });
  }

  function handleDragOver(ev: DragEvent): void {
    ev.preventDefault();
    dragOver = true;
  }

  function handleDragLeave(ev: DragEvent): void {
    if (ev.currentTarget === ev.target) {
      dragOver = false;
    }
  }

  function handleDrop(ev: DragEvent): void {
    ev.preventDefault();
    dragOver = false;
    const file = ev.dataTransfer?.files?.[0];
    if (file) {
      dispatch('dropFile', { file });
    }
  }

  onMount(() => {
    if (videoCanvas) {
      onCanvasReady(videoCanvas);
    }
    updateCachedRect();
    if (typeof ResizeObserver !== 'undefined' && apertureEl) {
      resizeObserver = new ResizeObserver(() => {
        updateCachedRect();
      });
      resizeObserver.observe(apertureEl);
    }
    window.addEventListener('resize', updateCachedRect, { passive: true });
    document.addEventListener('fullscreenchange', updateCachedRect);
  });

  onDestroy(() => {
    resizeObserver?.disconnect();
    window.removeEventListener('resize', updateCachedRect);
    document.removeEventListener('fullscreenchange', updateCachedRect);
    if (fxRafId !== null) window.cancelAnimationFrame(fxRafId);
    if (copyTimer !== null) window.clearTimeout(copyTimer);
    if (invalidPulseTimer !== null) window.clearTimeout(invalidPulseTimer);
  });
</script>

<main
  class="stage-shell"
  class:is-fullscreen={fullscreen}
  on:dragover={handleDragOver}
  on:dragleave={handleDragLeave}
  on:drop={handleDrop}
>
  <div class="stage-well">
    <div
      class="bezel-anchor"
      style="--aspect-w: {aspectW}; --aspect-h: {aspectH}; --aura-rgb: {resolvedAuraRgb};"
    >
      <div class="ambient-glow" style="opacity: {auraOpacity};" />

      <div class="screen-bezel" class:drag-over={dragOver}>
        <div
          class="screen-aperture"
          class:interactive={hasFrame}
          class:grabbing={pointerHeld}
          bind:this={apertureEl}
          on:pointerdown={handlePointerDown}
          on:pointermove={handlePointerMove}
          on:pointerup={finishPointer}
          on:pointercancel={finishPointer}
        >
          <canvas
            class="video-canvas"
            class:visible={hasFrame}
            bind:this={videoCanvas}
          />
          <canvas class="fx-canvas" bind:this={fxCanvas} />

          <div class="standby-layer" class:hidden={hasFrame}>
            <div class="dot-grid" />

            <div class="standby-center">
              <div
                class="signal-stage"
                class:is-listening={isListening}
                class:is-error={status === 'error'}
              >
                <span class="ring r1" />
                <span class="ring r2" />
                <span class="ring r3" />

                <div class="emblem" aria-hidden="true">
                  <svg viewBox="0 0 32 32" width="32" height="32" fill="none">
                    <path
                      d="M7 9.5H25L10.5 22.5H25"
                      stroke="currentColor"
                      stroke-width="1.6"
                      stroke-linecap="round"
                      stroke-linejoin="round"
                    />
                    <path
                      d="M7 22.5H12.5"
                      stroke="currentColor"
                      stroke-width="1.5"
                      stroke-linecap="round"
                      opacity="0.45"
                    />
                  </svg>
                </div>
              </div>

              {#if mode === 'demo'}
                <div class="discovery-pill static-pill">
                  <span class="beacon active" />
                  <span class="ep-text mono">WASM</span>
                  <span class="sep">·</span>
                  <span class="ep-text mono">{aspectW}×{aspectH}</span>
                </div>
              {:else}
                <button
                  type="button"
                  class="discovery-pill"
                  class:copied
                  on:click={copyEndpoint}
                >
                  <span
                    class="beacon"
                    class:active={mode === 'hu' ? mdnsActive || running : running}
                  />
                  {#if mode === 'hu'}
                    <span class="svc-name">{serviceName || 'EasyConn'}</span>
                    <span class="sep">·</span>
                  {/if}
                  <span class="ep-text mono">
                    {epParts.host}{#if epParts.port}<span class="ep-colon">:</span><span
                        class="ep-port"
                        class:shifted={mode === 'hu' && probeShifted}>{epParts.port}</span
                      >{/if}
                  </span>
                  <span class="copy-glyph" aria-hidden="true">
                    {#if copied}
                      <svg viewBox="0 0 12 12" width="12" height="12" fill="none">
                        <path
                          d="M2.2 6.4L4.7 8.9L9.8 3.3"
                          stroke="currentColor"
                          stroke-width="1.5"
                          stroke-linecap="round"
                          stroke-linejoin="round"
                        />
                      </svg>
                    {:else}
                      <svg viewBox="0 0 12 12" width="12" height="12" fill="none">
                        <rect
                          x="4"
                          y="4"
                          width="6.2"
                          height="6.2"
                          rx="1.2"
                          stroke="currentColor"
                          stroke-width="1.2"
                        />
                        <path
                          d="M8 4V2.9C8 2.3 7.5 1.8 6.9 1.8H2.9C2.3 1.8 1.8 2.3 1.8 2.9V6.9C1.8 7.5 2.3 8 2.9 8H4"
                          stroke="currentColor"
                          stroke-width="1.2"
                        />
                      </svg>
                    {/if}
                  </span>
                </button>
              {/if}

              {#if mode === 'hu'}
                <form
                  class="target-bar"
                  class:invalid={ipInvalidPulse}
                  on:submit|preventDefault={submitTarget}
                >
                  <label class="target-label" for="standby-client-ip">Client IP</label>
                  <span class="target-div" />
                  <input
                    id="standby-client-ip"
                    class="target-input mono"
                    type="text"
                    inputmode="decimal"
                    spellcheck="false"
                    autocomplete="off"
                    placeholder="Auto"
                    value={clientIp}
                    on:input={onIpInput}
                  />
                  {#if clientIp.length > 0}
                    <button
                      type="button"
                      class="clear-btn"
                      aria-label="Clear"
                      on:click={clearIp}
                    >
                      <svg viewBox="0 0 12 12" width="10" height="10" fill="none">
                        <path
                          d="M3 3L9 9M9 3L3 9"
                          stroke="currentColor"
                          stroke-width="1.5"
                          stroke-linecap="round"
                        />
                      </svg>
                    </button>
                  {/if}
                  <button
                    type="submit"
                    class="target-action"
                    class:is-connect={hasClientIp}
                    disabled={!hasClientIp && running}
                  >
                    {hasClientIp || running ? 'Connect' : 'Start'}
                  </button>
                </form>
              {/if}
            </div>
          </div>

          <div class="glass-sheen" class:dimmed={hasFrame} />
        </div>
      </div>
    </div>
  </div>
</main>

<style>
  .stage-shell {
    width: 100%;
    height: 100%;
    padding: 20px 24px 72px 24px;
    background: var(--stage-bg);
    display: grid;
    place-items: center;
    position: relative;
    transition: padding 260ms var(--ease-expo);
  }

  .stage-shell.is-fullscreen {
    padding: 0;
    background: #000;
  }

  .stage-well {
    container-type: size;
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    position: relative;
  }

  .bezel-anchor {
    --ar: calc(var(--aspect-w, 1024) / var(--aspect-h, 600));
    width: min(100cqw, calc(100cqh * var(--ar)));
    height: min(100cqh, calc(100cqw / var(--ar)));
    position: relative;
    display: grid;
    place-items: center;
  }

  .ambient-glow {
    position: absolute;
    inset: -14%;
    border-radius: 36px;
    pointer-events: none;
    filter: blur(72px);
    background: radial-gradient(
      ellipse at 50% 50%,
      rgba(var(--aura-rgb), 0.22) 0%,
      transparent 68%
    );
    transition: opacity 600ms var(--ease-expo);
    will-change: opacity;
  }

  .screen-bezel {
    position: relative;
    z-index: 1;
    width: 100%;
    height: 100%;
    padding: 6px;
    border-radius: 18px;
    background: linear-gradient(180deg, var(--bezel-chassis-top), var(--bezel-chassis-bot));
    box-shadow:
      0 32px 80px -16px rgba(0, 0, 0, 0.86),
      0 8px 24px -8px rgba(0, 0, 0, 0.65),
      0 0 0 1px var(--hairline),
      inset 0 1px 0 rgba(255, 255, 255, 0.14),
      inset 0 -1px 0 rgba(0, 0, 0, 0.65);
    transition:
      padding 240ms var(--ease-expo),
      border-radius 240ms var(--ease-expo),
      box-shadow 220ms ease;
  }

  .screen-bezel.drag-over {
    box-shadow:
      0 32px 80px -16px rgba(0, 0, 0, 0.86),
      0 0 0 1.5px rgba(42, 232, 255, 0.72),
      0 0 32px rgba(42, 232, 255, 0.22),
      inset 0 1px 0 rgba(255, 255, 255, 0.2);
  }

  .is-fullscreen .screen-bezel {
    padding: 0;
    border-radius: 0;
    background: #000;
    box-shadow: none;
  }

  .screen-aperture {
    position: relative;
    width: 100%;
    height: 100%;
    border-radius: 12px;
    overflow: hidden;
    background: var(--bezel-aperture);
  }

  .is-fullscreen .screen-aperture {
    border-radius: 0;
  }

  .screen-aperture.interactive {
    touch-action: none;
    cursor: pointer;
  }

  .screen-aperture.interactive.grabbing {
    cursor: grabbing;
  }

  .video-canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    display: block;
    opacity: 0;
    pointer-events: none;
    transition: opacity 240ms var(--ease-expo);
  }

  .video-canvas.visible {
    opacity: 1;
  }

  .fx-canvas {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
    z-index: 3;
  }

  .glass-sheen {
    position: absolute;
    inset: 0;
    pointer-events: none;
    z-index: 4;
    border-radius: inherit;
    background: linear-gradient(
      135deg,
      rgba(255, 255, 255, 0.05) 0%,
      rgba(255, 255, 255, 0.01) 22%,
      transparent 48%
    );
    box-shadow: inset 0 0 0 1px rgba(255, 255, 255, 0.07);
    transition: opacity 320ms ease;
  }

  .glass-sheen.dimmed {
    opacity: 0.3;
  }

  .is-fullscreen .glass-sheen {
    opacity: 0;
  }

  /* Standby Layer */
  .standby-layer {
    position: absolute;
    inset: 0;
    z-index: 2;
    display: grid;
    place-items: center;
    opacity: 1;
    transform: scale(1);
    transition:
      opacity 240ms var(--ease-expo),
      transform 240ms var(--ease-expo);
  }

  .standby-layer.hidden {
    opacity: 0;
    transform: scale(0.97);
    pointer-events: none;
  }

  .dot-grid {
    position: absolute;
    inset: 0;
    pointer-events: none;
    background-image: radial-gradient(circle, rgba(255, 255, 255, 0.045) 1px, transparent 1px);
    background-size: 24px 24px;
    -webkit-mask-image: radial-gradient(ellipse 68% 68% at 50% 50%, #000 20%, transparent 100%);
    mask-image: radial-gradient(ellipse 68% 68% at 50% 50%, #000 20%, transparent 100%);
  }

  .standby-center {
    position: relative;
    z-index: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 18px;
    width: 100%;
    padding: 0 16px;
  }

  .signal-stage {
    position: relative;
    width: 152px;
    height: 152px;
    display: grid;
    place-items: center;
  }

  .ring {
    position: absolute;
    border-radius: 50%;
    border: 1px solid rgba(152, 164, 184, 0.16);
    pointer-events: none;
    will-change: transform, opacity;
  }

  .ring.r1 {
    width: 112px;
    height: 112px;
  }

  .ring.r2 {
    width: 184px;
    height: 184px;
  }

  .ring.r3 {
    width: 256px;
    height: 256px;
  }

  .signal-stage.is-listening .ring {
    border-color: rgba(42, 232, 255, 0.55);
    opacity: 0;
    animation: signal-wave 2.8s cubic-bezier(0.2, 0.7, 0.3, 1) infinite;
  }

  .signal-stage.is-listening .ring.r1 {
    animation-delay: 0s;
  }

  .signal-stage.is-listening .ring.r2 {
    animation-delay: 0.9s;
  }

  .signal-stage.is-listening .ring.r3 {
    animation-delay: 1.8s;
  }

  .signal-stage.is-error .ring {
    border-color: rgba(255, 71, 102, 0.3);
  }

  @keyframes signal-wave {
    0% {
      transform: scale(0.55);
      opacity: 0;
    }
    30% {
      opacity: 0.42;
    }
    100% {
      transform: scale(1.25);
      opacity: 0;
    }
  }

  .emblem {
    position: relative;
    z-index: 1;
    width: 58px;
    height: 58px;
    border-radius: 16px;
    display: grid;
    place-items: center;
    color: var(--ink-primary);
    background: linear-gradient(180deg, rgba(255, 255, 255, 0.06), rgba(255, 255, 255, 0.02));
    border: 1px solid var(--hairline);
    box-shadow:
      0 12px 32px rgba(0, 0, 0, 0.55),
      inset 0 1px 0 rgba(255, 255, 255, 0.14);
  }

  .signal-stage.is-listening .emblem {
    color: var(--accent-cyan);
    border-color: rgba(42, 232, 255, 0.28);
  }

  .signal-stage.is-error .emblem {
    color: var(--state-error);
    border-color: rgba(255, 71, 102, 0.34);
  }

  /* Discovery Readout Pill */
  .discovery-pill {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 12px;
    border-radius: 9999px;
    background: rgba(12, 16, 23, 0.62);
    border: 1px solid var(--hairline);
    transition:
      border-color 180ms ease,
      background 180ms ease,
      color 180ms ease;
  }

  .discovery-pill:not(.static-pill):hover {
    background: rgba(18, 24, 34, 0.85);
    border-color: var(--hairline-strong);
  }

  .discovery-pill.copied {
    border-color: rgba(46, 229, 157, 0.48);
  }

  .beacon {
    position: relative;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--state-idle);
    flex-shrink: 0;
  }

  .beacon.active {
    background: var(--state-streaming);
  }

  .beacon.active::after {
    content: '';
    position: absolute;
    inset: -3px;
    border-radius: 50%;
    background: rgba(46, 229, 157, 0.4);
    animation: beacon-pulse 2s var(--ease-expo) infinite;
    will-change: transform, opacity;
  }

  @keyframes beacon-pulse {
    0% {
      transform: scale(0.8);
      opacity: 0.7;
    }
    100% {
      transform: scale(2.1);
      opacity: 0;
    }
  }

  .svc-name {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-secondary);
    letter-spacing: 0.01em;
  }

  .sep {
    color: var(--ink-muted);
    font-size: 13px;
  }

  .ep-text {
    font-size: 15px;
    color: var(--ink-primary);
    letter-spacing: 0.04em;
  }

  .ep-colon {
    color: var(--ink-muted);
  }

  .ep-port.shifted {
    color: var(--state-listening);
  }

  .copy-glyph {
    display: inline-flex;
    align-items: center;
    color: var(--ink-muted);
    transition: color 160ms ease;
  }

  .discovery-pill:hover .copy-glyph {
    color: var(--ink-secondary);
  }

  .discovery-pill.copied .copy-glyph {
    color: var(--state-streaming);
  }

  /* Recessed Standby Target Bar */
  .target-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    width: min(356px, calc(100% - 32px));
    height: 38px;
    padding: 4px 4px 4px 14px;
    border-radius: 9999px;
    background: rgba(12, 16, 23, 0.78);
    border: 1px solid var(--hairline-strong);
    backdrop-filter: blur(16px);
    -webkit-backdrop-filter: blur(16px);
    box-shadow:
      0 14px 36px rgba(0, 0, 0, 0.52),
      inset 0 1px 0 rgba(255, 255, 255, 0.08);
    transition: border-color 180ms ease;
  }

  .target-bar:focus-within {
    border-color: rgba(42, 232, 255, 0.45);
  }

  .target-bar.invalid {
    border-color: var(--state-error);
  }

  .target-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }

  .target-div {
    width: 1px;
    height: 16px;
    background: var(--hairline-divider);
    flex-shrink: 0;
  }

  .target-input {
    flex: 1;
    min-width: 0;
    height: 28px;
    border: none;
    background: transparent;
    color: var(--ink-primary);
    font-size: 12.5px;
    outline: none;
  }

  .target-input::placeholder {
    color: var(--ink-muted);
  }

  .clear-btn {
    width: 20px;
    height: 20px;
    border-radius: 50%;
    display: grid;
    place-items: center;
    color: var(--ink-muted);
    background: rgba(255, 255, 255, 0.06);
    flex-shrink: 0;
    transition:
      color 140ms ease,
      background 140ms ease;
  }

  .clear-btn:hover {
    color: var(--ink-primary);
    background: rgba(255, 255, 255, 0.14);
  }

  .target-action {
    height: 30px;
    padding: 0 14px;
    border-radius: 9999px;
    font-size: 11.5px;
    font-weight: 600;
    flex-shrink: 0;
    background: var(--accent-cyan);
    color: #031318;
    box-shadow:
      0 0 14px rgba(42, 232, 255, 0.24),
      inset 0 1px 0 rgba(255, 255, 255, 0.42);
    transition:
      opacity 160ms ease,
      filter 160ms ease,
      background 160ms ease,
      transform 120ms ease;
  }

  .target-action:hover:not(:disabled) {
    filter: brightness(1.08);
  }

  .target-action:active:not(:disabled) {
    transform: scale(0.97);
  }

  .target-action:disabled {
    background: var(--hud-well);
    color: var(--ink-muted);
    box-shadow: none;
    opacity: 0.55;
  }
</style>
