//go:build dot && !donut && !cannoli

package mic

import (
	"github.com/HuskerMinion/techo5/echod/internal/layout"
	"github.com/HuskerMinion/techo5/echod/internal/lib/array"
)

// arrayGeometry is where the Echo 2nd gen's (radar) seven microphones are. The Echo Dot 2nd gen shares
// this build and has none here: nil, which keeps it on the delay and sum (beam.go) and its facing.
var arrayGeometry = boardGeometry(layout.Radar())

// boardGeometry is the Echo 2nd gen's array in meters in the plane of the top seen from above, bearings
// clockwise from the volume-down button (lib/array), or nil where radar is false. Channels 0 to 5 are a
// ring of 36 mm radius, clockwise at 150, 210, 270, 330, 30 and 90 degrees, and channel 6 is in the
// middle.
//
// The places are LibreEcho's (https://github.com/aslater3/LibreEcho-UI, MIT,
// src/adapter/mic_array_geometry.h), measured on one unit by scratching each port in turn while all nine
// channels were recorded: each port lit exactly one, 23 to 30 dB over the next. They agree with beam.go's
// ring, tapped on an Echo Dot 2nd gen, in the order and, after facing.go's offset, to 2 degrees.
func boardGeometry(radar bool) array.Geometry {
	if !radar {
		return nil
	}
	g := make(array.Geometry, 0, Mics)
	for ch := range Mics - 1 {
		g = append(g, array.Toward(array.Radians(float64(150+60*ch))).Scale(ringRadius))
	}
	return append(g, array.Vec{})
}
