/**
 * 配置表单的元数据：分组、控件类型、中文说明。
 * 把这些从组件里抽出来，是因为 session.Config 有 60+ 字段，
 * 写死在模板里既没法复用也没法保证「字段类型对得上后端」。
 * 说明文字尽量写成「这个开关改了会导致什么协议行为」，而不是重复字段名。
 *
 * GUI 只扮演车机（HU）接收端，所以这里只列车机角色真的会读到的字段。
 * `session.Config` 里的手机模拟器字段一个都没删——表单提交的是整份 config
 * 的副本，没露出来的字段原样回传，`cmd/loopback` 与 `zeeho-serve -role phone`
 * 照旧使用它们。
 */
import type { session } from "../../wailsjs/go/models";
import { bps, hex32 } from "./format";

export type ConfigKey = keyof session.Config;

export type FieldKind = "text" | "number" | "bool" | "select" | "hex";

export interface SelectOption {
  value: string | number;
  label: string;
}

export interface FieldDef {
  key: ConfigKey;
  label: string;
  kind: FieldKind;
  hint?: string;
  options?: SelectOption[];
  min?: number;
  max?: number;
  placeholder?: string;
  /** 输入框右侧的辅助读数，例如 bitRate 换算成 Mbps、token 显示 0x。 */
  readout?: (v: number) => string;
  /** 占满整行（长路径、UUID 之类）。 */
  wide?: boolean;
}

export interface FieldGroup {
  id: string;
  title: string;
  hint: string;
  fields: FieldDef[];
}

const PORT: Pick<FieldDef, "kind" | "min" | "max"> = { kind: "number", min: 1, max: 65535 };
const MS: Pick<FieldDef, "kind" | "min" | "max"> = { kind: "number", min: 0, max: 60000 };

