const VERT_SRC = `#version 300 es
precision highp float;
out vec2 vUv;
void main() {
  vec2 pos = vec2(
    (gl_VertexID == 1) ? 3.0 : -1.0,
    (gl_VertexID == 2) ? 3.0 : -1.0
  );
  vec2 uv = 0.5 * (pos + 1.0);
  vUv = vec2(uv.x, 1.0 - uv.y);
  gl_Position = vec4(pos, 0.0, 1.0);
}
`;

const FRAG_SRC = `#version 300 es
precision highp float;
uniform sampler2D uTex;
in vec2 vUv;
out vec4 outColor;
void main() {
  outColor = texture(uTex, vUv);
}
`;

export class VideoRenderer {
  private readonly canvas: OffscreenCanvas;
  private gl: WebGL2RenderingContext | null = null;
  private ctx2d: OffscreenCanvasRenderingContext2D | null = null;
  private program: WebGLProgram | null = null;
  private texture: WebGLTexture | null = null;
  private width = 0;
  private height = 0;
  private contextLost = false;

  // Low-frequency (2Hz) 4x4 ambient backlight RGB sampler with EMA smoothing
  private auraCanvas: OffscreenCanvas | null = null;
  private auraCtx: OffscreenCanvasRenderingContext2D | null = null;
  private lastAuraSampleMs = 0;
  private latestAuraRgb: string | null = null;
  private auraR = 42;
  private auraG = 232;
  private auraB = 255;
  private auraInitialized = false;

  constructor(canvas: OffscreenCanvas, prefer2d = false) {
    this.canvas = canvas;
    this.initContext(prefer2d);
    this.initAuraSampler();
  }

  private initContext(prefer2d: boolean): void {
    const baseGlOpts: WebGLContextAttributes = {
      alpha: false,
      antialias: false,
      depth: false,
      stencil: false,
      preserveDrawingBuffer: false,
      powerPreference: 'high-performance',
    };

    let gl: WebGL2RenderingContext | null = null;
    if (!prefer2d) {
      gl =
        (this.canvas.getContext('webgl2', {
          ...baseGlOpts,
          desynchronized: true,
        }) as WebGL2RenderingContext | null) ??
        (this.canvas.getContext('webgl2', baseGlOpts) as WebGL2RenderingContext | null);
    }

    if (gl && this.initWebGLResources(gl)) {
      this.gl = gl;
      this.canvas.addEventListener('webglcontextlost', (e: Event) => {
        e.preventDefault();
        this.contextLost = true;
      });
      this.canvas.addEventListener('webglcontextrestored', () => {
        this.contextLost = false;
        if (this.gl) {
          this.initWebGLResources(this.gl);
        }
      });
      this.clear();
      return;
    }

    this.gl = null;
    this.ctx2d =
      (this.canvas.getContext('2d', {
        alpha: false,
        desynchronized: true,
      }) as OffscreenCanvasRenderingContext2D | null) ??
      (this.canvas.getContext('2d', { alpha: false }) as OffscreenCanvasRenderingContext2D | null);
    this.clear();
  }

  private initWebGLResources(gl: WebGL2RenderingContext): boolean {
    const vs = this.compileShader(gl, gl.VERTEX_SHADER, VERT_SRC);
    const fs = this.compileShader(gl, gl.FRAGMENT_SHADER, FRAG_SRC);
    if (!vs || !fs) {
      if (vs) gl.deleteShader(vs);
      if (fs) gl.deleteShader(fs);
      return false;
    }

    const prog = gl.createProgram();
    if (!prog) {
      gl.deleteShader(vs);
      gl.deleteShader(fs);
      return false;
    }

    gl.attachShader(prog, vs);
    gl.attachShader(prog, fs);
    gl.linkProgram(prog);
    gl.deleteShader(vs);
    gl.deleteShader(fs);

    if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
      gl.deleteProgram(prog);
      return false;
    }

    const tex = gl.createTexture();
    if (!tex) {
      gl.deleteProgram(prog);
      return false;
    }

