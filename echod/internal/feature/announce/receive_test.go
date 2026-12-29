package announce

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// announceTo is a connection to a device taking announcements with the house word "bluebird", with the
// request line and headers sent and nothing of the body yet.
func announceTo(t *testing.T, length int, header ...string) (net.Conn, *bufio.Reader) {
	t.Helper()
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	if err := config.Set().Home().HouseWord("bluebird"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc((&Feature{}).receive))
	t.Cleanup(srv.Close)
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() }) // ahead of the server's close, which waits for its handlers
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	head := fmt.Sprintf("POST /announce HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n%s\r\n\r\n",
		length, strings.Join(header, "\r\n"))
	if _, err := c.Write([]byte(head)); err != nil {
		t.Fatal(err)
	}
	return c, bufio.NewReader(c)
}

// What the header alone shows is not this house is answered with none of the body read.
func TestAWrongSignatureIsRefusedBeforeTheBody(t *testing.T) {
	for name, c := range map[string]struct {
		length int
		header string
		want   int
	}{
		"unsigned":                     {1000, "X-Other: 1", http.StatusForbidden},
		"not a signature":              {1000, authHeader + ": v1 1 abc def", http.StatusForbidden},
		"another house's word, as old": {1000, header + ": anotherword", http.StatusForbidden},
		"longer than any announcement": {mostAudio + 1, header + ": bluebird", http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			_, r := announceTo(t, c.length, c.header)
			resp, err := http.ReadResponse(r, nil)
			if err != nil {
				t.Fatalf("no answer without the body: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != c.want {
				t.Errorf("answered %d, want %d", resp.StatusCode, c.want)
			}
		})
	}
}

// A sender that does not finish its body runs into the deadline, and the connection is closed.
func TestASlowSenderRunsIntoTheDeadline(t *testing.T) {
	old := announceReadWithin
	announceReadWithin = 200 * time.Millisecond
	t.Cleanup(func() { announceReadWithin = old })
	c, r := announceTo(t, 1000, header+": bluebird")
	start := time.Now()
	if _, err := c.Write([]byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatalf("still waiting for the body: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || !resp.Close {
		t.Errorf("answered %d (close %v), want 400 and closed", resp.StatusCode, resp.Close)
	}
	if took := time.Since(start); took < 150*time.Millisecond {
		t.Errorf("given up after %v, before the deadline", took)
	}
}

// A whole spoken announcement within the deadline is taken as before.
func TestASpokenAnnouncementInPartsGetsThrough(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	if err := config.Set().Home().HouseWord("bluebird"); err != nil {
		t.Fatal(err)
	}
	f := &Feature{}
	var reminded []Message
	f.Reminded.Listen(func(m Message) { reminded = append(reminded, m) })
	body, headers := encode(Message{From: "Kitchen", Text: "Pasta", Kind: KindReminder, ID: "kitchen-9",
		Voice: make([]int16, 15*16000)})
	r := httptest.NewRequest(http.MethodPost, "/announce", strings.NewReader(string(body)))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	r.Header.Set(authHeader, sign("bluebird", http.MethodPost, "/announce", headers, body, time.Now()))
	w := httptest.NewRecorder()
	f.receive(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answered %d: %s", w.Code, w.Body)
	}
	if len(reminded) != 1 || len(reminded[0].Voice) != 15*16000 {
		t.Fatalf("reminded %d times", len(reminded))
	}
}
