package doctor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/scaffold"
)

func TestCIPinned(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	for name, c := range map[string]struct {
		values scaffold.Values
		change [2]string
		ok     bool
	}{
		"installs a commit":   {values: scaffold.Values{Version: "0123456789ab"}, ok: true},
		"no commit chosen":    {values: scaffold.Values{Version: "choose-one"}},
		"checks the program":  {values: scaffold.Values{Version: "0123456789ab", SHA256: sum}, ok: true},
		"without the SHA":     {values: scaffold.Values{Version: "0123456789ab", SHA256: sum}, change: [2]string{sum, ""}},
		"without the check":   {values: scaffold.Values{Version: "0123456789ab", SHA256: sum}, change: [2]string{"| sha256sum -c", ""}},
		"any newest download": {values: scaffold.Values{Version: "0123456789ab", SHA256: sum}, change: [2]string{"build-0123456789ab", "latest"}},
	} {
		dir := t.TempDir()
		if _, _, err := scaffold.Write(dir, scaffold.Project, c.values); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, ".github", "workflows", "tuskfish.yml")
		if c.change[0] != "" {
			write(t, path, strings.Replace(readFile(t, path), c.change[0], c.change[1], 1))
		}
		if err := CIPinned(dir); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
