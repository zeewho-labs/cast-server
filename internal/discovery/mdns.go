// Package discovery 用纯 Go 的 hashicorp/mdns 做 _EasyConn._tcp 广告与浏览，
// 不依赖任何平台原生 Bonjour/DNS-SD 库，因此 macOS 与 Windows 行为一致。
package discovery

import (
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"

	"zeeho-cast-server/internal/protocol"
	"zeeho-cast-server/internal/session"
)

// Advertiser 在局域网里广告车机的 EasyConn 服务。
type Advertiser struct {
	mu     sync.Mutex
	server *mdns.Server
}

// NewAdvertiser 创建广告器。
func NewAdvertiser() *Advertiser { return &Advertiser{} }

// Advertise 启动或替换当前广告。instance 必须是 "EasyConn"（允许 "EasyConn (N)"），
// 否则 Android/iOS 客户端的服务名过滤会直接跳过（MDNSServiceCompatibility）。
func (a *Advertiser) Advertise(instance, hostname string, port int, txt []string) error {
	a.Stop()
	if instance == "" {
		instance = protocol.ServiceInstance
	}
	if hostname == "" {
		host, err := os.Hostname()
		if err != nil || host == "" {
			host = "zeeho-cast-server"
		}
		hostname = host
	}
	if !strings.HasSuffix(hostname, ".") {
		hostname += "."
	}
	ips := localIPv4()
	service, err := mdns.NewMDNSService(instance, protocol.ServiceType, "local.", hostname, port, ips, txt)
	if err != nil {
		return fmt.Errorf("discovery: 构造 mDNS 服务失败: %w", err)
	}
	server, err := mdns.NewServer(&mdns.Config{Zone: service})
	if err != nil {
		return fmt.Errorf("discovery: 启动 mDNS 响应器失败（端口 5353 可能被占用）: %w", err)
	}
	a.mu.Lock()
	a.server = server
	a.mu.Unlock()
	return nil
}

// Stop 关闭广告。
func (a *Advertiser) Stop() {
	a.mu.Lock()
	server := a.server
	a.server = nil
	a.mu.Unlock()
	if server != nil {
		_ = server.Shutdown()
	}
}

// Browse 浏览局域网里的 _EasyConn._tcp 服务。
func Browse(ctx context.Context, timeout time.Duration) ([]session.MDNSRecord, error) {
	entries := make(chan *mdns.ServiceEntry, 16)
	var (
		mu      sync.Mutex
		records []session.MDNSRecord
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for entry := range entries {
			record := session.MDNSRecord{
				Instance: entry.Name,
				Host:     entry.Host,
				Port:     entry.Port,
				TXT:      entry.InfoFields,
				SeenAt:   time.Now().UnixMilli(),
			}
			if entry.AddrV4 != nil {
				record.Addrs = append(record.Addrs, entry.AddrV4.String())
			}
			if entry.AddrV6 != nil {
				record.Addrs = append(record.Addrs, entry.AddrV6.String())
			}
			mu.Lock()
			records = append(records, record)
			mu.Unlock()
		}
	}()

	params := mdns.DefaultParams(protocol.ServiceType)
	params.Domain = "local"
	params.Timeout = timeout
	params.Entries = entries
	params.DisableIPv6 = true
	params.WantUnicastResponse = true
	err := mdns.Query(params)
	close(entries)
	<-done

	select {
	case <-ctx.Done():
		return records, ctx.Err()
	default:
	}
	if err != nil {
		return records, fmt.Errorf("discovery: mDNS 浏览失败: %w", err)
	}
	return records, nil
}

// localIPv4 枚举本机可用的 IPv4 地址；Windows 上多网卡（含 Hyper-V 虚拟网卡）
// 很常见，这里全都注册进 A 记录，让手机侧至少能命中一条可达地址。
func localIPv4() []net.IP {
	var out []net.IP
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := ipNet.IP.To4(); ip != nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

// Interfaces 列出本机网卡，供 UI 提示用户该填哪个地址。
func Interfaces() []session.NetInterface {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]session.NetInterface, 0, len(interfaces))
	for _, iface := range interfaces {
		info := session.NetInterface{Name: iface.Name, Up: iface.Flags&net.FlagUp != 0}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				if ip := ipNet.IP.To4(); ip != nil {
					info.Addrs = append(info.Addrs, ip.String())
				}
			}
		}
		if len(info.Addrs) > 0 {
			out = append(out, info)
		}
	}
	return out
}
