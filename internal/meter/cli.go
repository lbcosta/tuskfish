package meter

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/telemetry"
)

const usageText = `meter: registra erros e custo por feature, com e sem o tuskfish.

  meter init                          cria a pasta das medições e congela a tabela de preços
  meter request [-phase F] [-small]   preenche o pedido original e dá um número a ele
  meter change 07                     registra um pedido novo ligado ao 07
  meter order tiebreak                sorteia a ordem das 6 features do desempate
  meter message 07                    mostra a primeira mensagem do fluxo simples
  meter start 07 FLUXO -repo PASTA    abre uma versão da feature
  meter correction 07 FLUXO           registra uma correção pedida com o PR aberto
  meter finish 07 FLUXO -repo PASTA   fecha a versão no merge ou na desistência
  meter status                        mostra o que está aberto, sem comparar os fluxos
  meter collect -listen :4318         recebe a telemetria do Claude Code

FLUXO é tuskfish ou simple. A pasta das medições vem de METER_DIR ou fica em ~/.local/share/tuskfish-meter.
`

// CLI runs the commands of the meter.
type CLI struct {
	Dir string
	Ask *ask.Terminal
	Out io.Writer
	// SkipPackage is for tests without Docker.
	SkipPackage bool
}

type command func(*CLI, context.Context, []string) error

var commands = map[string]command{
	"init": (*CLI).init, "request": (*CLI).request, "change": (*CLI).change, "order": (*CLI).order,
	"message": (*CLI).message, "start": (*CLI).start, "correction": (*CLI).correction,
	"finish": (*CLI).finish, "status": (*CLI).status, "collect": (*CLI).collect,
}

// DefaultDir is where the measurements live unless METER_DIR says otherwise.
func DefaultDir() (string, error) {
	if d := os.Getenv("METER_DIR"); d != "" {
		return filepath.Abs(d)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "tuskfish-meter"), err
}

// Run executes one command.
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 || commands[args[0]] == nil {
		c.say("%s", usageText)
		if len(args) == 0 || args[0] == "help" {
			return nil
		}
		return fmt.Errorf("comando desconhecido: %s", args[0])
	}
	return commands[args[0]](c, ctx, args[1:])
}

func (c *CLI) say(format string, a ...any) { _, _ = fmt.Fprintf(c.Out, format, a...) }

func positional(args []string, names ...string) ([]string, []string, error) {
	if len(args) < len(names) {
		return nil, nil, fmt.Errorf("faltou informar: %s", strings.Join(names[len(args):], ", "))
	}
	return args[:len(names)], args[len(names):], nil
}

func (c *CLI) init(context.Context, []string) error {
	if _, err := Create(c.Dir); err != nil {
		return err
	}
	c.say("Pasta das medições criada em %s. A tabela de preços está congelada.\n", c.Dir)
	return nil
}

func (c *CLI) request(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("request", flag.ContinueOnError)
	phase := fs.String("phase", App, "pilot, app, tiebreak ou extra")
	small := fs.Bool("small", false, "texto, estilo ou outra mudança pequena")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	c.say("Preencha como se ninguém fosse perguntar nada depois.\n")
	r := Request{Phase: *phase, Small: *small}
	for _, q := range []struct {
		text string
		to   *string
	}{{"O que quero", &r.Want}, {"Para que serve", &r.Purpose}, {"Como sei que ficou pronto", &r.Done}, {"O que não quero", &r.Avoid}} {
		if *q.to, err = c.Ask.Paragraph(q.text); err != nil {
			return err
		}
	}
	id, err := s.AddRequest(r)
	if err != nil {
		return err
	}
	c.say("Pedido %s guardado. Ele não muda mais.\n", id)
	return nil
}

