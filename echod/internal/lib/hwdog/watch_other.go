//go:build !linux

package hwdog

import "errors"

// Watched starts the hang watch; only Linux has it.
func Watched(func() bool, ...string) error { return errors.New("hwdog: no hang watch here") }

// Watch is the watch process; only Linux has it.
func Watch() {}
