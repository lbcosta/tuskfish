//go:build e2e

package e2e

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/meter"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const (
	program = `package main

import (
	"net/http"

	"sample/app"
)

func main() {
	s, err := app.NewServer("/data/expenses.json")
	if err != nil {
		panic(err)
	}
	panic(http.ListenAndServe(":8080", s))
}
`
	image = `FROM golang:1.27-bookworm
COPY . /src
WORKDIR /src
RUN mkdir -p cmd && CGO_ENABLED=0 go build -o /app ./cmd
CMD ["/app"]
`
)

// neighbor gives the browser's session, which runs on this computer, the
// address of each copy of the app instead of its name.
type neighbor struct {
	host
	names *[]string
}

func (n neighbor) Image(_ context.Context, name string) (string, error) { return name, nil }

func (n neighbor) Run(ctx context.Context, b sandbox.Box) error {
	var prompt strings.Builder
	_, err := b.Stdin.(*strings.Reader).WriteTo(&prompt)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(prompt.String(), "/work", b.Mounts[0].Host)
	for _, name := range *n.names {
		ip, err := exec.CommandContext(ctx, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name).Output()
		if err == nil {
			text = strings.ReplaceAll(text, name, strings.TrimSpace(string(ip)))
		}
	}
	b.Stdin, b.Image = strings.NewReader(text), sandbox.Claude
	return n.host.Run(ctx, b)
}

// TestHiddenScript writes a script and runs it on a good and on a broken
// version of the same feature.
func TestHiddenScript(t *testing.T) {
	ctx, top := t.Context(), os.Getenv("E2E_DIR")
	if top == "" {
		top = t.TempDir()
	}
	repo := gitx.Repo{Dir: filepath.Join(top, "app")}
	code, err := fs.ReadFile(sample, "sample/app/app.go.txt")
	must(t, err)
	mod, err := fs.ReadFile(sample, "sample/app/go.mod.txt")
	must(t, err)
	version := func(app string) string {
		main := strings.Replace(program, "sample/app", strings.Fields(string(mod))[1], 1)
		for name, text := range map[string]string{"app.go": app, "go.mod": string(mod), "cmd/main.go": main, "Dockerfile": image} {
			must(t, workspace.Write(repo.Dir, name, text))
		}
		commit, err := repo.Commit(ctx, "chore: version", ".")
		must(t, err)
		return commit
	}
	must(t, os.MkdirAll(repo.Dir, 0o700))
	_, err = repo.Git(ctx, "init", "-q")
	must(t, err)
	before := version(string(code))
	good := strings.NewReplacer(
		`	return s, nil`, `	s.mux.HandleFunc("POST /delete", s.remove)
	return s, nil`,
		`for _, e := range s.expenses {`, `for i, e := range s.expenses {`,
		`<li>%s: %s</li>", `, `<li>%s: %s <form method=post action=/delete><button name=i value=%d>Apagar</button></form></li>", `,
		`money(e.Cents))`, `money(e.Cents), i)`,
	).Replace(string(code)) + `
func (s *Server) remove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := strconv.Atoi(r.FormValue("i"))
	if err != nil || i < 0 || i >= len(s.expenses) {
		http.Error(w, "este gasto não existe mais", http.StatusUnprocessableEntity)
		return
	}
	left := append(append([]Expense{}, s.expenses[:i]...), s.expenses[i+1:]...)
	b, _ := json.Marshal(left)
	_ = os.WriteFile(s.path, b, 0o600)
	s.expenses = left
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
`
	works := version(good)
	// This one always deletes the first expense of the list.
	broken := version(strings.Replace(good, "	left := append(", "	i = 0\n	left := append(", 1))

	s, err := meter.Create(filepath.Join(top, "data"))
	must(t, err)
	logins := login.Store{Dir: filepath.Join(top, "logins")}
	must(t, logins.SaveClaude("sk-ant-"+"oat01-"+strings.Repeat("a", 30))) // the host's own login is used
	var names []string
	s.Join = func(_ context.Context, name string) error { names = append(names, name); return nil }
	s.Agents = &agent.Runner{
		Containers: neighbor{host{Docker: sandbox.Docker{Log: t.Output()}}, &names}, Logins: logins, LogDir: filepath.Join(top, "sessions"),
		Record: func(_ string, v any) error { t.Logf("%+v", v); return nil },
	}
	model := config.Model{Model: "claude-sonnet-5-6", Effort: "medium"}
	must(t, workspace.Write(s.Dir, "sample/expenses.json", `[{"description":"Pão","cents":750},{"description":"Café","cents":1290}]`))
	must(t, workspace.Write(s.Dir, "config.json", `{"dockerfile":"Dockerfile","port":8080,"home_text":"Gastos","data_path":"/data","sample_data":"sample","models":{`+
		`"planner":M,"builder":M,"writer":M,"reviewer":M,"runner":M}}`))
	b, err := os.ReadFile(filepath.Join(s.Dir, "config.json"))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(s.Dir, "config.json"), []byte(strings.ReplaceAll(string(b), ":M", `:{"model":"`+model.Model+`","effort":"`+model.Effort+`"}`)), 0o600))

	_, err = s.AddRequest(meter.Request{Phase: meter.Pilot, Want: "Quero anotar cada gasto com descrição e valor, e ver a lista e o total.", Purpose: "Saber quanto gastei.", Done: "O total é a soma dos gastos da lista.", Avoid: "Gasto sem descrição."})
	must(t, err)
	id, err := s.AddRequest(meter.Request{Phase: meter.Pilot, Want: "Quero apagar um gasto da lista.", Purpose: "Tirar o que anotei por engano.", Done: "O gasto some da lista e o total diminui. Ele não volta quando abro o app de novo.", Avoid: "Apagar outro gasto junto. Pergunta de confirmação."})
	must(t, err)
	must(t, s.WriteScript(ctx, id, false))
	for flow, after := range map[string]string{meter.Tuskfish: works, meter.Simple: broken} {
		_, err := s.Start(id, flow, before, s.Quota(ctx))
		must(t, err)
		must(t, s.Save(ctx, repo.Dir, before, strings.Join([]string{id, flow, "before"}, "-")))
		must(t, s.Save(ctx, repo.Dir, after, strings.Join([]string{id, flow, "after"}, "-")))
		_, err = s.CloseVersion(id, flow, meter.Finish{Delivered: true, Missing: []string{}, Quota: s.Quota(ctx)})
		must(t, err)
	}
	must(t, s.Examine(ctx, id))
	for _, dir := range []string{"scripts", "results"} {
		files, err := filepath.Glob(filepath.Join(s.Dir, dir, "*.json"))
		must(t, err)
		for _, f := range files {
			text, err := os.ReadFile(f)
			must(t, err)
			t.Log(string(text))
		}
	}
}
