package sandbox

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// TestTheAgentsImageHasTheStandardLibrary proves the real image. Building it
// takes minutes, so it runs only when asked for.
func TestTheAgentsImageHasTheStandardLibrary(t *testing.T) {
	if os.Getenv("TUSKFISH_DOCKER") == "" {
		t.Skip("set TUSKFISH_DOCKER=1 to run it")
	}
	d := Docker{Log: t.Output()}
	image, err := d.Image(t.Context(), Claude)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = d.Run(t.Context(), Box{Image: image, Command: []string{"go", "list", "-f", "{{.Stale}}", "net/http"}, Stdout: &out, Stderr: t.Output()})
	if got := strings.TrimSpace(out.String()); err != nil || got != "false" {
		t.Error("net/http is not compiled in the image:", got, err)
	}
}
