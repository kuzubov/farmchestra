package discovery

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	reIPv4 = regexp.MustCompile(`\b(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})\b`)
	reMAC  = regexp.MustCompile(`\b([0-9a-fA-F]{1,2}[:-][0-9a-fA-F]{1,2}[:-][0-9a-fA-F]{1,2}[:-][0-9a-fA-F]{1,2}[:-][0-9a-fA-F]{1,2}[:-][0-9a-fA-F]{1,2})\b`)
)

// ARPTable returns the OS neighbour cache as ip -> mac (lowercase, colon separated).
// Only hosts the machine talked to recently are present.
func ARPTable(ctx context.Context) map[string]string {
	var text string
	if runtime.GOOS == "linux" {
		b, err := os.ReadFile("/proc/net/arp")
		if err != nil {
			return nil
		}
		text = string(b)
	} else {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		args := []string{"-a"}
		if runtime.GOOS != "windows" {
			args = []string{"-an"}
		}
		b, err := exec.CommandContext(ctx, "arp", args...).Output()
		if err != nil {
			return nil
		}
		text = string(b)
	}
	return parseARP(text)
}

func parseARP(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		ip := reIPv4.FindString(line)
		mac := reMAC.FindString(line)
		if ip == "" || mac == "" {
			continue
		}
		mac = NormalizeMAC(mac)
		if mac == "00:00:00:00:00:00" || mac == "ff:ff:ff:ff:ff:ff" {
			continue
		}
		out[ip] = mac
	}
	return out
}

// NormalizeMAC returns a lowercase colon-separated MAC with two digits per octet.
func NormalizeMAC(s string) string {
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ':' || r == '-' })
	for i, p := range parts {
		if len(p) == 1 {
			parts[i] = "0" + p
		}
	}
	return strings.Join(parts, ":")
}

// MACForIP looks the address up in the neighbour cache.
func MACForIP(ctx context.Context, ip string) string {
	return ARPTable(ctx)[ip]
}

// IPForMAC finds the current address of a MAC in the neighbour cache.
func IPForMAC(ctx context.Context, mac string) string {
	mac = NormalizeMAC(mac)
	for ip, m := range ARPTable(ctx) {
		if m == mac {
			return ip
		}
	}
	return ""
}
