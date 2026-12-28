package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func tempDir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "tuskfish-work-")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

type specGaps struct {
	Blockers     []specGap `json:"blockers"`
	Observations []string  `json:"observations"`
}

type specGap struct {
	Criterion  string `json:"criterion" doc:"ID, such as AC-01"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
}

// Check reviews the spec: first by script, then by a reviewer that never saw
// the interview. skipReview is for the features drawn to go without it.
func (f *Flow) Check(ctx context.Context, skipReview bool) error {
	s, hash, err := f.spec()
	if err != nil {
		return err
	}
	if hash == f.Feature.ApprovedSpec {
		f.say("Esta versão da spec já foi aprovada.")
		return nil
	}
	if err := f.checkSpec(s, hash); err != nil {
		return err
	}
	if err := f.review(ctx, hash, skipReview); err != nil {
		return err
	}
	return f.reviewed()
}

func (f *Flow) review(ctx context.Context, hash string, skip bool) error {
	r := f.Feature.SpecReview
	switch {
	case skip:
		f.Feature.SpecReview = &feature.Review{Hash: hash, Skipped: true}
		return f.Feature.Record("spec-review", f.Feature.SpecReview)
	case r != nil && r.Hash == hash && !r.Skipped:
		// Nothing changed since the last reading.
	case f.Feature.SpecRounds >= f.Config.Goldfish.MaxRounds:
		f.outOfRounds(hash)
	default:
		return f.reviewSpec(ctx, hash)
	}
	return nil
}

func (f *Flow) checkSpec(s spec.Spec, hash string) error {
	problems := s.Problems(f.Config.Spec.MaxCriteria)
	if err := f.Feature.Record("spec-check", map[string]any{"hash": hash, "problems": problems, "criteria": len(s.Criteria)}); err != nil {
		return err
	}
	if len(problems) > 0 {
		return f.stop("chat", "A spec não passou na conferência:\n- %s", strings.Join(problems, "\n- "))
	}
	f.say("Conferência da spec: %d critérios, tudo certo.", len(s.Criteria))
	return nil
}

// outOfRounds keeps the last blockers and hands the decision to the maintainer.
func (f *Flow) outOfRounds(hash string) {
	f.say("O Gemini já leu esta spec %d vezes, o limite do workflow.yaml. Não vou chamar de novo: a decisão é sua.", f.Feature.SpecRounds)
	last := feature.Review{Hash: hash}
	if r := f.Feature.SpecReview; r != nil {
		last.Blockers, last.Observations = r.Blockers, r.Observations
	}
	f.Feature.SpecReview = &last
}

func (f *Flow) reviewSpec(ctx context.Context, hash string) error {
	dir, remove, err := f.copy(ctx, f.goldfishSees())
	if err != nil {
		return err
	}
	defer remove()
	text, err := workspace.Read(f.Feature.Tree, f.Feature.Spec())
	if err != nil {
		return err
	}
	if err := workspace.Write(dir, f.Feature.Spec(), text); err != nil {
		return err
	}
	f.say("O Gemini está lendo a spec, sem ter visto a entrevista...")
	request := "Review the spec in " + f.Feature.Spec() + ".\n\n" + prompt("blocking.md")
	got, _, err := agent.Ask[specGaps](ctx, f.Agents, f.session("goldfish-spec", "goldfish-spec", dir, request))
	if err != nil {
		return err
	}
	r := feature.Review{Hash: hash, Observations: got.Observations}
	for _, b := range got.Blockers {
		r.Blockers = append(r.Blockers, fmt.Sprintf("%s: %s Sugestão: %s", b.Criterion, b.Problem, b.Suggestion))
	}
	f.Feature.SpecReview = &r
	f.Feature.SpecRounds++
	return f.Feature.Record("spec-review", r)
}

// reviewed shows the review, leaves it where the interview can read it, and
// says what comes next.
func (f *Flow) reviewed() error {
	r := f.Feature.SpecReview
	if err := f.Feature.Save(); err != nil {
		return err
	}
	if err := f.writeReview(*r); err != nil {
		return err
	}
	if r.Skipped {
		f.say("Leitura do Gemini desligada nesta feature, pelo sorteio.")
	}
	for _, o := range r.Observations {
		f.say("Observação: %s", o)
	}
	if len(r.Blockers) > 0 && f.Feature.SpecRounds < f.Config.Goldfish.MaxRounds {
		return f.stop("chat", "O Gemini achou %d lacuna(s):\n- %s\nA conversa vai receber esta lista.", len(r.Blockers), strings.Join(r.Blockers, "\n- "))
	}
	for _, b := range r.Blockers {
		f.say("Lacuna em aberto: %s", b)
	}
	f.say("\nSua vez: leia a spec em %s\nSe estiver certa: tuskfish approve %s", f.path(f.Feature.Spec()), f.Feature.ID)
	return nil
}

// ReviewDir is mounted in the interview's container.
func ReviewDir(f *feature.Feature) string { return filepath.Join(f.Dir, "review") }

func (f *Flow) writeReview(r feature.Review) error {
	if err := os.MkdirAll(ReviewDir(f.Feature), 0o700); err != nil {
		return err
	}
	text := "# Revisão da spec\n\n## Lacunas\n\n" + bullets(r.Blockers) + "\n## Observações\n\n" + bullets(r.Observations)
	return workspace.Write(ReviewDir(f.Feature), "spec.md", text)
}

func bullets(lines []string) string {
	if len(lines) == 0 {
		return "Nenhuma.\n"
	}
	return "- " + strings.Join(lines, "\n- ") + "\n"
}

// Approve records the maintainer's approval of whatever waits for it: the
// spec first, then the plan.
func (f *Flow) Approve(ctx context.Context) error {
	s, hash, err := f.spec()
	if err != nil {
		return err
	}
	if hash == f.Feature.ApprovedSpec {
		return f.approvePlan()
	}
	r := f.Feature.SpecReview
	if r == nil || r.Hash != hash {
		return f.stop("check", "Esta versão da spec ainda não passou na conferência.")
	}
	question := "Você leu a spec e aprova?"
	if len(r.Blockers) > 0 {
		question = fmt.Sprintf("A spec ainda tem %d lacuna(s) apontada(s) pelo Gemini. Aprova mesmo assim?", len(r.Blockers))
	}
	f.say("Feature %s: %s, com %d critérios.\n%s", f.Feature.ID, s.Title, len(s.Criteria), f.path(f.Feature.Spec()))
	yes, err := f.Ask.Yes(question)
	if err != nil || !yes {
		return or(err, f.stop("chat", "Spec não aprovada."))
	}
	return f.specApproved(ctx, hash)
}

func or(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func (f *Flow) specApproved(ctx context.Context, hash string) error {
	files, err := f.specFiles()
	if err != nil {
		return err
	}
	// The approval is of the text read above, not of one changed meanwhile.
	if now, err := workspace.Hash(f.Feature.Tree, files); err != nil || now != hash {
		return or(err, f.stop("check", "A spec mudou enquanto você aprovava."))
	}
	again := f.Feature.ApprovedSpec != ""
	if err := f.commit(ctx, "docs: add the spec of feature "+f.Feature.ID, files...); err != nil {
		return err
	}
	f.Feature.ApprovedSpec, f.Feature.SpecRounds = hash, 0
	if err := f.Feature.Record("approval", map[string]any{"what": "spec", "hash": hash, "again": again, "open_blockers": len(f.Feature.SpecReview.Blockers)}); err != nil {
		return err
	}
	return f.Feature.Save()
}

// commit refuses to work on top of commits that tuskfish did not make.
func (f *Flow) commit(ctx context.Context, message string, files ...string) error {
	if err := f.intact(ctx); err != nil {
		return err
	}
	head, err := f.Feature.Repo().Commit(ctx, message, files...)
	if err != nil {
		return err
	}
	f.Feature.Head = head
	return f.Feature.Save()
}

func (f *Flow) intact(ctx context.Context) error {
	head, err := f.Feature.Repo().Git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != f.Feature.Head {
		return f.stop("run", "A branch %s tem um commit que o tuskfish não fez (%s). Tire esse commit antes de seguir.", f.Feature.Branch, head[:8])
	}
	return nil
}

// clean refuses files that changed outside a commit of tuskfish.
func (f *Flow) clean(ctx context.Context) error {
	status, err := f.Feature.Repo().Git(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if status != "" {
		lines := strings.Split(status, "\n")
		return f.stop("run", "Há mudança fora do tuskfish em %s:\n%s", f.Feature.Tree, strings.Join(lines[:min(len(lines), 10)], "\n"))
	}
	return nil
}
