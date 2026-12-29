package meter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
)

// AppConfig says how to open a saved version. It lives in config.json, in the
// data folder, and is the same for both flows.
type AppConfig struct {
	Dockerfile string `json:"dockerfile"`  // inside the project
	Port       int    `json:"port"`        // where the app listens in its container
	HomeText   string `json:"home_text"`   // must show up on the first screen
	DataPath   string `json:"data_path"`   // where the container keeps its data
	SampleData string `json:"sample_data"` // folder with made-up data, relative to the data folder

	// Models has the exact model of each role. The first use freezes it.
	Models map[string]config.Model `json:"models"`
}

type manifest struct {
	Commit   string `json:"commit"`
	ImageSHA string `json:"image_sha256"`
	CodeSHA  string `json:"code_sha256"`
}

func (s *Store) app() (AppConfig, error) {
	var c AppConfig
	b, err := os.ReadFile(s.path("config.json"))
	if err != nil {
		return c, fmt.Errorf("the app's settings are missing in %s: %w", s.path("config.json"), err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.json: %w", err)
	}
	if c.Dockerfile == "" || c.Port == 0 || c.HomeText == "" || c.DataPath == "" || c.SampleData == "" {
		return c, errors.New("config.json needs dockerfile, port, home_text, data_path and sample_data")
	}
	return c, nil
}

func run(ctx context.Context, in io.Reader, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	cmd.Stdin = in
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		msg := errs.String()
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, args[0], err, msg[max(0, len(msg)-600):])
	}
	return strings.TrimSpace(out.String()), nil
}

func fileSHA(path string) (string, error) {
	b, err := os.ReadFile(path)
	return sha(b), err
}

// Save stores the code, the image and the made-up data of one commit.
func (s *Store) Save(ctx context.Context, repo, commit, name string) error {
	app, err := s.app()
	if err != nil {
		return err
	}
	dir := s.path("packages", name)
	if _, err := os.Stat(dir); err == nil {
		return fmt.Errorf("the package %s already exists", name)
	}
	full, err := run(ctx, nil, "git", "-C", repo, "rev-parse", "--verify", commit+"^{commit}")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := saveCode(ctx, repo, full, dir); err != nil {
		return err
	}
	if err := saveImage(ctx, app, repo, full, name, dir); err != nil {
		return err
	}
	if err := os.CopyFS(filepath.Join(dir, "data"), os.DirFS(s.path(app.SampleData))); err != nil {
		return err
	}
	return s.seal(name, dir, full)
}

func (s *Store) seal(name, dir, commit string) error {
	code, err := fileSHA(filepath.Join(dir, "code.tar"))
	if err != nil {
		return err
	}
	img, err := fileSHA(filepath.Join(dir, "image.tar"))
	if err != nil {
		return err
	}
	m := manifest{Commit: commit, CodeSHA: code, ImageSHA: img}
	if err := writeJSON(filepath.Join(dir, "package.json"), m); err != nil {
		return err
	}
	_, err = s.Log.Append("package", name, "", m)
	return err
}

func saveCode(ctx context.Context, repo, commit, dir string) error {
	_, err := run(ctx, nil, "git", "-C", repo, "archive", "-o", filepath.Join(dir, "code.tar"), commit)
	return err
}

func image(name string) string { return "tuskfish-meter:" + strings.ToLower(name) }

func saveImage(ctx context.Context, app AppConfig, repo, commit, name, dir string) error {
	code, err := os.Open(filepath.Join(dir, "code.tar"))
	if err != nil {
		return err
	}
	defer code.Close() //nolint:errcheck // read only
	if _, err := run(ctx, code, "docker", "build", "-q", "-t", image(name), "-f", app.Dockerfile, "-"); err != nil {
		return fmt.Errorf("the app of commit %.8s in %s does not build an image: %w", commit, repo, err)
	}
	_, err = run(ctx, nil, "docker", "save", "-o", filepath.Join(dir, "image.tar"), image(name))
	return err
}

