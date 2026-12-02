package executor

// maestro-d: pointerDown, pointerMove, pointerUp, keyDown and keyUp hold a
// pointer or a key down between steps. Only a driver that keeps that state
// has them (core.PointerHolder, core.KeyHolder: the browser); any other
// answers UNSUPPORTED, naming the browser driver.

import (
	"fmt"
	"strings"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

func (fr *FlowRunner) executePointerHoldStep(step flow.Step) *core.CommandResult {
	if err := flow.ValidatePointerHoldStep(step); err != nil {
		return errorResult(&UsageError{Err: err})
	}
	p, hasPointer := core.Unwrap(fr.driver).(core.PointerHolder)
	k, hasKeys := core.Unwrap(fr.driver).(core.KeyHolder)
	switch s := step.(type) {
	case *flow.PointerDownStep:
		if hasPointer {
			return p.PointerDown(s)
		}
	case *flow.PointerMoveStep:
		if hasPointer {
			return p.PointerMove(s)
		}
	case *flow.PointerUpStep:
		if hasPointer {
			return p.PointerUp(s)
		}
	case *flow.KeyDownStep:
		if hasKeys {
			return k.KeyDown(s)
		}
	case *flow.KeyUpStep:
		if hasKeys {
			return k.KeyUp(s)
		}
	default:
		return unsupportedResult(fmt.Sprintf("%s is not a pointer or key hold step", step.Describe()))
	}
	platform := strings.ToLower(driverPlatform(fr.driver))
	what := "a pointer"
	if t := step.Type(); t == flow.StepKeyDown || t == flow.StepKeyUp {
		what = "a key"
	}
	return unsupportedResult(fmt.Sprintf("%s: only the browser driver (cdp, --platform web) holds %s down between commands; the %s driver does not", step.Type(), what, platform))
}
