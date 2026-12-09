//go:build wasip1 && wasm

package main

import (
	"unsafe"

	"zeeho-cast-server/wasm/core"
)

// engine lives in static linear memory (.bss); Go's GC is non-moving, so
// pointers into its fixed arrays remain valid and constant for the lifetime
// of the WebAssembly instance.
var engine core.Engine

func main() {}

//go:wasmexport wasm_in_ptr
func wasm_in_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.InBuf[0])))
}

//go:wasmexport wasm_in_cap
func wasm_in_cap() uint32 {
	return core.InBufCap
}

//go:wasmexport wasm_avcc_ptr
func wasm_avcc_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.AvccOut[0])))
}

//go:wasmexport wasm_desc_ptr
func wasm_desc_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.AvccDesc[0])))
}

//go:wasmexport wasm_desc_len
func wasm_desc_len() uint32 {
	return engine.DescLen()
}

//go:wasmexport wasm_codec_ptr
func wasm_codec_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.CodecStr[0])))
}

//go:wasmexport wasm_codec_len
func wasm_codec_len() uint32 {
	return engine.CodecLen()
}

//go:wasmexport wasm_telem_ptr
func wasm_telem_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.TelemOut[0])))
}

//go:wasmexport wasm_touch_ptr
func wasm_touch_ptr() uint32 {
	return uint32(uintptr(unsafe.Pointer(&engine.TouchOut[0])))
}

//go:wasmexport wasm_reset
func wasm_reset() {
	engine.Reset()
}

//go:wasmexport wasm_arm_idr_gate
func wasm_arm_idr_gate() {
	engine.ArmIDRGate()
}

//go:wasmexport wasm_ingest_annexb
func wasm_ingest_annexb(inLen uint32, tsUs uint64) uint32 {
	return engine.IngestInBuf(inLen, tsUs)
}

//go:wasmexport wasm_load_stream
func wasm_load_stream(inLen uint32) uint32 {
	return engine.LoadStream(inLen)
}

//go:wasmexport wasm_step_stream
func wasm_step_stream(idx uint32, tsUs uint64) uint32 {
	return engine.StepStream(idx, tsUs)
}

//go:wasmexport wasm_read_telemetry
func wasm_read_telemetry(nowUs uint64) uint32 {
	return engine.ReadTelemetry(nowUs)
}

//go:wasmexport wasm_record_decode_us
func wasm_record_decode_us(decodeUs uint32) {
	engine.RecordDecodeUs(decodeUs)
}

//go:wasmexport wasm_encode_touch
func wasm_encode_touch(action uint32, nx float32, ny float32, slot uint32, keyValue uint32, timestampMs uint64) uint32 {
	return engine.EncodeTouch(action, nx, ny, slot, keyValue, timestampMs)
}
