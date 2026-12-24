//go:build linux

package rescue

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

// DHCP and DNS for the phones on the device's own network, as little of each as it takes to reach one page: an
// address for each phone, and the device's own address for every name asked, which is how a phone finds the page
// by itself. Built in, so that the rescue image needs no server for it.

// leaseSeconds is how long an address is good for.
const leaseSeconds = 600

// The addresses handed out are .10 to .60 of the device's network.
const firstHost, lastHost = 10, 60

// leases remembers which phone has which address.
type leases struct {
	byMAC map[string]byte
	next  byte
}

func (l *leases) of(mac string) byte {
	if h, ok := l.byMAC[mac]; ok {
		return h
	}
	if l.byMAC == nil {
		l.byMAC, l.next = map[string]byte{}, firstHost
	}
	h := l.next
	for m, o := range l.byMAC { // the round is over: the phone that had this one asks again
		if o == h {
			delete(l.byMAC, m)
		}
	}
	if l.next++; l.next > lastHost {
		l.next = firstHost
	}
	l.byMAC[mac] = h
	return h
}

// DHCP's message types and options, as far as they matter here (RFC 2132).
const (
	dhcpDiscover = 1
	dhcpOffer    = 2
	dhcpRequest  = 3
	dhcpAck      = 5
	dhcpNak      = 6

	optMask, optRouter, optDNS, optAsked, optLease, optType, optServer, optEnd = 1, 3, 6, 50, 51, 53, 54, 255
)

// dhcpAnswer is the answer to a phone's DHCP message, or nil for one that gets none.
func (l *leases) dhcpAnswer(q []byte) []byte {
	const fixed = 240 // the header and the magic number
	if len(q) < fixed || q[0] != 1 || q[1] != 1 || q[2] != 6 || binary.BigEndian.Uint32(q[236:]) != 0x63825363 {
		return nil
	}
	var kind byte
	var asked, server []byte
	for o := q[fixed:]; len(o) >= 2 && o[0] != optEnd; {
		if o[0] == 0 {
			o = o[1:]
			continue
		}
		n := int(o[1])
		if len(o) < 2+n {
			return nil
		}
		v := o[2 : 2+n]
		switch {
		case o[0] == optType && n == 1:
			kind = v[0]
		case o[0] == optAsked && n == 4:
			asked = v
		case o[0] == optServer && n == 4:
			server = v
		}
		o = o[2+n:]
	}
	self := net.ParseIP(apAddress).To4()
	if server != nil && string(server) != string(self) {
		return nil // it took another server's offer
	}
	reply := byte(dhcpOffer)
	mac := string(q[28:34])
	addr := append([]byte(nil), self...)
	switch kind {
	case dhcpDiscover:
		addr[3] = l.of(mac)
	case dhcpRequest:
		reply = dhcpAck
		if asked == nil {
			asked = q[12:16] // renewing: the address it has
		}
		addr[3] = l.of(mac)
		if string(asked) != string(addr) {
			reply = dhcpNak // an address of another network, or of an earlier start: it asks anew
		}
	default:
		return nil
	}

	a := make([]byte, fixed, 300)
	a[0], a[1], a[2] = 2, 1, 6
	copy(a[4:8], q[4:8])     // which exchange
	copy(a[10:12], q[10:12]) // flags
	copy(a[28:44], q[28:44]) // whose
	copy(a[236:], q[236:240])
	if reply != dhcpNak {
		copy(a[16:20], addr)
		copy(a[20:24], self)
	}
	opt := func(code byte, v ...byte) { a = append(append(a, code, byte(len(v))), v...) }
	opt(optType, reply)
	opt(optServer, self...)
	if reply != dhcpNak {
		opt(optLease, binary.BigEndian.AppendUint32(nil, leaseSeconds)...)
		opt(optMask, 255, 255, 255, 0)
		opt(optRouter, self...)
		opt(optDNS, self...)
	}
	a = append(a, optEnd)
	for len(a) < 300 { // some clients drop a shorter one
		a = append(a, 0)
	}
	return a
}

// dnsAnswer answers a question for any name with the device's own address, or nil for what is no question.
func dnsAnswer(q []byte) []byte {
	const header = 12
	if len(q) < header || q[2]&0x80 != 0 || q[2]>>3&0xF != 0 || binary.BigEndian.Uint16(q[4:]) != 1 {
		return nil
	}
	end := header
	for {
		if end >= len(q) || q[end] > 63 {
			return nil
		}
		if q[end] == 0 {
			end++
			break
		}
		end += 1 + int(q[end])
	}
	if end+4 > len(q) {
		return nil
	}
	kind, class := binary.BigEndian.Uint16(q[end:]), binary.BigEndian.Uint16(q[end+2:])
	end += 4
	a := append([]byte(nil), q[:end]...)
	a[2] = 0x84 | q[2]&1 // an answer, from who should know
	a[3] = 0
	for i := 6; i < header; i++ {
		a[i] = 0
	}
	if kind == 1 && class == 1 {
		a[7] = 1
		a = append(a, 0xC0, header, 0, 1, 0, 1, 0, 0, 0, 10, 0, 4)
		a = append(a, net.ParseIP(apAddress).To4()...)
	}
	return a
}

// serveClients answers both on the access point's interface until ctx ends.
func serveClients(ctx context.Context) error {
	listen := func(addr string) (net.PacketConn, error) {
		lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
			var err error
			if cerr := c.Control(func(fd uintptr) {
				err = errors.Join(unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1),
					unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1),
					unix.BindToDevice(int(fd), ap))
			}); cerr != nil {
				return cerr
			}
			return err
		}}
		return lc.ListenPacket(ctx, "udp4", addr)
	}
	dhcp, err := listen(":67")
	if err != nil {
		return err
	}
	defer dhcp.Close()
	dns, err := listen(apAddress + ":53")
	if err != nil {
		return err
	}
	defer dns.Close()
	stop := context.AfterFunc(ctx, func() { dhcp.Close(); dns.Close() })
	defer stop()

	var l leases
	fail := make(chan error, 2)
	go func() {
		// To everyone: the phone has no address yet that an answer could be sent to.
		all := &net.UDPAddr{IP: net.IPv4bcast, Port: 68}
		fail <- answer(dhcp, func(q []byte, _ net.Addr) ([]byte, net.Addr) { return l.dhcpAnswer(q), all })
	}()
	go func() {
		fail <- answer(dns, func(q []byte, from net.Addr) ([]byte, net.Addr) { return dnsAnswer(q), from })
	}()
	return <-fail
}

// answer answers each packet that comes in on c until it is closed. One answer that cannot be sent, to a phone
// just gone, ends nothing.
func answer(c net.PacketConn, f func(q []byte, from net.Addr) ([]byte, net.Addr)) error {
	buf := make([]byte, 1500)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			return err
		}
		if a, to := f(buf[:n], from); a != nil {
			_, _ = c.WriteTo(a, to)
		}
	}
}
