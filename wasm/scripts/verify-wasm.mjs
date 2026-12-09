#!/usr/bin/env node
/**
 * End-to-end verification and performance benchmark for frontend/public/cast-core.wasm
 * using a minimal browser-compatible WASI Preview 1 shim (zero external dependencies).
 */

import assert from "node:assert/strict";
import { webcrypto } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "../..");
const wasmPath = path.join(repoRoot, "frontend/public/cast-core.wasm");
const standbyPublicPath = path.join(repoRoot, "frontend/public/standby-1024x600.h264");
const standbySourcePath = path.join(repoRoot, "internal/media/assets/standby-1024x600.h264");

const FLAG_KEYFRAME = 1 << 24;
const FLAG_CONFIG_CHANGED = 1 << 25;
const FLAG_HAS_CONFIG = 1 << 26;
const FLAG_ERROR = 1 << 27;
const AVCC_LEN_MASK = 0x00ffffff;

function createMinimalWasiShim() {
  let memory = null;
  const view = () => new DataView(memory.buffer);
  const bytes = () => new Uint8Array(memory.buffer);
  const dec = new TextDecoder();

  return {
    bindMemory(mem) {
      memory = mem;
    },
    imports: {
      wasi_snapshot_preview1: {
        args_sizes_get(argcPtr, argvBufSizePtr) {
          const dv = view();
          dv.setUint32(argcPtr, 0, true);
          dv.setUint32(argvBufSizePtr, 0, true);
          return 0;
        },
        args_get() {
          return 0;
        },
        environ_sizes_get(countPtr, bufSizePtr) {
          const dv = view();
          dv.setUint32(countPtr, 0, true);
          dv.setUint32(bufSizePtr, 0, true);
          return 0;
        },
        environ_get() {
          return 0;
        },
        clock_time_get(_clockId, _precision, outPtr) {
          const nowNs = BigInt(Math.round(performance.now() * 1e6));
          view().setBigUint64(outPtr, nowNs, true);
          return 0;
        },
        fd_write(fd, iovsPtr, iovsLen, nwrittenPtr) {
          const dv = view();
          const mem = bytes();
          let written = 0;
          for (let i = 0; i < iovsLen; i++) {
            const ptr = dv.getUint32(iovsPtr + i * 8, true);
            const len = dv.getUint32(iovsPtr + i * 8 + 4, true);
            written += len;
            if (fd === 2 && len > 0) {
              process.stderr.write(dec.decode(mem.subarray(ptr, ptr + len)));
            }
          }
          dv.setUint32(nwrittenPtr, written, true);
          return 0;
        },
        random_get(bufPtr, bufLen) {
          webcrypto.getRandomValues(bytes().subarray(bufPtr, bufPtr + bufLen));
          return 0;
        },
        sched_yield() {
          return 0;
        },
        poll_oneoff(_inPtr, _outPtr, _nsub, neventsPtr) {
          view().setUint32(neventsPtr, 0, true);
          return 0;
        },
        proc_exit(code) {
          throw new Error(`WASM called proc_exit(${code})`);
        },
      },
    },
  };
}

function readTelemetry96(memory, ptr) {
  const dv = new DataView(memory.buffer, ptr, 96);
  return {
    width: dv.getUint32(0, true),
    height: dv.getUint32(4, true),
    fps: dv.getFloat32(8, true),
    bitrateMbps: dv.getFloat32(12, true),
    jitterMs: dv.getFloat32(16, true),
    decodeMs: dv.getFloat32(20, true),
    gopFrames: dv.getUint32(24, true),
    lastFrameBytes: dv.getUint32(28, true),
    framesTotal: dv.getBigUint64(32, true),
    bytesTotal: dv.getBigUint64(40, true),
    idrCount: dv.getUint32(48, true),
    spsCount: dv.getUint32(52, true),
    ppsCount: dv.getUint32(56, true),
    nonAnnexBCount: dv.getUint32(60, true),
    droppedBeforeIDR: dv.getUint32(64, true),
    flags: dv.getUint32(68, true),
    profileIdc: dv.getUint32(72, true),
    levelIdc: dv.getUint32(76, true),
    stallCount: dv.getUint32(80, true),
    maxGapMs: dv.getUint32(84, true),
    reconfigCount: dv.getUint32(88, true),
    lastGapMs: dv.getUint32(92, true),
  };
}

