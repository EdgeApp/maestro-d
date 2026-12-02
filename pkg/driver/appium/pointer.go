package appium

// maestro-d: dragPath on the Appium driver (core.PathDragger), as W3C
// pointer actions, the way the uiautomator2 driver strokes it.

import (
	"fmt"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// DragPath presses at the path's first point, holds holdDuration, moves
// through the rest in legs sharing the step's duration by length, and lifts.
func (d *Driver) DragPath(step *flow.DragPathStep) *core.CommandResult {
	w, h := d.client.ScreenSize()
	if w <= 0 || h <= 0 {
		return errorResult(fmt.Errorf("screen size unknown"), "dragPath: the screen size is unknown")
	}
	path, err := core.ParsePath(step.Points, w, h)
	if err != nil {
		return errorResult(err, fmt.Sprintf("dragPath: %v", err))
	}
	legs := core.PathLegs(path, step.EffectiveDurationMs())
	raw := make([][3]int, len(legs))
	for i, l := range legs {
		raw[i] = [3]int{l.X, l.Y, l.Ms}
	}
	if err := d.client.TouchPath(path[0][0], path[0][1], step.HoldDuration, raw); err != nil {
		return errorResult(err, fmt.Sprintf("dragPath failed: %v", err))
	}
	end := path[len(path)-1]
	return successResult(fmt.Sprintf("Dragged through %d points to (%d, %d)", len(path), end[0], end[1]), nil)
}

var _ core.PathDragger = (*Driver)(nil)