export const GROUPS: FieldGroup[] = [
  {
    id: "conn",
    title: "连接与端口",
    hint: "探针口在本机（车机侧）监听；PXC / Ctrl / Data 三口都在手机侧监听，由本机主动 connect。",
    fields: [
      {
        key: "phoneHost",
        label: "手机地址 phoneHost（可留空）",
        kind: "text",
        placeholder: "留空则等探针自动学习",
        hint: "手填的手机 IP。默认策略下探针学到的地址会覆盖它；只想用手填值就把策略改成「手填优先」或「仅手填」。启动前也可以用环境变量 ZEEHO_CAST_PHONE_HOST 指定，那条路会自动切到手填优先。",
      },
      {
        key: "probeBindHost",
        label: "探针监听地址",
        kind: "text",
        placeholder: "0.0.0.0",
        hint: "车机探针 bind 地址，0.0.0.0 = 所有网卡；也可以填具体 IP 或网卡名（en0）把监听钉在局域网卡上。",
      },
      {
        key: "dialBindHost",
        label: "回连源地址（可留空）",
        kind: "text",
        placeholder: "留空由系统路由表决定",
        wide: true,
        hint: "回连手机 PXC/Ctrl/Data 三口时绑定的本地源地址，可填 IP 或网卡名（en0）。本机开着 Clash TUN 之类的隧道时默认路由指向 utun，系统会挑出隧道里的源地址、包有去无回；填 en0 就绕开了这一步。",
      },
      {
        key: "probePort",
        label: "探针口 probePort",
        ...PORT,
        hint: "车机侧一次性握手口：收 0x70000010，回 0x70000011。bind 冲突会自动 +1 重试。",
      },
      {
        key: "pxcPort",
        label: "PXC 口",
        ...PORT,
        hint: "C2P + P2C 通道：ConnectType / ClientInfo / 心跳都走这里。",
      },
      {
        key: "ctrlPort",
        label: "Mirror Ctrl 口",
        ...PORT,
        hint: "命令通道：config(16) / start(112) / 触摸回注。",
      },
      {
        key: "dataPort",
        label: "Mirror Data 口",
        ...PORT,
        hint: "码流通道：114 一帧一请求地把 H.264 拉回来。",
      },
      {
        key: "phoneAddrPolicy",
        label: "手机地址来源策略",
        kind: "select",
        options: [
          { value: "learnFirst", label: "自动学习优先（默认）" },
          { value: "manualFirst", label: "手填优先" },
          { value: "learnOnly", label: "仅自动学习" },
          { value: "manualOnly", label: "仅手填" },
        ],
        wide: true,
        hint: "车机只能从探针入站连接的源地址得知手机在哪。默认优先用学到的地址，手填只作覆盖或兜底；两者都没有就等手机来探。",
      },
      {
        key: "advertiseMdns",
        label: "广播 mDNS",
        kind: "bool",
        hint: "广播 _EasyConn._tcp，让手机能发现车机。",
      },
      {
        key: "serviceInstance",
        label: "mDNS 实例名",
        kind: "text",
        placeholder: "EasyConn",
        hint: "Android MDNSClient 只接受 EasyConn，允许尾缀「 (N)」。",
      },
      {
        key: "mdnsHostname",
        label: "mDNS 主机名",
        kind: "text",
        placeholder: "留空用系统主机名",
        hint: "广播里的 host 字段，留空则用本机主机名。",
      },
    ],
  },
  {
    id: "gateway",
    title: "网关探针（找网络里的真车）",
    hint: "本机扮演车机时不需要发现车机，所以启动与网络变化那两轮探测整轮跳过；这里的参数只作用于手动点「重探网关」——那是明确的用户意图，用来确认这个网络里到底有没有一台真车在应答 10930。探针会自称是手机，判定依据是完整握手 ACK 而不是端口开放。",
    fields: [
      {
        key: "autoProbeGateway",
        label: "自动探测",
        kind: "bool",
        hint: "车机角色下启动与网络变化那两轮本来就跳过（自己没必要探自己），所以这个开关在 GUI 里只决定日志怎么写；真正会发探针的是手动「重探网关」。",
      },
      {
        key: "phoneProbeHost",
        label: "手填候选地址",
        kind: "text",
        hint: "追加一个候选地址一起探。默认路由与网段推断都不命中时用它点名要探的那台。",
      },
      {
        key: "phoneType",
        label: "探针自称机型",
        kind: "select",
        options: [
          { value: "Android", label: "Android → transportType 2" },
          { value: "iOS", label: "iOS → transportType 6" },
        ],
        hint: "本机发出去的探针在 body 里自称的机型，车端只认 Android / iOS，别的值会被拒。与入站探针无关——真机探进来时用的是手机自己上报的值。",
      },
      {
        key: "phonePackage",
        label: "探针自称包名",
        kind: "text",
        hint: "同上，探针 body 里的 packageName。留空则跟车机身份的包名一致。",
      },
      {
        key: "gatewayProbeTimeoutMs",
        ...MS,
        label: "单次超时 ms",
        min: 100,
        max: 5000,
        hint: "只是探活，比车端自己的 3s 连接超时短得多；调大能容忍慢网络，但一轮会更久。",
      },
      {
        key: "gatewayProbeConcurrency",
        label: "并发拨号数",
        kind: "number",
        min: 1,
        max: 128,
        hint: "候选×端口维度的并发上限，避免一次打开几十个 socket。",
      },
      {
        key: "gatewayWatchIntervalMs",
        ...MS,
        label: "网络快照轮询 ms",
        min: 1000,
        max: 60000,
        hint: "跨平台监听网络变化事件代价太大，这里轮询网卡/网关指纹，只有指纹变了才真的发探针。",
      },
      {
        key: "gatewayIncludeKnown",
        label: "探已知值 192.168.0.1",
        kind: "bool",
        hint: "文档 §7.4 真机日志里的车机地址，作为默认路由与网段推断都不命中时的兜底。",
      },
    ],
  },
  {
    id: "capture",
    title: "采集参数",
    hint: "对应 Mirror Ctrl config(16) 的 32B 载荷，是车机向手机「点菜」的编码参数。",
    fields: [
      { key: "width", label: "宽 width", kind: "number", min: 0, hint: "请求采集宽度，后端会做 16 对齐。" },
      { key: "height", label: "高 height", kind: "number", min: 0, hint: "请求采集高度，后端会做 16 对齐。" },
      { key: "fps", label: "帧率 fps", kind: "number", min: 0, max: 120, hint: "期望帧率 wantFPS。" },
      {
        key: "bitRate",
        label: "码率 bitRate",
        kind: "number",
        min: 0,
        readout: bps,
        hint: "期望码率，单位 bps（默认 3000000 = 3 Mbps）。",
      },
      {
        key: "encoder",
        label: "编码器 encoder",
        kind: "select",
        options: [
          { value: 1, label: "1 · JPEG" },
          { value: 2, label: "2 · H.264" },
        ],
        hint: "wantEncoder。本工具的拉流与落盘按 H.264 Annex-B 解析。",
      },
      {
        key: "orientation",
        label: "朝向 orientation",
        kind: "select",
        options: [
          { value: 0, label: "0 · 默认" },
          { value: 1, label: "1" },
          { value: 2, label: "2" },
          { value: 3, label: "3 · 圆屏横" },
          { value: 4, label: "4 · 圆屏竖" },
        ],
        hint: "载荷 offset 26。3/4 是圆屏变体。",
      },
      {
        key: "touchMode",
        label: "触控模式 touchMode",
        kind: "number",
        min: 0,
        max: 255,
        hint: "载荷 offset 25，bit0 = 支持多点触控。",
      },
      {
        key: "supportExtend",
        label: "声明支持 extend",
        kind: "bool",
        hint: "config 载荷里置 extend 标志位，影响手机应答的 capture 结构长度（8B / 9B）。",
      },
      {
        key: "sendConfigExtend",
        label: "发 configExtend(96)",
        kind: "bool",
        hint: "config 之后再发可选的 96 命令。老固件不认时可以关掉排查。",
      },
      {
        key: "sendGetVersion",
        label: "发 getVersion(48)",
        kind: "bool",
        hint: "config 之前先探一次版本。关掉可以验证手机端是否强依赖它。",
      },
    ],
  },
  {
    id: "wire",
    title: "线协议策略",
    hint: "8 字节短头之后那 4 字节 trailer 怎么填、帧体是否 XOR —— 逆向时最常来回试的一组。",
    fields: [
      {
        key: "xorKey",
        label: "XOR 掩码 xorKey",
        kind: "hex",
        readout: (v) => hex32(v),
        hint: "帧体混淆掩码，0 = 不混淆。",
      },
      {
        key: "trailerPolicy",
        label: "trailer 策略",
        kind: "select",
        options: [
          { value: "token", label: "token · trailer 写固定 token" },
          { value: "lenXorType", label: "lenXorType · trailer = len ^ type" },
        ],
        hint: "决定短头后 4 字节的语义，两种实现都在真机上见过。",
      },
      {
        key: "requestToken",
        label: "请求 token",
        kind: "hex",
        readout: (v) => hex32(v),
        hint: "请求帧 trailer。Android Protocol.TOKEN = 2015 (0x7DF)。",
      },
      {
        key: "replyToken",
        label: "应答 token",
        kind: "hex",
        readout: (v) => hex32(v),
        hint: "应答帧 trailer。AbstractSocket.sendData() 固定写 0。",
      },
      {
        key: "strictTrailer",
        label: "严格校验 trailer",
        kind: "bool",
        hint: "开：对端 trailer 不符就报错断开（用来确认对端实现）。关：只告警。",
      },
      {
        key: "sendConnectType",
        label: "发 ConnectType 0x10000",
        kind: "bool",
        hint: "PXC 建链后先发 bootstrap，等 0x10001 应答。",
      },
      {
        key: "sendExtraBandwidth",
        label: "发 Extra/FTP 0x10690",
        kind: "bool",
        hint: "clientInfo 之后补发。iOS 客户端收到它才会取消 P2C bootstrap 超时，默认必须开。",
      },
    ],
  },
  {
    id: "identity",
    title: "车机身份",
    hint: "ClientInfo 0x10010 的字段与 mDNS TXT 内容。手机端会据此判断要不要放行。",
    fields: [
      { key: "huid", label: "HUID", kind: "text", wide: true, hint: "车机唯一标识，参与 encryptedHUID 校验。" },
      { key: "huName", label: "车机名 huName", kind: "text", hint: "展示名，会出现在手机端 UI 上。" },
      { key: "uuid", label: "UUID", kind: "text", wide: true, hint: "会话 UUID。" },
      { key: "package", label: "包名 package", kind: "text", hint: "车机 App 包名，手机端可能白名单校验。" },
      { key: "channel", label: "渠道 channel", kind: "text", hint: "渠道标识。" },
      { key: "flavor", label: "flavor", kind: "number", hint: "构建风味号，默认 65537 = 0x10001。" },
      { key: "carBrand", label: "品牌 carBrand", kind: "text", hint: "车辆品牌。" },
      { key: "carModel", label: "车型 carModel", kind: "text", hint: "车辆型号。" },
      {
        key: "supportFunction",
        label: "supportFunction",
        kind: "number",
        readout: (v) => hex32(v, 4),
        hint: "能力位图，按位声明支持的功能。",
      },
      {
        key: "supportConnect",
        label: "supportConnect",
        kind: "number",
        readout: (v) => hex32(v, 4),
        hint: "支持的连接方式位图。",
      },
      {
        key: "transportType",
        label: "transportType",
        kind: "select",
        options: [
          { value: 2, label: "2 · Android" },
          { value: 6, label: "6 · iOS" },
        ],
        hint: "由探针 body 的 phoneType 决定，两侧必须一致。",
      },
      {
        key: "verifyHuid",
        label: "校验 encryptedHUID",
        kind: "bool",
        hint: "开：手机给了 RSA 公钥就验一遍 HUID 证明；关：跳过（对端实现不全时用）。",
      },
      {
        key: "configCarriesHuid",
        label: "config 携带 HUID",
        kind: "bool",
        hint: "把 HUID 塞进 config 载荷。部分固件要求，多数不要。",
      },
    ],
  },
  {
    id: "timing",
    title: "超时与节奏",
    hint: "毫秒。拉流节奏直接决定观测到的 fps，排查卡顿先动这里。",
    fields: [
      { key: "connectTimeoutMs", label: "TCP connect 超时", ...MS, hint: "连手机三个口的单次超时。" },
      { key: "ctrlTimeoutMs", label: "Ctrl 读超时", ...MS, hint: "Mirror Ctrl 等应答的超时。" },
      { key: "pxcTimeoutMs", label: "PXC 读超时", ...MS, hint: "PXC 等应答的超时。" },
      { key: "heartbeatMs", label: "PXC 心跳间隔", ...MS, hint: "0x70000000 → 0x70000001 的发送间隔。" },
      { key: "ctrlHeartbeatMs", label: "Ctrl 心跳间隔", ...MS, hint: "Mirror Ctrl 保活间隔。" },
      {
        key: "pullIntervalMs",
        label: "拉流间隔 pullIntervalMs",
        kind: "number",
        min: 0,
        max: 10000,
        hint: "默认 33ms ≈ 30fps，对齐真车按显示刷新拉流的节奏。0 = 全速，回环上会跑到上万 fps 并很快写满磁盘，只在压测时用。",
      },
      { key: "pullTimeoutMs", label: "拉流超时", ...MS, hint: "单个 114 等应答的超时，超时计入 timeouts。" },
      { key: "autoReconnect", label: "自动重连", kind: "bool", hint: "会话异常结束后按下方延时重新走一遍握手。" },
      { key: "reconnectDelayMs", label: "重连延时", ...MS, hint: "重连之间的等待。" },
    ],
  },
  {
    id: "output",
    title: "码流落盘与日志",
    hint: "落盘的是裸 Annex-B H.264，可以直接喂 ffplay。",
    fields: [
      { key: "recordStream", label: "落盘码流", kind: "bool", hint: "关掉则只统计不写文件。" },
      {
        key: "maxStreamMb",
        label: "码流文件上限 MB",
        kind: "number",
        min: 0,
        max: 100000,
        hint: "写满就停止录制并告警，防止长时间会话把磁盘写满。0 = 不限（不建议）。",
      },
      { key: "outputDir", label: "输出目录", kind: "text", wide: true, hint: "码流文件所在目录。" },
      {
        key: "logLevel",
        label: "日志级别",
        kind: "select",
        options: [
          { value: "debug", label: "debug · 含逐帧" },
          { value: "info", label: "info" },
          { value: "warn", label: "warn" },
          { value: "error", label: "error" },
        ],
        hint: "后端过滤下限。debug 会把每帧都记下来，长时间跑建议调到 info。",
      },
    ],
  },
];
