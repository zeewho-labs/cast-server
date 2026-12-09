package hu

import (
	"net"
	"strings"
	"testing"
)

// fakeAddr 让我们能构造出真实 socket 很难复现的 RemoteAddr 形态。
type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

func TestProbeSourceNormalizesIPv4MappedIPv6(t *testing.T) {
	// Go 在双栈 socket 上 accept IPv4 连接时给出的就是这种形式；
	// 不还原会拼成 [::ffff:192.168.1.5]:10922，部分平台连不上。
	cases := map[string]string{
		"[::ffff:192.168.1.5]:53124": "192.168.1.5",
		"192.168.1.5:53124":          "192.168.1.5",
		"127.0.0.1:61000":            "127.0.0.1",
		"[::ffff:127.0.0.1]:61000":   "127.0.0.1",
		"10.0.0.7:1":                 "10.0.0.7",
	}
	for raw, want := range cases {
		got, err := ProbeSource(fakeAddr(raw))
		if err != nil {
			t.Fatalf("%s 应能解析: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s → %q，期望 %q", raw, got, want)
		}
	}
}

func TestProbeSourceAcceptsGlobalIPv6(t *testing.T) {
	got, err := ProbeSource(fakeAddr("[2001:db8::1234]:53124"))
	if err != nil {
		t.Fatalf("全局 IPv6 应被接受: %v", err)
	}
	if got != "2001:db8::1234" {
		t.Fatalf("IPv6 归一化结果 %q", got)
	}
	// 回连时要靠 JoinHostPort 加方括号，这里确认拼出来的地址是可用形态。
	if addr := net.JoinHostPort(got, "10922"); addr != "[2001:db8::1234]:10922" {
		t.Fatalf("拼出的回连地址不对: %s", addr)
	}
}

// 链路本地 IPv6 必须明确拒绝：回连需要把 zone 一路带到 dial，跨平台不可靠，
// 宁可报错让用户手填，也不要连到错的接口上。
func TestProbeSourceRejectsLinkLocalIPv6(t *testing.T) {
	for _, raw := range []string{
		"[fe80::1%en0]:53124",
		"[fe80::abcd]:53124",
	} {
		got, err := ProbeSource(fakeAddr(raw))
		if err == nil {
			t.Fatalf("%s 应被拒绝，实际返回 %q", raw, got)
		}
		if !strings.Contains(err.Error(), "手填") {
			t.Fatalf("拒绝时应告诉用户怎么办，实际 %v", err)
		}
	}
}

func TestProbeSourceHandlesMalformedAndNilAddr(t *testing.T) {
	if _, err := ProbeSource(nil); err == nil {
		t.Fatal("nil 地址应报错")
	}
	for _, raw := range []string{"", "not-an-addr", "garbage:port"} {
		if got, err := ProbeSource(fakeAddr(raw)); err == nil {
			t.Fatalf("%q 应报错，实际返回 %q", raw, got)
		}
	}
}

// 某些 net.Addr（例如 net.Pipe 的实现）不带端口，也要能退回按纯地址解析。
func TestProbeSourceAcceptsBareAddressWithoutPort(t *testing.T) {
	got, err := ProbeSource(fakeAddr("192.168.1.9"))
	if err != nil {
		t.Fatalf("裸地址应能解析: %v", err)
	}
	if got != "192.168.1.9" {
		t.Fatalf("解析结果 %q", got)
	}
}

// 真实 socket 端到端确认一次：本机建连后从服务端看到的源地址必须能归一成可用 IP。
func TestProbeSourceOnRealLoopbackConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer listener.Close()

	done := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- ""
			return
		}
		defer conn.Close()
		ip, err := ProbeSource(conn.RemoteAddr())
		if err != nil {
			done <- "err:" + err.Error()
			return
		}
		done <- ip
	}()

	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("拨号失败: %v", err)
	}
	defer client.Close()

	got := <-done
	if got != "127.0.0.1" {
		t.Fatalf("回环连接的源地址应归一成 127.0.0.1，实际 %q", got)
	}
}
