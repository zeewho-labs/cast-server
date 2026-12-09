// Package protocol 实现 EasyConnection / ZEEHO 投屏线协议的纯编解码，不做任何 IO。
//
// 实现依据（按优先级）：
//
//  1. easyconn-pi/src/protocol.rs、easyconn-pi/src/easyconn.rs —— 真机跑通过的 Rust 手机端；
//     与文档冲突时以它为准。
//  2. docs/01easyconn_cast/03-线协议速查.md —— CmdBase 16B、Mirror Ctrl 8B、Mirror Data、建链顺序。
//  3. docs/projection-protocol.md —— §2.2 命令字全表、§5.6 ReqConfigCapture 32B、§7.4 拉流时序。
//  4. EasyConnIPAClient/EasyConnIPA/Shared/EasyConnProtocol.swift —— 实际要对接的 iOS 手机端。
package protocol
