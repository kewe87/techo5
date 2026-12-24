//go:build linux

package rescue

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/sys/unix"
)

// On a network the device joined, nobody knows its address. So the page has names there as well, answered for by
// multicast DNS (RFC 6762) as far as one address record needs it: this system's name with the end of the
// device's Wi-Fi address, the same as its own network's, and "rescue-mode" for as long as no other device on the
// network has that. The router is told the first one too (the DHCP client's host name).

// sharedName is the name every rescue system would like to have.
const sharedName = "rescue-mode"

const (
	mdnsPort   = 5353
	mdnsTTL    = 120
	mdnsFlush  = 1 << 15 // in a record's class: this is all there is of the name
	typeNSEC   = 47
	probePause = 250 * time.Millisecond
)

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: mdnsPort}

// plain spells the letters out that a host name cannot have, where there is a usual way to.
var plain = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// hostName is the name of the device's own network as a host name: small letters, digits and hyphens.
func hostName(name, mac string) string {
	keep := func(s string) string {
		s = strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-', r >= '0' && r <= '9', r >= 'a' && r <= 'z':
				return r
			}
			return -1
		}, plain.Replace(strings.ToLower(s)))
		return strings.Trim(s, "-")
	}
	head := keep(name)
	if head == "" {
		head = sharedName
	}
	return head + keepEnd(mac)
}

// keepEnd is the end of a Wi-Fi address as a name carries it, with its hyphen, or nothing.
func keepEnd(mac string) string {
	digits := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(mac), ":", ""))
	if len(digits) < 4 {
		return ""
	}
	return "-" + digits[len(digits)-4:]
}

// responder answers for names with one address.
type responder struct {
	ip   [4]byte
	tell func(names []string) // the names it answers for have changed; without .local

	mu     sync.Mutex
	names  []string
	trying string // a name it would like to have, while it asks around
	taken  bool   // somebody has it
}

// record is a name as a record has it.
func record(name string) dnsmessage.Name {
	n, _ := dnsmessage.NewName(name + ".local.")
	return n
}

func (r *responder) mine() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.names)
}

// heed looks at what other devices say of the names, and gives the shared one up when another has it. Of two
// that took it at the same time the one with the lower address does.
func (r *responder) heed(packet []byte) {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil || !h.Response || p.SkipAllQuestions() != nil {
		return
	}
	for range 64 {
		a, err := p.AnswerHeader()
		if err != nil {
			return
		}
		if a.Type != dnsmessage.TypeA || !strings.EqualFold(a.Name.String(), sharedName+".local.") {
			if p.SkipAnswer() != nil {
				return
			}
			continue
		}
		theirs, err := p.AResource()
		if err != nil {
			return
		}
		if theirs.A == r.ip {
			continue
		}
		r.mu.Lock()
		r.taken = r.taken || r.trying == sharedName
		i := slices.Index(r.names, sharedName)
		lost := i > 0 && bytes.Compare(r.ip[:], theirs.A[:]) < 0
		if lost {
			r.names = slices.Delete(slices.Clone(r.names), i, i+1)
		}
		r.mu.Unlock()
		if lost {
			r.tell(r.mine())
		}
	}
}

// answer is the answer to a question, or nil when there is none in it for this device. alone is a question from
// a program that asks once and waits for an answer of its own, rather than from another responder: its id and
// its question come back with the answer.
func (r *responder) answer(packet []byte, alone bool) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil || h.Response || h.OpCode != 0 {
		return nil
	}
	var asked []dnsmessage.Question
	names := r.mine()
	for range 64 {
		q, err := p.Question()
		if err != nil {
			break
		}
		if class := q.Class &^ mdnsFlush; class != dnsmessage.ClassINET && class != dnsmessage.ClassANY {
			continue
		}
		for _, n := range names {
			if strings.EqualFold(q.Name.String(), n+".local.") {
				q.Name = record(n)
				asked = append(asked, q)
			}
		}
	}
	if len(asked) == 0 {
		return nil
	}
	if alone {
		return r.build(h.ID, asked[:1], true)
	}
	return r.build(0, asked, false)
}

// announcement says all names unasked.
func (r *responder) announcement() []byte {
	var all []dnsmessage.Question
	for _, n := range r.mine() {
		all = append(all, dnsmessage.Question{Name: record(n), Type: dnsmessage.TypeA})
	}
	return r.build(0, all, false)
}

