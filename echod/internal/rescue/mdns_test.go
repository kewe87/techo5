//go:build linux

package rescue

import (
	"context"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestHostName(t *testing.T) {
	for _, c := range []struct{ name, mac, want string }{
		{"Rescue Mode", "02:00:00:00:be:ef", "rescue-mode-beef"},
		{"Rescue Mode", "", "rescue-mode"},
		{"Küche - 2", "02:00:00:00:BE:EF\n", "kueche---2-beef"},
		{"-Attic-", "02:00:00:00:be:ef", "attic-beef"},
		{"電話", "02:00:00:00:be:ef", "rescue-mode-beef"},
	} {
		if got := hostName(c.name, c.mac); got != c.want {
			t.Errorf("%q, %q: %q, want %q", c.name, c.mac, got, c.want)
		}
	}
}

// question is a query for a name, as another device sends it.
func question(t *testing.T, id uint16, name string, kind dnsmessage.Type, class dnsmessage.Class) []byte {
	t.Helper()
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: id})
	_ = b.StartQuestions()
	if err := b.Question(dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: kind, Class: class}); err != nil {
		t.Fatal(err)
	}
	out, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func parse(t *testing.T, b []byte) dnsmessage.Message {
	t.Helper()
	var m dnsmessage.Message
	if err := m.Unpack(b); err != nil {
		t.Fatalf("the answer does not parse: %v", err)
	}
	return m
}

func TestResponderAnswers(t *testing.T) {
	r := &responder{ip: [4]byte{192, 0, 2, 7}, names: []string{"rescue-mode-beef", sharedName}, tell: func([]string) {}}
	m := parse(t, r.answer(question(t, 77, "Rescue-Mode-BEEF.local.", dnsmessage.TypeA, dnsmessage.ClassINET), false))
	if !m.Response || !m.Authoritative || m.ID != 0 || len(m.Questions) != 0 || len(m.Answers) != 1 {
		t.Fatalf("%+v", m)
	}
	a := m.Answers[0]
	if a.Body.(*dnsmessage.AResource).A != r.ip || a.Header.TTL != mdnsTTL || a.Header.Class != dnsmessage.ClassINET|mdnsFlush {
		t.Errorf("%+v", a)
	}
	// A program that asks once, from a port of its own, gets its id and its question back.
	m = parse(t, r.answer(question(t, 77, "rescue-mode.local.", dnsmessage.TypeA, dnsmessage.ClassINET), true))
	if m.ID != 77 || len(m.Questions) != 1 || len(m.Answers) != 1 || m.Answers[0].Header.TTL > 10 || m.Answers[0].Header.Class != dnsmessage.ClassINET {
		t.Errorf("%+v", m)
	}
	// There is no IPv6 address, and that is said, so nobody waits for one.
	m = parse(t, r.answer(question(t, 0, "rescue-mode.local.", dnsmessage.TypeAAAA, dnsmessage.ClassINET|mdnsFlush), false))
	if len(m.Answers) != 1 || m.Answers[0].Header.Type != typeNSEC {
		t.Errorf("%+v", m)
	}
	for name, q := range map[string][]byte{
		"another name": question(t, 0, "printer.local.", dnsmessage.TypeA, dnsmessage.ClassINET),
		"a part of it": question(t, 0, "x.rescue-mode.local.", dnsmessage.TypeA, dnsmessage.ClassINET),
		"an answer":    r.announcement(),
		"half of one":  question(t, 0, "rescue-mode.local.", dnsmessage.TypeA, dnsmessage.ClassINET)[:20],
		"nothing":      nil,
	} {
		if got := r.answer(q, false); got != nil {
			t.Errorf("%s was answered with %x", name, got)
		}
	}
}

// Of two devices that have the shared name only one keeps it, and the names of their own stay.
func TestSharedNameIsGivenUp(t *testing.T) {
	low := &responder{ip: [4]byte{192, 0, 2, 7}, names: []string{"rescue-mode-beef", sharedName}, tell: func([]string) {}}
	high := &responder{ip: [4]byte{192, 0, 2, 9}, names: []string{"rescue-mode-cafe", sharedName}, tell: func([]string) {}}
	a, b := low.announcement(), high.announcement()
	low.heed(b)
	high.heed(a)
	low.heed(low.announcement())
	if !slices.Equal(low.mine(), []string{"rescue-mode-beef"}) || !slices.Equal(high.mine(), []string{"rescue-mode-cafe", sharedName}) {
		t.Errorf("%v and %v", low.mine(), high.mine())
	}
}

// loop is a network of two sockets on this machine, one of which is the group everybody hears.
func TestResponderOnANetwork(t *testing.T) {
	for _, taken := range []bool{false, true} {
		listen := func() *net.UDPConn {
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Close() })
			return c
		}
		own, others := listen(), listen()
		var mu sync.Mutex
		var names []string
		r := &responder{ip: [4]byte{192, 0, 2, 7}, names: []string{"rescue-mode-beef"}, tell: func(n []string) { mu.Lock(); names = n; mu.Unlock() }}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.serve(ctx, own, others.LocalAddr()) }()

		// The other device on the network answers for the shared name, or stays silent.
		other := &responder{ip: [4]byte{192, 0, 2, 9}, names: []string{sharedName}, tell: func([]string) {}}
		asked := make(chan bool, 20)
		go func() {
			_ = answer(others, func(q []byte, from net.Addr) ([]byte, net.Addr) {
				a := other.answer(q, false)
				if a != nil {
					asked <- true
				}
				if !taken {
					a = nil
				}
				return a, from
			})
		}()
		want := []string{"rescue-mode-beef", sharedName}
		if taken {
			want = want[:1]
		}
		select {
		case <-asked:
		case <-time.After(5 * time.Second):
			t.Fatal("it did not ask who has the shared name")
		}
		time.Sleep(4 * probePause)
		mu.Lock()
		if !slices.Equal(names, want) {
			t.Errorf("taken %v: it answers for %v", taken, names)
		}
		mu.Unlock()
		if _, err := others.WriteTo(question(t, 0, "rescue-mode-beef.local.", dnsmessage.TypeA, dnsmessage.ClassINET), own.LocalAddr()); err != nil {
			t.Fatal(err)
		}
		cancel()
		own.Close()
		if err := <-done; err != nil {
			t.Errorf("it ended with %v", err)
		}
	}
	if err := announce(t.Context(), "no address", "x", func([]string) {}); err == nil {
		t.Error("it answers without an address")
	}
}
