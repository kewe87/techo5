package echod

import "testing"

func TestWhichBoardsHaveTheHangWatch(t *testing.T) {
	for _, c := range []struct {
		board   string
		android bool
		rescue  string
		want    bool
	}{
		{board: "radar", want: true},
		{board: "athena", want: true},
		{board: "cronos"}, // the hardware watchdog's
		{board: "rook"},
		{board: "biscuit"},
		{board: "athena", android: true},
		{board: "radar", rescue: "1"},
	} {
		if got := wantWatch(c.board, c.android, c.rescue); got != c.want {
			t.Errorf("wantWatch(%q, %v, %q) = %v, want %v", c.board, c.android, c.rescue, got, c.want)
		}
		if c.want && hwdogBoard(c.board) {
			t.Errorf("%s has both watches", c.board)
		}
	}
}