func (c *CLI) change(_ context.Context, args []string) error {
	pos, _, err := positional(args, "número da feature")
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	var n Change
	if n.Text, err = c.Ask.Paragraph("O pedido novo"); err != nil {
		return err
	}
	when, err := c.Ask.Choice("Quando ele surgiu?", "na entrevista ou no plano", "com o PR aberto", "depois do merge")
	if err != nil {
		return err
	}
	n.When = []string{DuringPlan, DuringPR, AfterMerge}[when]
	contradicts, err := c.Ask.Yes("Ele contradiz alguma frase do pedido original?")
	if err != nil {
		return err
	}
	if contradicts {
		if n.Contradicts, err = c.Ask.Text("Copie a frase do pedido original"); err != nil {
			return err
		}
	}
	id, err := s.AddChange(pos[0], n)
	if err != nil {
		return err
	}
	c.say("Pedido novo %s guardado. A segunda versão vai recebê-lo no mesmo momento.\n", id)
	return nil
}

func (c *CLI) order(_ context.Context, args []string) error {
	pos, _, err := positional(args, "fase (tiebreak ou extra)")
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	id, err := s.DrawOrder(pos[0])
	if err != nil {
		return err
	}
	c.say("O tuskfish vai primeiro só na feature %s. Nas outras 5, o fluxo simples vai primeiro.\n", id)
	return nil
}

func (c *CLI) message(_ context.Context, args []string) error {
	pos, _, err := positional(args, "número da feature")
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	f, err := st.feature(pos[0])
	if err != nil {
		return err
	}
	c.say("%s", Message(f))
	return nil
}

type versionArgs struct{ feature, flow, repo, commit string }

