package appium

// maestro-d: launchApp's arguments on the Appium driver. Android gets them
// as the launch intent's extras (mobile: startActivity), iOS as launch
// arguments and environment (mobile: launchApp), the way the uiautomator2
// and WebDriverAgent drivers pass them.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// launchWithArguments starts appID with step's arguments.
func (d *Driver) launchWithArguments(appID string, step *flow.LaunchAppStep) error {
	if d.platform == "ios" {
		return d.launchIOSWithArguments(appID, step.Arguments, step.Environment)
	}
	return d.launchAndroidWithExtras(appID, step.Arguments)
}

// launchAndroidWithExtras starts appID's launcher activity, stopping the app
// first, with each argument as an intent extra: a string as --es, a whole
// number as --ei (--el beyond 32 bits), a fraction as --ef, a boolean as
// --ez; anything else as its text.
func (d *Driver) launchAndroidWithExtras(appID string, args map[string]any) error {
	component, err := d.launcherComponent(appID)
	if err != nil {
		return err
	}
	_, err = d.client.ExecuteMobile("startActivity", map[string]interface{}{
		"component": component,
		"action":    "android.intent.action.MAIN",
		"flags":     "0x10200000", // NEW_TASK | RESET_TASK_IF_NEEDED, as a launcher does
		"extras":    intentExtras(args),
		"stop":      true,
		"wait":      true,
	})
	if err != nil {
		return fmt.Errorf("mobile: startActivity %s: %w", component, err)
	}
	return nil
}

// intentExtras turns launch arguments into mobile: startActivity's extras,
// [type, key, value] each, in key order.
func intentExtras(args map[string]any) [][]string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	extras := make([][]string, 0, len(keys))
	for _, k := range keys {
		typ, val := "s", fmt.Sprint(args[k])
		switch v := args[k].(type) {
		case string:
			val = v
		case bool:
			typ = "z"
		case int:
			typ = intExtraType(int64(v))
		case int64:
			typ = intExtraType(v)
		case float64:
			if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
				typ, val = intExtraType(int64(v)), fmt.Sprint(int64(v))
			} else {
				typ = "f"
			}
		}
		extras = append(extras, []string{typ, k, val})
	}
	return extras
}

func intExtraType(n int64) string {
	if n < math.MinInt32 || n > math.MaxInt32 {
		return "l"
	}
	return "i"
}

// launcherComponent is appID's launcher activity as package/activity: the
// session's appium:appActivity when the session is for appID, else the
// activity in front once Appium has activated the app.
func (d *Driver) launcherComponent(appID string) (string, error) {
	if c, ok := d.launchComponents[appID]; ok {
		return c, nil
	}
	caps := d.client.SessionCaps()
	pkg := capString(caps, "appPackage")
	act := capString(caps, "appActivity")
	if pkg != appID || act == "" {
		if err := d.client.LaunchApp(appID); err != nil {
			return "", fmt.Errorf("activate %s to find its launcher activity: %w", appID, err)
		}
		act = ""
		for i := 0; i < 10 && act == ""; i++ {
			cur, _ := d.client.ExecuteMobile("getCurrentPackage", map[string]interface{}{})
			if p, _ := cur.(string); p == appID {
				a, _ := d.client.ExecuteMobile("getCurrentActivity", map[string]interface{}{})
				act, _ = a.(string)
			}
			if act == "" {
				time.Sleep(launchPoll)
			}
		}
		if act == "" {
			return "", fmt.Errorf("could not find %s's launcher activity: start the session with appium:appPackage and appium:appActivity", appID)
		}
	}
	c := componentName(appID, act)
	if d.launchComponents == nil {
		d.launchComponents = map[string]string{}
	}
	d.launchComponents[appID] = c
	return c, nil
}

// launchPoll is the wait between reads of the app in front.
var launchPoll = 300 * time.Millisecond

// componentName joins a package and an activity as am start's -n takes
// them: ".Main" and "Main" are relative to the package.
func componentName(pkg, activity string) string {
	switch {
	case strings.Contains(activity, "/"):
		return activity
	case strings.HasPrefix(activity, "."):
		return pkg + "/" + activity
	case !strings.Contains(activity, "."):
		return pkg + "/." + activity
	}
	return pkg + "/" + activity
}

// capString reads a capability with or without its appium: prefix.
func capString(caps map[string]interface{}, name string) string {
	for _, k := range []string{"appium:" + name, name} {
		if v, ok := caps[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// launchIOSWithArguments starts appID through XCUITest's mobile: launchApp
// with each argument as "-key value" and in the environment, as the
// WebDriverAgent driver passes them, plus the step's environment.
func (d *Driver) launchIOSWithArguments(appID string, args map[string]any, env map[string]string) error {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	launchArgs := []string{}
	launchEnv := map[string]string{}
	for _, k := range keys {
		v := fmt.Sprint(args[k])
		launchArgs = append(launchArgs, "-"+k, v)
		launchEnv[k] = v
	}
	for k, v := range env {
		launchEnv[k] = v
	}
	_, err := d.client.ExecuteMobile("launchApp", map[string]interface{}{
		"bundleId":    appID,
		"arguments":   launchArgs,
		"environment": launchEnv,
	})
	return err
}
