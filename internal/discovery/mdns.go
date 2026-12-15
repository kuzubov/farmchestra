// Package discovery finds printers on the local network and advertises the server.
package discovery

import (
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

const (
	mdnsPort = 5353
	mdnsTTL  = 120
)

var mdnsGroup = net.IPv4(224, 0, 0, 251)

// Advertise answers multicast DNS queries for <hostname>.local with this
// machine's IPv4 addresses, so phones and laptops on the LAN can open
// http://<hostname>.local:<port>. The port is only used in the service record.
// Call the returned func to stop.
func Advertise(hostname string, port int) (func(), []net.IP, error) {
	ips := localIPv4()
	if len(ips) == 0 {
		return nil, nil, fmt.Errorf("no usable IPv4 address found")
	}
	// Shared port: Windows and other programs (browsers) listen on 5353 too.
	pc, err := ListenUDPShared(mdnsPort)
	if err != nil {
		return nil, nil, err
	}
	p := ipv4.NewPacketConn(pc)
	joined := 0
	ifaces, _ := net.Interfaces()
	for i := range ifaces {
		ifc := &ifaces[i]
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagMulticast == 0 || ifc.Flags&net.FlagLoopback != 0 || len(ipv4Of(ifc)) == 0 {
			continue
		}
		if err := p.JoinGroup(ifc, &net.UDPAddr{IP: mdnsGroup}); err == nil {
			joined++
		}
	}
	if joined == 0 {
		pc.Close()
		return nil, nil, fmt.Errorf("could not join the mDNS multicast group on any interface")
	}
	_ = p.SetMulticastTTL(255)
	_ = p.SetMulticastLoopback(true)

	r := &responder{pc: pc, host: dns.Fqdn(strings.ToLower(hostname) + ".local"), port: port, ips: ips}
	go r.serve()
	// Announce right away so caches that saw an old address update.
	go func() {
		for i := 0; i < 2; i++ {
			r.send(r.answer(nil), &net.UDPAddr{IP: mdnsGroup, Port: mdnsPort})
			time.Sleep(time.Second)
		}
	}()
	return func() { pc.Close() }, ips, nil
}

type responder struct {
	pc   net.PacketConn
	host string // fqdn, lower case, e.g. "farmchestra.local."
	port int
	ips  []net.IP
}

func (r *responder) serve() {
	buf := make([]byte, 9000)
	for {
		n, from, err := r.pc.ReadFrom(buf)
		if err != nil {
			return // closed
		}
		var q dns.Msg
		if q.Unpack(buf[:n]) != nil || q.Response || len(q.Question) == 0 {
			continue
		}
		unicast := false
		asked := false
		for _, qs := range q.Question {
			if !strings.EqualFold(qs.Name, r.host) || (qs.Qtype != dns.TypeA && qs.Qtype != dns.TypeANY) {
				continue
			}
			asked = true
			if qs.Qclass&0x8000 != 0 { // QU bit: the asker wants a unicast reply
				unicast = true
			}
		}
		if !asked {
			continue
		}
		ua, _ := from.(*net.UDPAddr)
		legacy := ua != nil && ua.Port != mdnsPort // simple resolver, not a full mDNS stack
		if legacy || unicast {
			r.send(r.answer(&q), from)
		}
		if !legacy {
			r.send(r.answer(nil), &net.UDPAddr{IP: mdnsGroup, Port: mdnsPort})
		}
	}
}

// answer builds the response; q is set for a unicast reply to a legacy resolver
// (it needs the query id and the question echoed).
func (r *responder) answer(q *dns.Msg) []byte {
	m := new(dns.Msg)
	m.Response = true
	m.Authoritative = true
	class := uint16(dns.ClassINET) | 0x8000 // cache-flush: these are all our addresses
	if q != nil {
		m.Id = q.Id
		m.Question = q.Question
		class = dns.ClassINET
	}
	for _, ip := range r.ips {
		m.Answer = append(m.Answer, &dns.A{
			Hdr: dns.RR_Header{Name: r.host, Rrtype: dns.TypeA, Class: class, Ttl: mdnsTTL},
			A:   ip,
		})
	}
	b, err := m.Pack()
	if err != nil {
		return nil
	}
	return b
}

func (r *responder) send(b []byte, to net.Addr) {
	if b != nil {
		_, _ = r.pc.WriteTo(b, to)
	}
}

func localIPv4() []net.IP {
	var out []net.IP
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for i := range ifaces {
		ifc := &ifaces[i]
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		out = append(out, ipv4Of(ifc)...)
	}
	return out
}

func ipv4Of(ifc *net.Interface) []net.IP {
	var out []net.IP
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
				out = append(out, ip4)
			}
		}
	}
	return out
}
