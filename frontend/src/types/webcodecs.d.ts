type HardwareAcceleration = 'no-preference' | 'prefer-hardware' | 'prefer-software';

interface VideoDecoderConfig {
  codec: string;
  description?: BufferSource;
  codedWidth?: number;
  codedHeight?: number;
  displayAspectWidth?: number;
  displayAspectHeight?: number;
  hardwareAcceleration?: HardwareAcceleration;
  optimizeForLatency?: boolean;
}

interface VideoDecoderSupport {
  supported?: boolean;
  config?: VideoDecoderConfig;
}

interface EncodedVideoChunkInit {
  type: 'key' | 'delta';
  timestamp: number;
  duration?: number;
  data: BufferSource;
}

declare class EncodedVideoChunk {
  constructor(init: EncodedVideoChunkInit);
  readonly type: 'key' | 'delta';
  readonly timestamp: number;
  readonly duration: number | null;
  readonly byteLength: number;
  copyTo(destination: BufferSource): void;
}

declare class VideoFrame {
  readonly codedWidth: number;
  readonly codedHeight: number;
  readonly displayWidth: number;
  readonly displayHeight: number;
  readonly timestamp: number;
  readonly duration: number | null;
  close(): void;
}

interface VideoDecoderInit {
  output: (frame: VideoFrame) => void;
  error: (error: DOMException) => void;
}

type CodecState = 'unconfigured' | 'configured' | 'closed';

declare class VideoDecoder {
  constructor(init: VideoDecoderInit);
  readonly state: CodecState;
  readonly decodeQueueSize: number;
  configure(config: VideoDecoderConfig): void;
  decode(chunk: EncodedVideoChunk): void;
  flush(): Promise<void>;
  reset(): void;
  close(): void;
  static isConfigSupported(config: VideoDecoderConfig): Promise<VideoDecoderSupport>;
}

interface OffscreenCanvasRenderingContext2D {
  readonly canvas: OffscreenCanvas;
  fillStyle: string | CanvasGradient | CanvasPattern;
  strokeStyle: string | CanvasGradient | CanvasPattern;
  lineWidth: number;
  font: string;
  textAlign: CanvasTextAlign;
  textBaseline: CanvasTextBaseline;
  globalAlpha: number;
  clearRect(x: number, y: number, w: number, h: number): void;
  fillRect(x: number, y: number, w: number, h: number): void;
  drawImage(image: CanvasImageSource | VideoFrame | OffscreenCanvas, dx: number, dy: number): void;
  drawImage(
    image: CanvasImageSource | VideoFrame | OffscreenCanvas,
    dx: number,
    dy: number,
    dw: number,
    dh: number
  ): void;
  getImageData(sx: number, sy: number, sw: number, sh: number): ImageData;
  beginPath(): void;
  arc(x: number, y: number, radius: number, startAngle: number, endAngle: number): void;
  stroke(): void;
  fill(): void;
  fillText(text: string, x: number, y: number, maxWidth?: number): void;
  createRadialGradient(
    x0: number,
    y0: number,
    r0: number,
    x1: number,
    y1: number,
    r1: number
  ): CanvasGradient;
  save(): void;
  restore(): void;
}

declare class OffscreenCanvas extends EventTarget {
  constructor(width: number, height: number);
  width: number;
  height: number;
  getContext(
    contextId: '2d',
    options?: CanvasRenderingContext2DSettings
  ): OffscreenCanvasRenderingContext2D | null;
  getContext(
    contextId: 'webgl2',
    options?: WebGLContextAttributes
  ): WebGL2RenderingContext | null;
  getContext(
    contextId: 'webgl',
    options?: WebGLContextAttributes
  ): WebGLRenderingContext | null;
}

interface HTMLCanvasElement {
  transferControlToOffscreen(): OffscreenCanvas;
}

interface WebGL2RenderingContext {
  texImage2D(
    target: GLenum,
    level: GLint,
    internalformat: GLint,
    format: GLenum,
    type: GLenum,
    source: TexImageSource | VideoFrame
  ): void;
  texSubImage2D(
    target: GLenum,
    level: GLint,
    xoffset: GLint,
    yoffset: GLint,
    format: GLenum,
    type: GLenum,
    source: TexImageSource | VideoFrame
  ): void;
}

interface WebGLRenderingContext {
  texImage2D(
    target: GLenum,
    level: GLint,
    internalformat: GLint,
    format: GLenum,
    type: GLenum,
    source: TexImageSource | VideoFrame
  ): void;
}

interface ZeehoTelemetrySnapshot {
  status: 'idle' | 'listening' | 'connecting' | 'streaming' | 'error';
  mode: 'hu' | 'loopback' | 'demo';
  endpoint: string;
  phoneAddr: string;
  mdnsActive: boolean;
  width: number;
  height: number;
  fps: number;
  bitrateMbps: number;
  latencyMs: number;
  rttMs: number;
  decodeMs: number;
  jitterMs: number;
  gopFrames: number;
  framesTotal: number;
  decodedFrames: number;
  renderedFrames: number;
  closedFrames: number;
  videoFrameLeaks: number;
  idrCount: number;
  droppedBeforeIDR: number;
  droppedBackpressure: number;
  droppedRenderFrames: number;
  stallCount: number;
  maxGapMs: number;
  lastGapMs: number;
  reconfigCount: number;
  decoderErrorCount: number;
  recoveryCount: number;
  wsReconnectCount: number;
  firstFrameMs: number;
  lastFrameAtMs: number;
  updatedAtMs: number;
  qrReady: boolean;
  qrSsid: string;
}

interface Window {
  __ZEEHO_TELEMETRY__?: Readonly<ZeehoTelemetrySnapshot>;
}
