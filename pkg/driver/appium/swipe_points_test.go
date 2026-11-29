package appium

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// swipeActions records the pointer moves of the last W3C actions request.
func swipeActions(t *testing.T) (*Driver, *[][2]int) {
	t.Helper()
	var moves [][2]int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/session/test-session/actions" && r.Method == "POST" {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Actions []struct {
					Actions []struct {
						Type string  `json:"type"`
						X    float64 `json:"x"`
						Y    float64 `json:"y"`
					} `json:"actions"`
				} `json:"actions"`
			}
			_ = json.Unmarshal(body, &req)
			moves = nil
			for _, src := range req.Actions {
				for _, a := range src.Actions {
					if a.Type == "pointerMove" {
						moves = append(moves, [2]int{int(a.X), int(a.Y)})
					}
				}
			}
		}
		writeJSON(w, map[string]interface{}{"value": nil})
	}))
	t.Cleanup(server.Close)
	d := createTestAppiumDriver(server)
	d.client.screenW, d.client.screenH = 390, 844
	return d, &moves
}

func TestSwipeStartEndPointsAndPercent(t *testing.T) {
	tests := []struct {
		name       string
		start, end string
		want       [][2]int
	}{
		{"points on a 390x844 screen", "290,713", "290,300", [][2]int{{290, 713}, {290, 300}}},
		{"percent", "50%, 80%", "50%, 20%", [][2]int{{195, 675}, {195, 168}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, moves := swipeActions(t)
			if r := d.swipe(&flow.SwipeStep{Start: tt.start, End: tt.end}); !r.Success {
				t.Fatalf("swipe failed: %s", r.Message)
			}
			if len(*moves) != 2 || (*moves)[0] != tt.want[0] || (*moves)[1] != tt.want[1] {
				t.Errorf("pointer moves %v, want %v", *moves, tt.want)
			}
		})
	}
}

func TestSwipeStartEndRejectsMixedAndOffScreen(t *testing.T) {
	for _, s := range []flow.SwipeStep{{Start: "50%, 713", End: "290, 300"}, {Start: "290, 713", End: "290, 900"}, {End: "290, 300"}} {
		d, moves := swipeActions(t)
		if r := d.swipe(&s); r.Success {
			t.Errorf("swipe %+v succeeded, want an error", s)
		}
		if len(*moves) != 0 {
			t.Errorf("swipe %+v moved %v despite the error", s, *moves)
		}
	}
}
