//go:build panel

package screen

import "github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"

// SetOverlay: the Panel app draws on Android's own, with no GPU helper.
func (d *Device) SetOverlay(*gpu.Overlay) bool { return false }
