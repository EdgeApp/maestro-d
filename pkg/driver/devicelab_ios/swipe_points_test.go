package devicelab_ios

import (
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

func TestResolveSwipeCoordsPointsAndPercent(t *testing.T) {
	d := &Driver{info: &core.PlatformInfo{Platform: "ios", ScreenWidth: 390, ScreenHeight: 844}}
	tests := []struct {
		name       string
		start, end string
		want       [4]float64
	}{
		{"points on a 390x844 screen", "290,713", "290,300", [4]float64{290, 713, 290, 300}},
		{"percent", "50%, 80%", "50%, 20%", [4]float64{195, 675, 195, 168}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sx, sy, ex, ey, err := d.resolveSwipeCoords(&flow.SwipeStep{Start: tt.start, End: tt.end})
			if err != nil {
				t.Fatal(err)
			}
			if got := [4]float64{sx, sy, ex, ey}; got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
	for _, s := range []flow.SwipeStep{{Start: "50%, 713", End: "290, 300"}, {Start: "290, 900", End: "290, 300"}, {End: "290, 300"}} {
		if _, _, _, _, err := d.resolveSwipeCoords(&s); err == nil {
			t.Errorf("resolveSwipeCoords(%+v) succeeded, want an error", s)
		}
	}
}
