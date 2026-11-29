package cdp

import (
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

func TestSwipeCoordsPointsPercentAndAbsolute(t *testing.T) {
	d := &Driver{viewportW: 390, viewportH: 844}
	tests := []struct {
		name string
		step flow.SwipeStep
		want [4]float64
	}{
		{"points on a 390x844 viewport", flow.SwipeStep{Start: "290,713", End: "290,300"}, [4]float64{290, 713, 290, 300}},
		{"percent", flow.SwipeStep{Start: "50%, 80%", End: "50%, 20%"}, [4]float64{195, 675, 195, 168}},
		{"startX/startY/endX/endY", flow.SwipeStep{StartX: 10, StartY: 20, EndX: 30, EndY: 40}, [4]float64{10, 20, 30, 40}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sx, sy, ex, ey, _, res := d.swipeCoords(&tt.step)
			if res != nil {
				t.Fatalf("swipeCoords failed: %s", res.Message)
			}
			if got := [4]float64{sx, sy, ex, ey}; got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	for _, s := range []flow.SwipeStep{{Start: "50%, 713", End: "290, 300"}, {Start: "290, 713", End: "290, 900"}, {Start: "290, 713"}} {
		if _, _, _, _, _, res := d.swipeCoords(&s); res == nil || res.Success {
			t.Errorf("swipeCoords(%+v) succeeded, want an error", s)
		}
	}
}
