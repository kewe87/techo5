//go:build linux

package gpu

import (
	"io"
	"os/user"
	"syscall"
)

// SetAfterLiftCall runs f in SetLift between the helper's reply and the gain being kept, where a
// Release from the screen's goroutine can come in; nil takes it off.
func SetAfterLiftCall(f func()) { afterLiftCall = f }

// The check's parts the tests drive without a process.
type NodeAccess = nodeAccess

func NewNodeAccess(gid uint32, world bool) NodeAccess { return nodeAccess{gid: gid, world: world} }

func CheckCredFor(euid int, users []string, lookup func(string) (*user.User, error), nodes []NodeAccess) (*syscall.Credential, error) {
	return checkCredFor(euid, users, lookup, nodes)
}

// CheckCred is the credential the check process would run with.
func CheckCred() (*syscall.Credential, error) { return checkCred() }

func ParseCheckLine(line string) (string, CheckResult, bool) { return parseCheckLine(line) }

func ReaderHas(r io.Reader, needle []byte) (bool, error) { return readerHas(r, needle) }

// CheckExits are the exit statuses of the helper's check as this side reads them, by the helper's name for them.
var CheckExits = map[string]int{
	"CHECK_OK": checkExitOK, "CHECK_INPUT": checkExitInput, "CHECK_SOURCE": checkExitRules,
	"CHECK_COMPILE": checkExitCompile, "CHECK_SLOW": checkExitSlow, "CHECK_GL": checkExitGL,
}

const (
	CheckOutMax = checkOutMax
	CheckErrMax = checkErrMax
	CheckFlag   = checkFlag
)

// SetStatsForced sets what a -X link flag would, and returns the value to put back.
func SetStatsForced(v string) (old string) {
	old, statsForced = statsForced, v
	return old
}