func parseVersion(name string, args []string) (versionArgs, error) {
	pos, rest, err := positional(args, "número da feature", "fluxo (tuskfish ou simple)")
	if err != nil {
		return versionArgs{}, err
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	repo := fs.String("repo", ".", "pasta do app")
	commit := fs.String("commit", "HEAD", "commit da versão")
	if err := fs.Parse(rest); err != nil {
		return versionArgs{}, err
	}
	return versionArgs{pos[0], pos[1], *repo, *commit}, checkFlow(pos[1])
}

// pack saves a version and proves that it opens from scratch.
func (c *CLI) pack(ctx context.Context, s *Store, v versionArgs, moment string) error {
	if c.SkipPackage {
		return nil
	}
	name := strings.Join([]string{v.feature, v.flow, moment}, "-")
	c.say("Guardando o pacote %s e abrindo do zero, sem internet...\n", name)
	if err := s.Save(ctx, v.repo, v.commit, name); err != nil {
		return c.setAside(s, name, err)
	}
	i, err := s.OpenPackage(ctx, name, false)
	if err != nil {
		return c.setAside(s, name, err)
	}
	i.Close()
	return nil
}

// setAside renames a package that failed, so the next try starts clean and
// nothing is lost.
func (c *CLI) setAside(s *Store, name string, cause error) error {
	from := s.path("packages", name)
	if err := os.Rename(from, from+"-failed-"+s.Now().Format("20060102T150405")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(cause, err)
	}
	return cause
}

func (c *CLI) start(ctx context.Context, args []string) error {
	v, err := parseVersion("start", args)
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	f, err := s.Start(v.feature, v.flow, v.commit)
	if err != nil {
		return err
	}
	if err := c.pack(ctx, s, v, "before"); err != nil {
		c.say("AVISO: a versão foi aberta, mas o pacote de antes falhou. A conferência de funções antigas vai precisar dele.\n")
		return err
	}
	c.say("Versão %s da feature %s aberta.\n", v.flow, v.feature)
	if f.Flows[other(v.flow)] != nil {
		c.say("Esta é a segunda versão: não mostre ao agente o código, a spec, o plano nem o PR da primeira.\n")
		for _, ch := range f.Changes {
			c.say("Pedido novo %s, a entregar em %q: %s\n", ch.ID, ch.When, ch.Text)
		}
	}
	return nil
}

func (c *CLI) correction(_ context.Context, args []string) error {
	v, err := parseVersion("correction", args)
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	if _, _, err := s.open(v.feature, v.flow); err != nil {
		return err
	}
	var k Correction
	if k.Text, err = c.Ask.Paragraph("O que você pediu para mudar"); err != nil {
		return err
	}
	class, err := c.Ask.Choice("Dá para apontar a frase do pedido que o resultado descumpre?", "sim, é retrabalho", "não, é pedido novo", "não sei")
	if err != nil {
		return err
	}
	k.Class = []string{"rework", "new", "unknown"}[class]
	if err := s.AddCorrection(v.feature, v.flow, k); err != nil {
		return err
	}
	c.say("Correção anotada.\n")
	if k.Class == "new" {
		c.say("Registre também o pedido novo, para a outra versão recebê-lo: meter change %s\n", v.feature)
	}
	return nil
}

func (c *CLI) askFinish(f *Finish) error {
	i, err := c.Ask.Choice("Como esta versão terminou?", "com merge", "parou sem merge")
	if err != nil {
		return err
	}
	f.Delivered = i == 0
	if !f.Delivered {
		if f.Reason, err = c.Ask.Text("Por que parou?"); err != nil {
			return err
		}
	}
	missing, err := c.Ask.Paragraph(`O que falta para usar a função hoje? Uma coisa por linha, "nada" ou "não sei"`)
	if err != nil {
		return err
	}
	switch strings.ToLower(missing) {
	case "nada":
		f.Missing = []string{}
	case "não sei", "nao sei":
	default:
		f.Missing = strings.Split(missing, "\n")
	}
	return nil
}

func (c *CLI) finish(ctx context.Context, args []string) error {
	v, err := parseVersion("finish", args)
	if err != nil {
		return err
	}
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	if _, _, err := s.open(v.feature, v.flow); err != nil {
		return err
	}
	fin := Finish{Commit: v.commit}
	if err := c.askFinish(&fin); err != nil {
		return err
	}
	if err := c.pack(ctx, s, v, "after"); err != nil {
		if fin.Delivered {
			return fmt.Errorf("a versão continua aberta até o pacote abrir: %w", err)
		}
		c.say("O app desta versão não abre: valem 10 erros no roteiro. %v\n", err)
		fin.Reason += " (o app não abre)"
	}
	u, err := s.CloseVersion(v.feature, v.flow, fin)
	if err != nil {
		return err
	}
	c.say("Versão %s da feature %s fechada.\n", v.flow, v.feature)
	if u.USD == nil {
		c.say("AVISO: o custo ficou em branco, porque falta dado: %s\n", u.Problem)
	}
	c.say("Modelos usados: %s\n", strings.Join(u.Models, "; "))
	return nil
}

func (c *CLI) status(context.Context, []string) error {
	s, err := Open(c.Dir)
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	c.say("Registro íntegro. %d pedidos.\n", len(st.Order))
	for _, id := range st.Order {
		f := st.Features[id]
		c.say("%s  %-8s  %s\n", id, f.Request.Phase, describe(f))
	}
	for _, w := range Expensive(st) {
		c.say("AVISO: %s custou mais de 3 vezes o comum do próprio fluxo.\n", w)
	}
	return nil
}

func describe(f *Feature) string {
	var parts []string
	for _, flow := range []string{Tuskfish, Simple} {
		v, state := f.Flows[flow], "por fazer"
		switch {
		case v != nil && v.Finished == nil:
			state = "aberta"
		case v != nil && v.Finish.Usage.USD == nil:
			state = "pronta, sem custo"
		case v != nil:
			state = "pronta"
		}
		parts = append(parts, flow+": "+state)
	}
	return strings.Join(parts, "  ")
}

func (c *CLI) collect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("collect", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:4318", "endereço")
	out := fs.String("out", filepath.Join(c.Dir, "telemetry.jsonl"), "arquivo")
	if err := fs.Parse(args); err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // every write is checked by the collector
	srv := &http.Server{Addr: *listen, Handler: &telemetry.Collector{Out: f}, ReadHeaderTimeout: 10 * time.Second}
	context.AfterFunc(ctx, func() { _ = srv.Close() })
	c.say("Recebendo telemetria em %s\n", *listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Commands lists the command names, for tests and completion.
func Commands() []string {
	var out []string
	for name := range commands {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
