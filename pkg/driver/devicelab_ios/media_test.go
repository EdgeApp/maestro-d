package devicelab_ios

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/core"
	"github.com/devicelab-dev/maestro-runner/pkg/flow"
)

// TestHandleAddMediaRefusesAudio: the Music library cannot be written, so an
// audio file fails clearly on a simulator and on a device, before simctl or
// the runner is reached (neither is configured here).
func TestHandleAddMediaRefusesAudio(t *testing.T) {
	mp3 := filepath.Join(t.TempDir(), "walkup-fixture.mp3")
	if err := os.WriteFile(mp3, []byte("ID3"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sim := range []bool{true, false} {
		d := &Driver{info: &core.PlatformInfo{Platform: "ios", IsSimulator: sim}, udid: "UDID-1"}
		res := d.handleAddMedia(&flow.AddMediaStep{Files: []string{mp3}})
		if res.Success || !strings.Contains(res.Message, "audio is not supported on iOS (the Music library cannot be written)") ||
			!strings.Contains(res.Message, "walkup-fixture.mp3") {
			t.Errorf("simulator=%v: result = %+v, want the iOS audio refusal naming the file", sim, res)
		}
	}
}
