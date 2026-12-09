package hu

import (
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"zeeho-cast-server/internal/discovery"
	"zeeho-cast-server/internal/obs"
	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// sourceConn 把一条真连接的「远端地址」换成指定值。
// 真机上那条自己探自己的连接源地址是本机网卡地址，但在测试里 bind 非 loopback
// 地址会弹 macOS 防火墙授权，所以只伪造地址、其余照走真实读写。
type sourceConn struct {
	net.Conn
	remote net.Addr
}

func (c sourceConn) RemoteAddr() net.Addr { return c.remote }

type logSink struct {
	mu      sync.Mutex
	records []obs.Record
}

func (s *logSink) log(record obs.Record) {
	s.mu.Lock()
	s.records = append(s.records, record)
	s.mu.Unlock()
}

func (s *logSink) find(level obs.Level, substr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, record := range s.records {
		if record.Level == level && strings.Contains(record.Msg, substr) {
			return true
		}
	}
	return false
}

func (s *logSink) dump() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, record := range s.records {
		b.WriteString(string(record.Level) + " " + record.Msg + "\n")
	}
	return b.String()
}

// firstLocalIPv4 返回本机某张非 loopback 网卡上的 IPv4，没有就跳过用例。
func firstLocalIPv4(t *testing.T) string {
	t.Helper()
	for _, addr := range discovery.LocalAddrs() {
		if !addr.Loopback && addr.Addr.Is4() {
			return addr.Addr.String()
		}
	}
	t.Skip("本机没有非 loopback IPv4，跳过")
	return ""
}

func newTestSimulator(t *testing.T, sink *logSink) (*Simulator, *[]session.LearnedPhone) {
	t.Helper()
	reporter := obs.New("sys")
	reporter.OnLog = sink.log
	cfg := session.DefaultConfig()
	cfg.Mode = session.ModeHU
	cfg.PhoneHost = ""
	var learned []session.LearnedPhone
	sim := New(cfg, Deps{
		Reporter:     reporter,
		OnLearnPhone: func(entry session.LearnedPhone) { learned = append(learned, entry) },
	})
	return sim, &learned
}

// 探针来自本机自己（VPN 隧道地址、app 级网关探测扫到自家探针口）时：
// ACK 照发（探针语义不变），但绝不能把这个地址当成手机 —— 那会让车机回连自己，
// 真手机永远等不到回连。
func TestProbeFromOwnInterfaceIsAckedButNotLearned(t *testing.T) {
	selfIP := firstLocalIPv4(t)
	sink := &logSink{}
	sim, learned := newTestSimulator(t, sink)

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	ack := make(chan []byte, 1)
	go func() {
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 256)
		n, err := client.Read(buf)
		if err != nil && n == 0 {
			ack <- nil
			return
		}
		ack <- buf[:n]
	}()

	frame, err := protocol.NewPXCJSON(protocol.CmdProbe, 0, protocol.ProbeRequest{
		PhoneType: "iOS", PackageName: "com.zeeho.app",
	})
	if err != nil {
		t.Fatalf("构造探针帧失败: %v", err)
	}
	conn := sourceConn{Conn: server, remote: fakeAddr(net.JoinHostPort(selfIP, "54321"))}
	_, err = sim.replyProbe(conn, frame)

	if !errors.Is(err, errSelfProbe) {
		t.Fatalf("本机地址应被拒绝学习，实际 err=%v", err)
	}
	raw := <-ack
	if len(raw) == 0 {
		t.Fatal("ACK 必须照发：拒绝学习不改变探针语义")
	}
	reply, ok, ferr := framerOnce(raw)
	if ferr != nil || !ok || reply.Command != protocol.CmdProbeReply {
		t.Fatalf("回的应该是 0x70000011 探针 ACK：ok=%v err=%v frame=%+v", ok, ferr, reply)
	}
	if !strings.Contains(string(reply.Payload), "true") {
		t.Fatalf("ACK 里仍应是 status=true，实际 %s", reply.Payload)
	}

	if len(*learned) != 0 {
		t.Fatalf("不该上报学习结果: %+v", *learned)
	}
	if got := sim.PhoneAddr(); got.Effective != "" {
		t.Fatalf("生效地址应仍为空，实际 %q", got.Effective)
	}
	if !sink.find(obs.Warn, "本机网卡") {
		t.Fatalf("要有一条能看懂的告警说明这是自己探到了自己\n%s", sink.dump())
	}
}

// loopback 必须继续被学习：README §8 的同机双进程（-role hu + -role phone）
// 与 cmd/loopback 自测都靠 127.0.0.1 互连。
func TestProbeFromLoopbackIsStillLearned(t *testing.T) {
	sink := &logSink{}
	sim, learned := newTestSimulator(t, sink)

	entry, err := sim.learnFromProbe(
		sourceConn{remote: fakeAddr("127.0.0.1:54321")},
		protocol.ProbeRequest{PhoneType: "Android", PackageName: "com.cfmoto"},
		protocol.TransportAndroid,
	)
	if err != nil {
		t.Fatalf("127.0.0.1 应正常学习: %v", err)
	}
	if entry.IP != "127.0.0.1" {
		t.Fatalf("学到的地址不对: %+v", entry)
	}
	if len(*learned) != 1 {
		t.Fatalf("应上报一次学习结果: %+v", *learned)
	}
	if got := sim.PhoneAddr(); got.Effective != "127.0.0.1" || got.Source != session.AddrLearned {
		t.Fatalf("生效地址应变成学到的 127.0.0.1: %+v", got)
	}
}

// 学习会清掉「这个地址连不上」的记号：手机重新探进来就说明它此刻在线，
// 值得再连一次 —— 这是「连不上手机后回到等探针」不会卡死的前提。
func TestLearningClearsUnreachableMark(t *testing.T) {
	sink := &logSink{}
	sim, _ := newTestSimulator(t, sink)

	sim.markUnreachable("192.168.1.20")
	if !sim.isUnreachable("192.168.1.20") {
		t.Fatal("标记应生效")
	}
	if _, err := sim.learnFromProbe(
		sourceConn{remote: fakeAddr("192.168.1.20:5000")},
		protocol.ProbeRequest{PhoneType: "iOS"},
		protocol.TransportIOS,
	); err != nil {
		t.Fatalf("学习失败: %v", err)
	}
	if sim.isUnreachable("192.168.1.20") {
		t.Fatal("重新探进来后应恢复可用")
	}
	// 同时应该叫醒正在等地址的会话。
	if err := sim.awaitLearn(t.Context()); err != nil {
		t.Fatalf("学习后应有唤醒信号: %v", err)
	}
}

// framerOnce 解一帧 PXC，用来确认回给对面的确实是探针 ACK。
func framerOnce(raw []byte) (protocol.PXCFrame, bool, error) {
	framer := protocol.NewPXCFramer(0)
	framer.Feed(raw)
	return framer.Next()
}
