package websec

import (
	"net"
	"sort"
	"strings"
)

// LANInterface describes a candidate LAN IPv4 address for Companion QR pairing.
type LANInterface struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Default bool   `json:"default"`
	Virtual bool   `json:"virtual,omitempty"`
}

var virtualIfacePrefixes = []string{
	"lo", "docker", "br-", "veth", "virbr", "vmnet", "vboxnet",
	"tailscale", "utun", "tun", "tap", "wg", "zt", "wsl", "vethernet",
	"cni", "flannel", "kube", "podman", "ham", "npcap",
	"clash", "mihomo", "sing-box", "singbox", "wintun", "wireguard",
	"zerotier", "openvpn", "mullvad", "cloudflare", "warp", "feth", "ppp",
}

func isVirtualIfaceName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	for _, p := range virtualIfacePrefixes {
		if strings.HasPrefix(low, p) || strings.Contains(low, "virtual") || strings.Contains(low, "hyper-v") {
			return true
		}
	}
	return false
}

func isPrivateRFC1918(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	switch {
	case ip4[0] == 10:
		return true
	case ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31:
		return true
	case ip4[0] == 192 && ip4[1] == 168:
		return true
	default:
		return false
	}
}

func isLinkLocalOrCGNAT(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return true
	}
	if ip4[0] == 169 && ip4[1] == 254 {
		return true
	}
	if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	return false
}

// isBenchmarkOrFakeIP detects RFC 2544 benchmark range 198.18.0.0/15, widely used
// by Clash / mihomo / sing-box TUN fake-IP adapters.
func isBenchmarkOrFakeIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19)
}

func isVirtualAddress(ip net.IP) bool {
	return isLinkLocalOrCGNAT(ip) || isBenchmarkOrFakeIP(ip)
}

// DefaultEgressIPv4 returns the local IPv4 selected by the OS routing table without sending packets.
func DefaultEgressIPv4() string {
	conn, err := net.Dial("udp4", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer func() { _ = conn.Close() }()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		if ip4 := addr.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
			return ip4.String()
		}
	}
	return ""
}

// RankLANInterfaces classifies virtual/TUN/CGNAT/198.18.0.0/15 interfaces, sorts real LAN
// interfaces ahead of virtual ones, and ensures virtual interfaces NEVER win Default=true.
func RankLANInterfaces(candidates []LANInterface, defaultEgressIP string) []LANInterface {
	if len(candidates) == 0 {
		return nil
	}
	defIP := strings.TrimSpace(defaultEgressIP)
	seen := make(map[string]bool, len(candidates))
	out := make([]LANInterface, 0, len(candidates))
	for _, c := range candidates {
		ipStr := strings.TrimSpace(c.IP)
		ip4 := net.ParseIP(ipStr).To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
			continue
		}
		ipStr = ip4.String()
		if seen[ipStr] {
			continue
		}
		seen[ipStr] = true
		virt := c.Virtual || isVirtualIfaceName(c.Name) || isVirtualAddress(ip4)
		out = append(out, LANInterface{
			Name:    c.Name,
			IP:      ipStr,
			Default: false,
			Virtual: virt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		// Real physical/LAN interfaces ALWAYS rank ahead of virtual/TUN/CGNAT/benchmark interfaces.
		if out[i].Virtual != out[j].Virtual {
			return !out[i].Virtual
		}
		ei := defIP != "" && out[i].IP == defIP
		ej := defIP != "" && out[j].IP == defIP
		if ei != ej {
			return ei
		}
		pi := isPrivateRFC1918(net.ParseIP(out[i].IP))
		pj := isPrivateRFC1918(net.ParseIP(out[j].IP))
		if pi != pj {
			return pi
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].IP < out[j].IP
	})
	if len(out) > 0 && !out[0].Virtual {
		out[0].Default = true
	}
	return out
}

// DetectLANIPs enumerates usable LAN IPv4 addresses sorted with real RFC1918/egress LAN
// interfaces first and virtual/TUN/CGNAT/198.18.0.0/15 interfaces never winning Default=true.
func DetectLANIPs() []LANInterface {
	defaultIP := DefaultEgressIPv4()
	ifaces, err := net.Interfaces()
	if err != nil {
		if defaultIP != "" {
			return RankLANInterfaces([]LANInterface{{Name: "default", IP: defaultIP}}, defaultIP)
		}
		return nil
	}

	seen := make(map[string]bool)
	var out []LANInterface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		ifaceVirt := isVirtualIfaceName(iface.Name) || iface.Flags&net.FlagPointToPoint != 0
		addrs, aerr := iface.Addrs()
		if aerr != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsUnspecified() {
				continue
			}
			ipStr := ip4.String()
			isVirt := ifaceVirt || isVirtualAddress(ip4)
			isEgress := ipStr == defaultIP
			if !isEgress && isVirt {
				continue
			}
			if seen[ipStr] {
				continue
			}
			seen[ipStr] = true
			out = append(out, LANInterface{
				Name:    iface.Name,
				IP:      ipStr,
				Virtual: isVirt,
			})
		}
	}
	if defaultIP != "" && !seen[defaultIP] {
		out = append(out, LANInterface{Name: "default", IP: defaultIP})
	}
	return RankLANInterfaces(out, defaultIP)
}
