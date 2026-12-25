//go:build linux && !panel

package improv

import (
	"bytes"
	"context"
	"testing"

	"github.com/HuskerMinion/techo5/echod/internal/layout"
	proto "github.com/HuskerMinion/techo5/echod/internal/lib/improv"
)

func TestDeviceInfoNamesTheProduct(t *testing.T) {
	was := layout.Product
	t.Cleanup(func() { layout.Product = was })
	layout.Product = "Reverbox"
	s, r := session(t, proto.Authorized)
	s.command(context.Background(), proto.Frame{Command: proto.CmdDeviceInfo}.Bytes())
	got := r.last(proto.RPCResultUUID)
	if !bytes.Contains(got, []byte("Reverbox")) || bytes.Contains(got, []byte("TECHO5")) {
		t.Fatalf("result % x", got)
	}
}
