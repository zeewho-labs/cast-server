export interface WasmCoreExports {
  memory: WebAssembly.Memory;
  _initialize?: () => void;
  wasm_in_ptr: () => number;
  wasm_in_cap: () => number;
  wasm_avcc_ptr: () => number;
  wasm_desc_ptr: () => number;
  wasm_desc_len: () => number;
  wasm_codec_ptr: () => number;
  wasm_codec_len: () => number;
  wasm_telem_ptr: () => number;
  wasm_touch_ptr: () => number;
  wasm_reset: () => void;
  wasm_arm_idr_gate: () => void;
  wasm_ingest_annexb: (inLen: number, tsUs: bigint) => number;
  wasm_load_stream: (inLen: number) => number;
  wasm_step_stream: (idx: number, tsUs: bigint) => number;
  wasm_read_telemetry: (nowUs: bigint) => number;
  wasm_record_decode_us: (decodeUs: number) => void;
  wasm_encode_touch: (
    action: number,
    nx: number,
    ny: number,
    slot: number,
    keyValue: number,
    timestampMs: bigint
  ) => number;
}

const ERRNO_SUCCESS = 0;
const ERRNO_BADF = 8;
const ERRNO_NOSYS = 52;

const textDecoder = new TextDecoder();

function createWasiImports(getMemory: () => WebAssembly.Memory): WebAssembly.Imports {
  const view = (): DataView => new DataView(getMemory().buffer);
  const bytes = (): Uint8Array => new Uint8Array(getMemory().buffer);

  const handlers: Record<string, (...args: any[]) => number> = {
    args_sizes_get(argcPtr: number, argvBufSizePtr: number): number {
      const dv = view();
      dv.setUint32(argcPtr >>> 0, 0, true);
      dv.setUint32(argvBufSizePtr >>> 0, 0, true);
      return ERRNO_SUCCESS;
    },
    args_get(): number {
      return ERRNO_SUCCESS;
    },
    environ_sizes_get(countPtr: number, bufSizePtr: number): number {
      const dv = view();
      dv.setUint32(countPtr >>> 0, 0, true);
      dv.setUint32(bufSizePtr >>> 0, 0, true);
      return ERRNO_SUCCESS;
    },
    environ_get(): number {
      return ERRNO_SUCCESS;
    },
    clock_res_get(_id: number, resPtr: number): number {
      view().setBigUint64(resPtr >>> 0, 1000n, true);
      return ERRNO_SUCCESS;
    },
    clock_time_get(id: number, _precision: bigint, timePtr: number): number {
      const ns =
        id === 0
          ? BigInt(Date.now()) * 1000000n
          : BigInt(Math.round(performance.now() * 1e6));
      view().setBigUint64(timePtr >>> 0, ns, true);
      return ERRNO_SUCCESS;
    },
    fd_write(fd: number, iovsPtr: number, iovsLen: number, nwrittenPtr: number): number {
      const dv = view();
      const mem = bytes();
      let written = 0;
      let errText = '';
      for (let i = 0; i < (iovsLen >>> 0); i++) {
        const base = (iovsPtr >>> 0) + i * 8;
        const ptr = dv.getUint32(base, true);
        const len = dv.getUint32(base + 4, true);
        written += len;
        if (fd === 2 && len > 0) {
          errText += textDecoder.decode(mem.subarray(ptr, ptr + len));
        }
      }
      if (errText) {
        console.warn('[wasm stderr]', errText.trimEnd());
      }
      dv.setUint32(nwrittenPtr >>> 0, written >>> 0, true);
      return ERRNO_SUCCESS;
    },
    fd_read(_fd: number, _iovsPtr: number, _iovsLen: number, nreadPtr: number): number {
      view().setUint32(nreadPtr >>> 0, 0, true);
      return ERRNO_SUCCESS;
    },
    fd_close(): number {
      return ERRNO_SUCCESS;
    },
    fd_seek(_fd: number, _offset: bigint, _whence: number, newOffsetPtr: number): number {
      view().setBigUint64(newOffsetPtr >>> 0, 0n, true);
      return ERRNO_BADF;
    },
    fd_fdstat_get(fd: number, statPtr: number): number {
      if (fd !== 0 && fd !== 1 && fd !== 2) {
        return ERRNO_BADF;
      }
      const p = statPtr >>> 0;
      const mem = bytes();
      mem.fill(0, p, p + 24);
      mem[p] = 2; // FILETYPE_CHARACTER_DEVICE
      return ERRNO_SUCCESS;
    },
    fd_fdstat_set_flags(): number {
      return ERRNO_SUCCESS;
    },
    fd_prestat_get(): number {
      return ERRNO_BADF;
    },
    fd_prestat_dir_name(): number {
      return ERRNO_BADF;
    },
    fd_filestat_get(): number {
      return ERRNO_BADF;
    },
    fd_sync(): number {
      return ERRNO_SUCCESS;
    },
    poll_oneoff(
      inPtr: number,
      outPtr: number,
      nsubscriptions: number,
      neventsPtr: number
    ): number {
      const dv = view();
      const count = nsubscriptions >>> 0;
      if (count > 0) {
        const ip = inPtr >>> 0;
        const op = outPtr >>> 0;
        dv.setBigUint64(op, dv.getBigUint64(ip, true), true);
        dv.setUint16(op + 8, 0, true);
        dv.setUint8(op + 10, 0);
        dv.setUint32(neventsPtr >>> 0, 1, true);
      } else {
        dv.setUint32(neventsPtr >>> 0, 0, true);
      }
      return ERRNO_SUCCESS;
    },
    random_get(bufPtr: number, bufLen: number): number {
      const start = bufPtr >>> 0;
      const total = bufLen >>> 0;
      const mem = bytes();
      let offset = 0;
      while (offset < total) {
        const chunk = Math.min(65536, total - offset);
        crypto.getRandomValues(mem.subarray(start + offset, start + offset + chunk));
        offset += chunk;
      }
      return ERRNO_SUCCESS;
    },
    sched_yield(): number {
      return ERRNO_SUCCESS;
    },
    proc_exit(code: number): number {
      throw new Error(`WASI proc_exit(${code})`);
    },
  };

  const proxy = new Proxy(handlers, {
    get(target, prop: string) {
      if (prop in target) {
        return target[prop];
      }
      return () => ERRNO_NOSYS;
    },
  });

  return {
    wasi_snapshot_preview1: proxy,
  };
}

export async function loadWasmCore(wasmUrl: string): Promise<WasmCoreExports> {
  let memoryRef: WebAssembly.Memory | null = null;
  const imports = createWasiImports(() => {
    if (!memoryRef) {
      throw new Error('Wasm memory unavailable');
    }
    return memoryRef;
  });

  const resp = await fetch(wasmUrl);
  if (!resp.ok) {
    throw new Error(`WASM HTTP ${resp.status}`);
  }

  let result: WebAssembly.WebAssemblyInstantiatedSource;
  if (typeof WebAssembly.instantiateStreaming === 'function') {
    try {
      result = await WebAssembly.instantiateStreaming(resp.clone(), imports);
    } catch {
      const buf = await resp.arrayBuffer();
      result = await WebAssembly.instantiate(buf, imports);
    }
  } else {
    const buf = await resp.arrayBuffer();
    result = await WebAssembly.instantiate(buf, imports);
  }

  const exports = result.instance.exports as unknown as WasmCoreExports;
  if (!exports.memory) {
    throw new Error('WASM memory export missing');
  }
  memoryRef = exports.memory;
  if (typeof exports._initialize === 'function') {
    exports._initialize();
  }
  return exports;
}
