/** 跨组件共享的小 UI 类型。放在 .ts 里而不是组件内，是为了能被 import type。 */

/** SegmentedControl 的一段。sub 是等宽小字副标题，用来放端口号这类协议数据。 */
export interface Segment {
  value: string;
  label: string;
  sub?: string;
  title?: string;
}
