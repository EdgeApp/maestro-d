package appium

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devicelab-dev/maestro-runner/pkg/logger"
)

// The debug log of a request never carries the text it types.
func TestRequestLogRedactsTypedText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":null}`))
	}))
	defer server.Close()
	logPath := filepath.Join(t.TempDir(), "daemon.log")
	if err := logger.Init(logPath); err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	c := NewClient(server.URL)
	c.sessionID = "s1"
	if _, err := c.post("/session/s1/element/e1/value", map[string]interface{}{"text": "Tr0ub4dor&3"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(logPath)
	if strings.Contains(string(b), "Tr0ub4dor") || !strings.Contains(string(b), "<redacted, 11 chars>") {
		t.Errorf("log:\n%s", b)
	}
}
