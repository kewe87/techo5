//go:build panel

package screen

import (
	"errors"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// SetOverlay: the Panel app draws on Android's own, with no GPU helper.
func (d *Device) SetOverlay(*gpu.Overlay) bool { return false }

// SurfaceReport is screen_surfaces.go's; the Panel has no GPU helper, so none is ever filled.
type SurfaceReport struct {
	Used    bool
	Results []gpu.SurfaceResult
	Err     error
}

// ErrNoRenewal is as screen_surfaces.go's.
var ErrNoRenewal = errors.New("screen: no frame with surfaces to renew")

// SetSurfaces: no surfaces without the GPU helper.
func (d *Device) SetSurfaces([]*gpu.AddonLook) bool { return false }

// TakeSurfaces: none.
func (d *Device) TakeSurfaces() SurfaceReport { return SurfaceReport{} }

// RenewSurfaces: none.
func (d *Device) RenewSurfaces([]*gpu.AddonLook) SurfaceReport {
	return SurfaceReport{Err: ErrNoRenewal}
}
