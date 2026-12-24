//go:build linux

package rescue

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/HuskerMinion/techo5/echod/internal/lib/redact"
)

// logKept is how much of the log is kept in memory for the page to hand over, and logRead how much of each of
// the kernel's logs goes with it.
const (
	logKept = 128 << 10
	logRead = 256 << 10
)

// Log is the program's log: written on as it comes, and its end kept for a person to download. The device's
// password and the networks' keys are taken out of it before it goes anywhere, whoever wrote them in.
type Log struct {
	out io.Writer

	mu      sync.Mutex
	kept    []byte
	secrets []string
	names   []string // networks' names: in the log on the device, but not in a downloaded one
}

// NewLog is a log that also writes to out.
func NewLog(out io.Writer) *Log { return &Log{out: out} }

// Secret names a value that never belongs in the log. Short ones are left alone, since taking out every "a"
// helps nobody.
func (l *Log) Secret(values ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, v := range values {
		if len(v) >= 6 {
			l.secrets = append(l.secrets, v)
		}
	}
}

// Name names a value a downloaded log is not to carry.
func (l *Log) Name(v string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Contains(l.names, v) {
		l.names = append(l.names, v)
	}
}

// foreignSSID is a network's name as a Wi-Fi driver prints it in the kernel's log: in quotes or brackets, or up
// to the end of the line. The start before may have seen networks this one does not.
var foreignSSID = regexp.MustCompile(`(?i)\b(e?ssid)\b(\s*[:=]?\s*)("[^"\n]*"|'[^'\n]*'|\[[^\]\n]*\]|\([^)\n]*\)|<[^>\n]*>|\S[^\n]*)`)

func (l *Log) clean(s string) string {
	for _, v := range l.secrets {
		s = strings.ReplaceAll(s, v, "<secret>")
	}
	return s
}

// Write takes the log's lines; slog hands it one at a time.
func (l *Log) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line := []byte(l.clean(string(b)))
	l.kept = append(l.kept, line...)
	if over := len(l.kept) - logKept; over > 0 {
		if i := bytes.IndexByte(l.kept[over:], '\n'); i >= 0 {
			over += i + 1
		}
		l.kept = append(l.kept[:0], l.kept[over:]...)
	}
	_, _ = l.out.Write(line)
	return len(b), nil
}

// Report is what the page hands over: the log, what else the caller has to say, and the kernel's logs named
// in files, with the last start's messages. Addresses, names and serial numbers are taken out of it.
func (l *Log) Report(head string, more map[string]string, files []string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := redact.New()
	for _, n := range l.names {
		r.Known("network", n)
	}
	var b strings.Builder
	b.WriteString(head)
	b.WriteString("\n=== rescue system\n")
	b.Write(l.kept)
	for name, text := range more {
		b.WriteString("\n=== " + name + "\n" + text)
	}
	for _, f := range files {
		if text, err := tail(f, logRead); err == nil {
			b.WriteString("\n=== " + f + "\n" + foreignSSID.ReplaceAllString(text, "$1$2<network>"))
		}
	}
	return r.Text(l.clean(b.String()))
}

// tail is the last n bytes of a file, read through: the kernel's files give no size.
func tail(file string, n int) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b), err
}
