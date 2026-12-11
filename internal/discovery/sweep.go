package discovery

import (
	"context"
	"encoding/binary"
	"net"
	"strconv"
	"sync"
	"time"
)

// Sweep tries a TCP connection to port on every address of the local IPv4 subnets
// and returns the hosts that accepted. Subnets larger than /22 are limited to the
// /24 around our own address. As a side effect the OS neighbour cache (ARP) gets
// filled, which makes IPForMAC useful right after a sweep.
func Sweep(ctx context.Context, port int, timeout time.Duration) []string {
	var targets []string
	seen := map[string]bool{}
	for _, n := range localNets() {
		for _, ip := range hostsOf(n) {
			if s := ip.String(); !seen[s] {
				seen[s] = true
				targets = append(targets, s)
			}
		}
	}

	var (
		mu  sync.Mutex
		out []string
		wg  sync.WaitGroup
		sem = make(chan struct{}, 128)
	)
	d := net.Dialer{Timeout: timeout}
	for _, ip := range targets {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
			if err != nil {
				return
			}
			c.Close()
			mu.Lock()
			out = append(out, ip)
			mu.Unlock()
		}(ip)
	}
	wg.Wait()
	return out
}

func localNets() []*net.IPNet {
	var out []*net.IPNet
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil || ipn.IP.IsLinkLocalUnicast() {
				continue
			}
			ones, _ := ipn.Mask.Size()
			if ones < 22 {
				ipn = &net.IPNet{IP: ipn.IP.To4(), Mask: net.CIDRMask(24, 32)}
			}
			out = append(out, &net.IPNet{IP: ipn.IP.To4().Mask(ipn.Mask), Mask: ipn.Mask})
		}
	}
	return out
}

func hostsOf(n *net.IPNet) []net.IP {
	ones, bits := n.Mask.Size()
	size := uint32(1) << uint(bits-ones)
	base := binary.BigEndian.Uint32(n.IP.To4())
	var out []net.IP
	for i := uint32(1); i+1 < size; i++ { // skip network and broadcast addresses
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, base+i)
		out = append(out, ip)
	}
	return out
}
