package echod

import (
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/HuskerMinion/techo5/echod/internal/android/logd"
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hwdog"
	"github.com/HuskerMinion/techo5/echod/internal/update"
)

// watchCmd is the subcommand the hang watch runs as.
const watchCmd = "hang-watch"

func newWatchCmd() *cobra.Command {
	return &cobra.Command{
		Use:    watchCmd,
		Short:  "Restart the device agent if it hangs (started by run)",
		Hidden: true,
		Args:   cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			h := logd.NewHandler(layout.LogTag, cmd.ErrOrStderr())
			defer h.Close()
			slog.SetDefault(slog.New(h))
			hwdog.Watch()
		},
	}
}

// hangBoard is whether board has the daemon's own hang watch: the ones whose hardware watchdog the
// daemon does not feed (hwdogBoard) and that are known to freeze without restarting.
func hangBoard(board string) bool {
	switch board {
	case "radar", "athena":
		return true
	}
	return false
}

// wantWatch is whether run starts the watch. Not on Android, whose init looks after the daemon, and
// not under the rescue boot, which starts the daemon once with nothing to start it again.
func wantWatch(board string, android bool, rescue string) bool {
	return !android && rescue == "" && hangBoard(board)
}

func startWatch() {
	if !wantWatch(layout.Board, layout.OnAndroid(), os.Getenv("TECHO5_RESCUE")) {
		return
	}
	if err := hwdog.Watched(update.Installing, watchCmd); err != nil {
		slog.Warn("no hang watch", "err", err)
	}
}