    gl.useProgram(prog);
    gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, 0);
    gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, 0);
    gl.activeTexture(gl.TEXTURE0);
    gl.bindTexture(gl.TEXTURE_2D, tex);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
    const loc = gl.getUniformLocation(prog, 'uTex');
    if (loc) gl.uniform1i(loc, 0);

    this.program = prog;
    this.texture = tex;
    return true;
  }

  private compileShader(
    gl: WebGL2RenderingContext,
    type: number,
    source: string
  ): WebGLShader | null {
    const shader = gl.createShader(type);
    if (!shader) return null;
    gl.shaderSource(shader, source);
    gl.compileShader(shader);
    if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
      gl.deleteShader(shader);
      return null;
    }
    return shader;
  }

  private initAuraSampler(): void {
    try {
      if (typeof OffscreenCanvas !== 'undefined') {
        this.auraCanvas = new OffscreenCanvas(4, 4);
        this.auraCtx = this.auraCanvas.getContext('2d', {
          alpha: false,
          willReadFrequently: true,
        }) as OffscreenCanvasRenderingContext2D | null;
      }
    } catch {
      this.auraCanvas = null;
      this.auraCtx = null;
    }
  }

  private ensureSize(w: number, h: number): void {
    if (w <= 0 || h <= 0) return;
    if (this.width !== w || this.height !== h) {
      this.width = w;
      this.height = h;
      this.canvas.width = w;
      this.canvas.height = h;
      if (this.gl && !this.contextLost) {
        this.gl.viewport(0, 0, w, h);
      }
    }
  }

  present(frame: VideoFrame, nowMs: number): void {
    const w = frame.displayWidth || frame.codedWidth || 1024;
    const h = frame.displayHeight || frame.codedHeight || 600;
    this.ensureSize(w, h);

    if (this.gl && !this.contextLost && this.program && this.texture) {
      const gl = this.gl;
      gl.useProgram(this.program);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, this.texture);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, frame);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    } else if (this.ctx2d) {
      this.ctx2d.drawImage(frame, 0, 0, w, h);
    }

    if (this.auraCtx && nowMs - this.lastAuraSampleMs >= 1000) {
      this.lastAuraSampleMs = nowMs;
      this.sampleAura(frame);
    }
  }

  private sampleAura(frame: VideoFrame): void {
    if (!this.auraCtx) return;
    try {
      this.auraCtx.drawImage(frame, 0, 0, 4, 4);
      const data = this.auraCtx.getImageData(0, 0, 4, 4).data;
      let r = 0;
      let g = 0;
      let b = 0;
      const pixels = 16;
      for (let i = 0; i < data.length; i += 4) {
        r += data[i];
        g += data[i + 1];
        b += data[i + 2];
      }
      r = Math.round(r / pixels);
      g = Math.round(g / pixels);
      b = Math.round(b / pixels);
      // Clamp to dark-safe ambient luminance so backlight always reads smoothly
      let cr = 42;
      let cg = 232;
      let cb = 255;
      const maxCh = Math.max(r, g, b);
      if (maxCh >= 28) {
        const boost = maxCh < 120 ? 120 / maxCh : maxCh > 210 ? 210 / maxCh : 1;
        cr = Math.min(235, Math.max(20, Math.round(r * boost)));
        cg = Math.min(235, Math.max(20, Math.round(g * boost)));
        cb = Math.min(235, Math.max(20, Math.round(b * boost)));
      }
      if (this.auraInitialized) {
        this.auraR = this.auraR * 0.65 + cr * 0.35;
        this.auraG = this.auraG * 0.65 + cg * 0.35;
        this.auraB = this.auraB * 0.65 + cb * 0.35;
      } else {
        this.auraR = cr;
        this.auraG = cg;
        this.auraB = cb;
        this.auraInitialized = true;
      }
      this.latestAuraRgb = `${Math.round(this.auraR)}, ${Math.round(this.auraG)}, ${Math.round(this.auraB)}`;
    } catch {
      // Ignore cross-origin / GPU readback errors
    }
  }

  getAuraRgb(): string | null {
    return this.latestAuraRgb;
  }

  drawSignalFallback(width: number, height: number, fps: number, bitrateMbps: number): void {
    if (this.gl) {
      // Switch to 2D fallback only when WebGL was not needed (cannot re-getContext on same canvas)
      this.clear();
      return;
    }
    const ctx = this.ctx2d;
    if (!ctx) return;
    const w = width > 0 ? width : 1024;
    const h = height > 0 ? height : 600;
    this.ensureSize(w, h);

    ctx.fillStyle = '#020305';
    ctx.fillRect(0, 0, w, h);

    const cx = w * 0.5;
    const cy = h * 0.5;
    const grad = ctx.createRadialGradient(cx, cy, 8, cx, cy, Math.min(w, h) * 0.45);
    grad.addColorStop(0, 'rgba(42, 232, 255, 0.14)');
    grad.addColorStop(1, 'rgba(42, 232, 255, 0)');
    ctx.fillStyle = grad;
    ctx.fillRect(0, 0, w, h);

    ctx.strokeStyle = 'rgba(42, 232, 255, 0.35)';
    ctx.lineWidth = 1.5;
    for (const r of [64, 112, 160]) {
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, Math.PI * 2);
      ctx.stroke();
    }

    ctx.fillStyle = '#f2f5fa';
    ctx.font = '600 18px "SF Mono", ui-monospace, monospace';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillText(`${w}×${h}`, cx, cy - 12);

    ctx.fillStyle = '#98a4b8';
    ctx.font = '500 13px "SF Mono", ui-monospace, monospace';
    const rate =
      bitrateMbps >= 1
        ? `${bitrateMbps.toFixed(1)} Mbps`
        : `${Math.round(bitrateMbps * 1000)} kbps`;
    ctx.fillText(`${Math.round(fps)} fps · ${rate}`, cx, cy + 16);
  }

  clear(): void {
    this.latestAuraRgb = null;
    this.auraInitialized = false;
    if (this.gl && !this.contextLost) {
      const gl = this.gl;
      gl.clearColor(0.008, 0.012, 0.02, 1.0);
      gl.clear(gl.COLOR_BUFFER_BIT);
    } else if (this.ctx2d) {
      const w = this.canvas.width || 1024;
      const h = this.canvas.height || 600;
      this.ctx2d.fillStyle = '#020305';
      this.ctx2d.fillRect(0, 0, w, h);
    }
  }

  dispose(): void {
    if (this.gl) {
      if (this.texture) this.gl.deleteTexture(this.texture);
      if (this.program) this.gl.deleteProgram(this.program);
      this.texture = null;
      this.program = null;
      this.gl = null;
    }
    this.ctx2d = null;
    this.auraCtx = null;
    this.auraCanvas = null;
  }
}
