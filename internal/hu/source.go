package hu

import (
	"fmt"
	"net"
	"net/netip"
)

// ProbeSource 从探针入站连接的 RemoteAddr 提取一个可回连的手机地址。
//
// 车机只能靠这条入站连接得知手机在哪（03 速查 §5：手机先探 HU:10930，车机才回连
// 手机的 10922/10921/10920），所以这里的归一化必须稳，不能把地址弄错。
//
// 处理规则：
//   - IPv4-mapped IPv6（`::ffff:192.168.1.5`）→ 归一成 `192.168.1.5`。
//     Go 在双栈 socket 上 accept IPv4 连接时就会给出这种形式，不还原的话
//     net.JoinHostPort 会拼成 `[::ffff:192.168.1.5]:10922`，在部分平台连不上。
//   - 全局 IPv6 → 原样保留，拨号时由 net.JoinHostPort 负责加方括号。
//   - 带 zone 的链路本地 IPv6（`fe80::1%en0`）→ **明确不支持**：回连需要把 zone
//     一路带到 dial，跨平台行为不一致，宁可报错让用户手填也不要连到错的接口上。
func ProbeSource(addr net.Addr) (string, error) {
	if addr == nil {
		return "", fmt.Errorf("探针连接没有远端地址")
	}
	raw := addr.String()
	ap, err := netip.ParseAddrPort(raw)
	if err != nil {
		// 少数 net.Addr 实现（例如测试用的 pipe）不带端口，退回按纯地址解析。
		host, _, splitErr := net.SplitHostPort(raw)
		if splitErr != nil {
			host = raw
		}
		parsed, parseErr := netip.ParseAddr(host)
		if parseErr != nil {
			return "", fmt.Errorf("探针来源地址 %q 无法解析: %w", raw, err)
		}
		return normalizeAddr(parsed, raw)
	}
	return normalizeAddr(ap.Addr(), raw)
}

func normalizeAddr(addr netip.Addr, raw string) (string, error) {
	// Unmap 把 ::ffff:a.b.c.d 折回真正的 IPv4。
	addr = addr.Unmap()
	if !addr.IsValid() {
		return "", fmt.Errorf("探针来源地址 %q 非法", raw)
	}
	if addr.Is4() {
		return addr.String(), nil
	}
	if addr.Zone() != "" {
		return "", fmt.Errorf("探针来源 %q 是带 zone 的链路本地 IPv6，回连不可靠；请在配置里手填手机 IP", raw)
	}
	if addr.IsLinkLocalUnicast() {
		return "", fmt.Errorf("探针来源 %q 是链路本地 IPv6，无法确定回连接口；请在配置里手填手机 IP", raw)
	}
	return addr.String(), nil
}
