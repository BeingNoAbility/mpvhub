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
}

var virtualIfacePrefixes = []string{
	"lo", "docker", "br-", "veth", "virbr", "vmnet", "vboxnet",
	"tailscale", "utun", "tun", "tap", "wg", "zt", "wsl", "vethernet",
	"cni", "flannel", "kube", "podman", "ham", "npcap",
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

// DefaultEgressIPv4 returns the local IPv4 selected by the OS routing table without sending packets.
func DefaultEgressIPv4() string {
	conn, err := net.Dial("udp4", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		if ip4 := addr.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
			return ip4.String()
		}
	}
	return ""
}

// DetectLANIPs enumerates usable LAN IPv4 addresses sorted with the default egress interface first,
// filtering loopback, link-local, and virtual container/tunnel interfaces.
func DetectLANIPs() []LANInterface {
	defaultIP := DefaultEgressIPv4()
	ifaces, err := net.Interfaces()
	if err != nil {
		if defaultIP != "" {
			return []LANInterface{{Name: "default", IP: defaultIP, Default: true}}
		}
		return nil
	}

	seen := make(map[string]bool)
	var out []LANInterface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		isVirt := isVirtualIfaceName(iface.Name) || iface.Flags&net.FlagPointToPoint != 0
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
			isDef := ipStr == defaultIP
			if !isDef && (isVirt || isLinkLocalOrCGNAT(ip4)) {
				continue
			}
			if seen[ipStr] {
				continue
			}
			seen[ipStr] = true
			out = append(out, LANInterface{
				Name:    iface.Name,
				IP:      ipStr,
				Default: isDef,
			})
		}
	}
	if defaultIP != "" && !seen[defaultIP] {
		out = append(out, LANInterface{Name: "default", IP: defaultIP, Default: true})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Default != out[j].Default {
			return out[i].Default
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
	return out
}
