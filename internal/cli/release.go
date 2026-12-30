package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
)

const releases = "https://github.com/lbcosta/tuskfish/releases/download"

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checksum reads the SHA-256 of the program published for a version. It is
// empty when none was published, and the CI of the project then compiles it.
func (c *CLI) checksum(ctx context.Context, version string) (string, error) {
	if version == config.Unchosen {
		return "", nil
	}
	base := c.Releases
	if base == "" {
		base = releases
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/build-"+version+"/tuskfish.sha256", nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not ask whether tuskfish %s was published: %w", version, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return "", nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1024))
	fields := strings.Fields(string(body))
	if err != nil || res.StatusCode != http.StatusOK || len(fields) == 0 || !sha256Hex.MatchString(fields[0]) {
		return "", fmt.Errorf("could not read the SHA-256 of tuskfish %s: %s", version, res.Status)
	}
	return fields[0], nil
}