// build answers questions about names of this device: with the address, and with the word that there is nothing
// else, or a phone waits for an IPv6 address before it opens the page.
func (r *responder) build(id uint16, asked []dnsmessage.Question, alone bool) []byte {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id, Response: true, Authoritative: true})
	head := dnsmessage.ResourceHeader{Class: dnsmessage.ClassINET | mdnsFlush, TTL: mdnsTTL}
	if alone {
		head.Class, head.TTL = dnsmessage.ClassINET, 10
		_ = b.StartQuestions()
		_ = b.Question(asked[0])
	}
	_ = b.StartAnswers()
	for _, q := range asked {
		head.Name = q.Name
		if q.Type == dnsmessage.TypeA || q.Type == dnsmessage.TypeALL {
			_ = b.AResource(head, dnsmessage.AResource{A: r.ip})
			continue
		}
		var only []byte
		for label := range strings.SplitSeq(strings.TrimSuffix(q.Name.String(), "."), ".") {
			only = append(append(only, byte(len(label))), label...)
		}
		only = append(only, 0, 0, 1, 0x40) // the name's end; of the types up to 7 there is number 1, an address
		_ = b.UnknownResource(head, dnsmessage.UnknownResource{Type: typeNSEC, Data: only})
	}
	out, err := b.Finish()
	if err != nil {
		return nil
	}
	return out
}

// serve answers on c until it is closed, and asks for the shared name.
func (r *responder) serve(ctx context.Context, c net.PacketConn, group net.Addr) error {
	fail := make(chan error, 1)
	go func() {
		fail <- answer(c, func(q []byte, from net.Addr) ([]byte, net.Addr) {
			r.heed(q)
			u, ok := from.(*net.UDPAddr)
			alone := ok && u.Port != group.(*net.UDPAddr).Port
			if alone {
				return r.answer(q, true), from
			}
			return r.answer(q, false), group
		})
	}()
	say := func(b []byte) { _, _ = c.WriteTo(b, group) }
	r.tell(r.mine())
	say(r.announcement())

	if !slices.Contains(r.mine(), sharedName) {
		r.mu.Lock()
		r.trying = sharedName
		r.mu.Unlock()
		b := dnsmessage.NewBuilder(nil, dnsmessage.Header{})
		_ = b.StartQuestions()
		_ = b.Question(dnsmessage.Question{Name: record(sharedName), Type: dnsmessage.TypeALL, Class: dnsmessage.ClassINET})
		ask, _ := b.Finish()
		for range 3 {
			say(ask)
			sleep(ctx, probePause)
		}
		r.mu.Lock()
		if r.trying = ""; !r.taken {
			r.names = append(slices.Clone(r.names), sharedName)
		}
		r.mu.Unlock()
		r.tell(r.mine())
	}
	for range 2 { // the first may be lost
		say(r.announcement())
		sleep(ctx, 4*probePause)
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-fail:
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
}

// announce answers for name, and for the shared one, on the station's network until ctx ends.
func announce(ctx context.Context, address, name string, tell func([]string)) error {
	ip := net.ParseIP(address).To4()
	if ip == nil {
		return errors.New("rescue: no address to answer with")
	}
	on, err := net.InterfaceByName(station)
	if err != nil {
		return err
	}
	c, err := net.ListenMulticastUDP("udp4", on, mdnsGroup)
	if err != nil {
		return err
	}
	defer c.Close()
	if raw, err := c.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) { _ = unix.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 255) })
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	r := &responder{ip: [4]byte(ip), names: []string{name}, tell: tell}
	return r.serve(ctx, c, mdnsGroup)
}

// hostName is this device's own name on a network.
func (c *Connection) hostName() string { return hostName(c.Name, c.mac()) }

// mac is the Wi-Fi address, "" when the kernel does not say.
func (c *Connection) mac() string { return firstLine(filepath.Join(c.Guard.p.Net, station, "address")) }

// named keeps the device's names answered for while it is on a network with this address.
func (c *Connection) named(ctx context.Context, address string) {
	tell := func(names []string) {
		c.update(func(s *NetStatus) {
			if s.State == NetHome && ctx.Err() == nil {
				s.Names = names
			}
		})
	}
	for ctx.Err() == nil {
		if err := c.Announce(ctx, address, c.hostName(), tell); err != nil {
			slog.Warn("wifi: the page has no name on this network", "err", err)
			tell(nil)
		}
		sleep(ctx, 30*c.Poll)
	}
}