async function main() {
  const wasmBytes = fs.readFileSync(wasmPath);
  const standbyPublic = fs.readFileSync(standbyPublicPath);
  const standbySource = fs.readFileSync(standbySourcePath);

  assert.equal(
    Buffer.compare(standbyPublic, standbySource),
    0,
    "frontend/public/standby-1024x600.h264 must match internal/media/assets/standby-1024x600.h264",
  );

  const wasi = createMinimalWasiShim();
  const { instance } = await WebAssembly.instantiate(wasmBytes, wasi.imports);
  const ex = instance.exports;
  assert.ok(ex.memory instanceof WebAssembly.Memory, "missing memory export");
  wasi.bindMemory(ex.memory);

  assert.equal(typeof ex._initialize, "function", "missing _initialize export");
  ex._initialize();

  const requiredExports = [
    "wasm_in_ptr",
    "wasm_in_cap",
    "wasm_avcc_ptr",
    "wasm_desc_ptr",
    "wasm_desc_len",
    "wasm_codec_ptr",
    "wasm_codec_len",
    "wasm_telem_ptr",
    "wasm_touch_ptr",
    "wasm_reset",
    "wasm_arm_idr_gate",
    "wasm_ingest_annexb",
    "wasm_load_stream",
    "wasm_step_stream",
    "wasm_read_telemetry",
    "wasm_record_decode_us",
    "wasm_encode_touch",
  ];
  for (const name of requiredExports) {
    assert.equal(typeof ex[name], "function", `missing export ${name}`);
  }

  const inPtr = ex.wasm_in_ptr() >>> 0;
  const inCap = ex.wasm_in_cap() >>> 0;
  const avccPtr = ex.wasm_avcc_ptr() >>> 0;
  const descPtr = ex.wasm_desc_ptr() >>> 0;
  const codecPtr = ex.wasm_codec_ptr() >>> 0;
  const telemPtr = ex.wasm_telem_ptr() >>> 0;
  const touchPtr = ex.wasm_touch_ptr() >>> 0;
  assert.equal(inCap, 2 * 1024 * 1024, "IN_BUF capacity must be 2 MiB");

  // Helper to copy into IN_BUF and ingest.
  const ingestBytes = (buf, tsUs) => {
    new Uint8Array(ex.memory.buffer, inPtr, buf.length).set(buf);
    return ex.wasm_ingest_annexb(buf.length, BigInt(tsUs)) >>> 0;
  };

  // 1. Real standby-1024x600.h264 ingest.
  ex.wasm_reset();
  const res0 = ingestBytes(standbyPublic, 1_000_000);
  const avccLen0 = res0 & AVCC_LEN_MASK;
  assert.equal(res0 & FLAG_ERROR, 0, "unexpected error on standby frame");
  assert.notEqual(res0 & FLAG_KEYFRAME, 0, "expected keyframe flag");
  assert.notEqual(res0 & FLAG_CONFIG_CHANGED, 0, "expected configChanged flag");
  assert.notEqual(res0 & FLAG_HAS_CONFIG, 0, "expected hasConfig flag");
  assert.equal(avccLen0, 4 + 606 + 4 + 2374, "AVCC length must equal SEI + IDR with 4B length prefixes");

  const avccView = new DataView(ex.memory.buffer, avccPtr, avccLen0);
  assert.equal(avccView.getUint32(0, false), 606, "first AVCC NAL must be 606B SEI");
  assert.equal(avccView.getUint8(4) & 0x1f, 6, "first AVCC NAL type must be SEI(6)");
  assert.equal(avccView.getUint32(4 + 606, false), 2374, "second AVCC NAL must be 2374B IDR");
  assert.equal(avccView.getUint8(4 + 606 + 4) & 0x1f, 5, "second AVCC NAL type must be IDR(5)");

  const codecLen = ex.wasm_codec_len() >>> 0;
  assert.equal(codecLen, 11);
  const codecStr = new TextDecoder().decode(new Uint8Array(ex.memory.buffer, codecPtr, codecLen));
  assert.equal(codecStr, "avc1.42c01f");

  const descLen = ex.wasm_desc_len() >>> 0;
  assert.equal(descLen, 41);
  const descBytes = new Uint8Array(ex.memory.buffer, descPtr, descLen);
  assert.deepEqual(Array.from(descBytes.slice(0, 8)), [0x01, 0x42, 0xc0, 0x1f, 0xff, 0xe1, 0x00, 0x19]);

  assert.equal(ex.wasm_read_telemetry(1_000_000n) >>> 0, 96);
  const tm0 = readTelemetry96(ex.memory, telemPtr);
  assert.equal(tm0.width, 1024);
  assert.equal(tm0.height, 600);
  assert.equal(tm0.profileIdc, 66);
  assert.equal(tm0.levelIdc, 31);
  assert.equal(tm0.framesTotal, 1n);
  assert.equal(tm0.bytesTotal, 3024n);
  assert.equal(tm0.idrCount, 1);
  assert.equal(tm0.spsCount, 1);
  assert.equal(tm0.ppsCount, 1);
  assert.equal(tm0.flags, 0x0f);
  assert.equal(tm0.reconfigCount, 0);

  // 2. Identical second ingest -> configChanged=0, reconfigCount=0.
  const res1 = ingestBytes(standbyPublic, 1_033_333);
  assert.equal(res1 & FLAG_CONFIG_CHANGED, 0);
  assert.notEqual(res1 & FLAG_HAS_CONFIG, 0);
  assert.notEqual(res1 & FLAG_KEYFRAME, 0);

  // 3. Arm IDR gate + P-frame dropped + stall gap (>1000ms) + PPS change reconfig.
  ex.wasm_arm_idr_gate();
  const pFrame = Uint8Array.from([0, 0, 0, 1, 0x41, 0x9a, 0x22, 0x11]);
  const resDrop = ingestBytes(pFrame, 2_533_333); // +1500ms stall gap
  assert.equal(resDrop & AVCC_LEN_MASK, 0, "P-frame must be dropped while IDR gate armed");

  // Mutated PPS + IDR to trigger dynamic reconfigCount increment.
  const mutatedStandby = Uint8Array.from(standbyPublic);
  // PPS is at offset 29+4=33..37 (5 bytes: 68 ce 0f 2c 80); tweak byte 36.
  mutatedStandby[36] ^= 0x01;
  const resReconf = ingestBytes(mutatedStandby, 2_566_666);
  assert.notEqual(resReconf & FLAG_CONFIG_CHANGED, 0, "mutated PPS must set configChanged");
  assert.notEqual(resReconf & FLAG_KEYFRAME, 0, "IDR must open IDR gate");

  ex.wasm_record_decode_us(4200);
  assert.equal(ex.wasm_read_telemetry(2_566_666n) >>> 0, 96);
  const tm1 = readTelemetry96(ex.memory, telemPtr);
  assert.equal(tm1.droppedBeforeIDR, 1);
  assert.equal(tm1.stallCount, 1);
  assert.equal(tm1.maxGapMs, 1500);
  assert.equal(tm1.lastGapMs, 33);
  assert.equal(tm1.reconfigCount, 1);
  assert.ok(Math.abs(tm1.decodeMs - 4.2) < 0.01, `decodeMs=${tm1.decodeMs}`);

  // 4. Standalone stream load + step.
  ex.wasm_reset();
  new Uint8Array(ex.memory.buffer, inPtr, standbyPublic.length).set(standbyPublic);
  const auCount = ex.wasm_load_stream(standbyPublic.length) >>> 0;
  assert.equal(auCount, 1);
  for (let i = 0; i < 10; i++) {
    const r = ex.wasm_step_stream(i, BigInt(i * 33_333)) >>> 0;
    assert.equal(r & FLAG_ERROR, 0);
    assert.equal(r & AVCC_LEN_MASK, avccLen0);
    assert.notEqual(r & FLAG_KEYFRAME, 0);
    assert.equal(Boolean(r & FLAG_CONFIG_CHANGED), i === 0);
  }
  assert.equal(ex.wasm_read_telemetry(BigInt(9 * 33_333)) >>> 0, 96);
  const tmStream = readTelemetry96(ex.memory, telemPtr);
  assert.ok(tmStream.fps >= 29.0 && tmStream.fps <= 31.0, `unexpected demo fps: ${tmStream.fps}`);

  // 5. Touch encoding (22B WS 0x10 frame).
  const touchLen = ex.wasm_encode_touch(2, 0.5, 0.25, 1, 0, 1733749200123n) >>> 0;
  assert.equal(touchLen, 22);
  const tBuf = new Uint8Array(ex.memory.buffer, touchPtr, 22);
  const tView = new DataView(ex.memory.buffer, touchPtr, 22);
  assert.deepEqual(Array.from(tBuf.slice(0, 4)), [0x5a, 0x10, 0x00, 18]);
  assert.equal(tView.getUint16(4, true), 2);
  assert.equal(tView.getUint16(6, true), 5000);
  assert.equal(tView.getUint16(8, true), 2500);
  assert.equal(tView.getUint16(10, true), 1);
  assert.equal(tView.getUint16(12, true), 0);
  assert.equal(tView.getBigUint64(14, true), 1733749200123n);
  assert.equal(ex.wasm_encode_touch(0, 0.5, 0.5, 0, 0, 0n) >>> 0, 0, "invalid action must return 0");
  assert.equal(ex.wasm_encode_touch(5, 0.5, 0.5, 0, 0, 0n) >>> 0, 0, "invalid action must return 0");

  // 6. Hot-path performance benchmark + memory stability check (10,000 calls).
  ex.wasm_reset();
  new Uint8Array(ex.memory.buffer, inPtr, standbyPublic.length).set(standbyPublic);
  ex.wasm_ingest_annexb(standbyPublic.length, 0n); // warm up config
  const memBefore = ex.memory.buffer.byteLength;

  const N = 10_000;
  let sink = 0;
  const t0 = performance.now();
  for (let i = 1; i <= N; i++) {
    sink ^= ex.wasm_ingest_annexb(standbyPublic.length, BigInt(i * 33_333));
  }
  const ingestTotalMs = performance.now() - t0;
  const ingestNsPerCall = (ingestTotalMs * 1e6) / N;

  const t1 = performance.now();
  for (let i = 0; i < N; i++) {
    sink ^= ex.wasm_read_telemetry(BigInt(N * 33_333));
  }
  const telemTotalMs = performance.now() - t1;
  const telemNsPerCall = (telemTotalMs * 1e6) / N;

  const t2 = performance.now();
  for (let i = 0; i < N; i++) {
    sink ^= ex.wasm_encode_touch(3, 0.42, 0.73, 0, 0, BigInt(i));
  }
  const touchTotalMs = performance.now() - t2;
  const touchNsPerCall = (touchTotalMs * 1e6) / N;

  const memAfter = ex.memory.buffer.byteLength;
  assert.equal(memAfter, memBefore, `Wasm linear memory grew during hot loop: ${memBefore} -> ${memAfter}`);

  console.log("PASS verify-wasm.mjs");
  console.log(`  wasm size      : ${wasmBytes.length} bytes (${(wasmBytes.length / 1024).toFixed(1)} KiB)`);
  console.log(`  linear memory  : ${(memAfter / (1024 * 1024)).toFixed(2)} MiB (0 bytes growth over ${N * 3} hot calls)`);
  console.log(`  standby codec  : ${codecStr}, 1024x600, avcC=${descLen}B, avccChunk=${avccLen0}B`);
  console.log(`  ingest_annexb  : ${N} calls in ${ingestTotalMs.toFixed(2)} ms (${ingestNsPerCall.toFixed(1)} ns/call)`);
  console.log(`  read_telemetry : ${N} calls in ${telemTotalMs.toFixed(2)} ms (${telemNsPerCall.toFixed(1)} ns/call)`);
  console.log(`  encode_touch   : ${N} calls in ${touchTotalMs.toFixed(2)} ms (${touchNsPerCall.toFixed(1)} ns/call)`);
  if (sink === 0xdeadbeef) console.log(sink);
}

main().catch((err) => {
  console.error("FAIL verify-wasm.mjs:", err);
  process.exit(1);
});