func (s *Store) checkPackage(name string) error {
	dir := s.path("packages", name)
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return fmt.Errorf("the package %s does not exist or is incomplete: %w", name, err)
	}
	var m manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	for file, want := range map[string]string{"code.tar": m.CodeSHA, "image.tar": m.ImageSHA} {
		got, err := fileSHA(filepath.Join(dir, file))
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("the file %s of package %s changed after it was stored", file, name)
		}
	}
	return nil
}

// Instance is a saved version running without internet.
type Instance struct {
	URL, container, network, data string
}

// Close removes the container, its network and its copy of the data.
func (i *Instance) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, _ = run(ctx, nil, "docker", "rm", "-f", "-v", i.container)
	_, _ = run(ctx, nil, "docker", "network", "rm", i.network)
	_ = os.RemoveAll(i.data)
}

// OpenPackage loads a saved version from scratch, with no way out to the
// internet, and waits for its first screen. empty starts without data.
func (s *Store) OpenPackage(ctx context.Context, name string, empty bool) (*Instance, error) {
	is, err := s.openCopies(ctx, name, []bool{empty})
	if err != nil {
		return nil, err
	}
	return is[0], nil
}

// openCopies starts one separate copy of a saved version for each item of empty.
func (s *Store) openCopies(ctx context.Context, name string, empty []bool) ([]*Instance, error) {
	app, err := s.app()
	if err != nil {
		return nil, err
	}
	if err := s.load(ctx, name); err != nil {
		return nil, err
	}
	var out []*Instance
	for n, e := range empty {
		i, err := s.openCopy(ctx, app, name, n, e)
		if err != nil {
			closeAll(out)
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

func closeAll(is []*Instance) {
	for _, i := range is {
		i.Close()
	}
}

func (s *Store) openCopy(ctx context.Context, app AppConfig, name string, n int, empty bool) (*Instance, error) {
	data, err := s.instanceData(name, empty)
	if err != nil {
		return nil, err
	}
	id := fmt.Sprintf("tuskfish-meter-%d-%d", s.Now().UnixNano(), n)
	i := &Instance{container: id, network: id, data: data}
	if err := s.boot(ctx, app, name, i); err != nil {
		i.Close()
		return nil, err
	}
	return i, nil
}

func (s *Store) instanceData(name string, empty bool) (string, error) {
	data, err := os.MkdirTemp("", "tuskfish-meter-")
	if err != nil {
		return "", err
	}
	if !empty {
		if err := os.CopyFS(data, os.DirFS(s.path("packages", name, "data"))); err != nil {
			return "", err
		}
	}
	// The app's container may run as any user, and this copy is thrown away.
	return data, filepath.WalkDir(data, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chmod(p, 0o777) //nolint:gosec // disposable copy of made-up data
	})
}

func (s *Store) load(ctx context.Context, name string) error {
	if err := s.checkPackage(name); err != nil {
		return err
	}
	// Remove any local copy first, so that only the saved file can be used.
	_, _ = run(ctx, nil, "docker", "image", "rm", "-f", image(name))
	_, err := run(ctx, nil, "docker", "load", "-i", s.path("packages", name, "image.tar"))
	return err
}

func (s *Store) boot(ctx context.Context, app AppConfig, name string, i *Instance) error {
	if _, err := run(ctx, nil, "docker", "network", "create", "--internal", i.network); err != nil {
		return err
	}
	if _, err := run(ctx, nil, "docker", "run", "-d", "--name", i.container, "--network", i.network,
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "-v", i.data+":"+app.DataPath, image(name)); err != nil {
		return err
	}
	ip, err := run(ctx, nil, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", i.container)
	if err != nil {
		return err
	}
	i.URL = fmt.Sprintf("http://%s:%d/", ip, app.Port)
	return waitHome(ctx, i, app.HomeText)
}

func waitHome(ctx context.Context, i *Instance, text string) error {
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	for range 60 {
		if body, err := fetch(ctx, &client, i.URL); err == nil && strings.Contains(body, text) {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	logs, _ := run(ctx, nil, "docker", "logs", "--tail", "20", i.container)
	return fmt.Errorf("the first screen did not show %q. Last lines of the app:\n%s", text, logs)
}

func fetch(ctx context.Context, c *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close() //nolint:errcheck // read only
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(b), err
}
