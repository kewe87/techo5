//go:build linux

package rescue

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Echo 2nd gen's ring on Linux 6.1 has no led_current: the ring still shows the state, and no file of that
// name is made. With Amazon's 3.18 driver it is set to full.
func TestRingWithAndWithoutCurrent(t *testing.T) {
	for _, current := range []bool{false, true} {
		g := device(t)
		attrs := []string{"boot_animation", "frame"}
		if current {
			attrs = append(attrs, "led_current")
		}
		for _, attr := range attrs {
			put(t, filepath.Join(g.p.Ring, attr), []byte("3"))
		}
		(&Ring{g: g}).Show(LightAP)
		if got := frame(t, g); got != strings.Repeat("7a3ce6", ringSegments) {
			t.Errorf("led_current %v: the ring shows %q", current, got)
		}
		if b, _ := os.ReadFile(filepath.Join(g.p.Ring, "boot_animation")); string(b) != "0" {
			t.Errorf("led_current %v: boot_animation is %q", current, b)
		}
		b, err := os.ReadFile(filepath.Join(g.p.Ring, "led_current"))
		if current && string(b) != "0" || !current && !os.IsNotExist(err) {
			t.Errorf("led_current %v: %q, %v", current, b, err)
		}
	}
}

// The downloaded log has what Linux 6.1 kept of the start before (pstore), without the serial number in it.
func TestReportWithPstore(t *testing.T) {
	root := t.TempDir()
	p := DefaultPaths(root)
	for name, text := range map[string]string{
		"console-ramoops-0": "Kernel command line: androidboot.serialno=G0TEST0000000001\nOops: the console's last words\n",
		"dmesg-ramoops-0":   "Panic#1 Part1\n",
	} {
		put(t, filepath.Join(root, "sys", "fs", "pstore", name), []byte(text))
	}
	report := NewLog(io.Discard).Report("head", nil, p.Logs)
	for _, want := range []string{"the console's last words", "Panic#1 Part1"} {
		if !strings.Contains(report, want) {
			t.Errorf("no %q in the report:\n%s", want, report)
		}
	}
	if strings.Contains(report, "G0TEST0000000001") {
		t.Error("the serial number is in the report")
	}
}
