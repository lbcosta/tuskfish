// Package cli holds the commands the maintainer types.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/doctor"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
)

const usageText = `tuskfish: leva uma feature do pedido até o PR.

  tuskfish init            cria os arquivos do tuskfish no projeto
  tuskfish login claude    entra com a sua assinatura do Claude
  tuskfish login gemini    entra com a sua conta do Gemini
  tuskfish doctor          confere o projeto, o ambiente e o isolamento

  tuskfish chat constitution   entrevista que escreve a constituição do projeto
  tuskfish chat                começa uma feature e abre a entrevista da spec
  tuskfish chat 001            volta à entrevista da feature 001
  tuskfish check 001           confere a spec e pede a leitura do Gemini
  tuskfish approve 001         aprova a spec, ou o plano, e segue o trabalho
  tuskfish run 001             leva a feature adiante, ou retoma de onde parou

Só para features medidas:
  tuskfish chat -meter 07          liga a feature ao pedido 07 do medidor
  tuskfish check -skip-review 001  pula a leitura do Gemini, se o sorteio mandou
`

// CLI runs the commands.
type CLI struct {
	Ask    *ask.Terminal
	Out    io.Writer
	Docker sandbox.Docker
}

type command func(*CLI, context.Context, []string) error

var commands = map[string]command{
	"init": (*CLI).init, "login": (*CLI).login, "doctor": (*CLI).doctor,
	"chat": (*CLI).chat, "check": (*CLI).check, "approve": (*CLI).approve, "run": (*CLI).run,
}

// Run runs one command.
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		c.say("%s", usageText)
		return nil
	}
	if args[0] == "version" {
		c.say("%s\n", version())
		return nil
	}
	run, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("não conheço o comando %q\n\n%s", args[0], usageText)
	}
	return run(c, ctx, args[1:])
}

func (c *CLI) say(format string, args ...any) { _, _ = fmt.Fprintf(c.Out, format, args...) }

func (c *CLI) init(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	owner, _, err := repo.GitHub(ctx)
	if err != nil {
		return err
	}
	created, kept, err := scaffold.Write(repo.Dir, scaffold.Project, scaffold.Values{Maintainer: owner})
	for _, f := range created {
		c.say("criado   %s\n", f)
	}
	for _, f := range kept {
		c.say("mantido  %s, que já existia\n", f)
	}
	if err != nil {
		return err
	}
	c.say("\nFalta você:\n1. Conferir o %s e escolher os modelos do Gemini\n2. Rodar: tuskfish chat constitution\n3. Rodar: tuskfish doctor\n4. Enviar tudo para a main\n", config.File)
	return nil
}

func (c *CLI) doctor(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	store, err := logins()
	if err != nil {
		return err
	}
	return doctor.Doctor{Repo: repo, Docker: c.Docker, Logins: store, Out: c.Out}.Run(ctx)
}

func logins() (login.Store, error) {
	dirs, err := config.UserDirs()
	return login.Store{Dir: dirs.Logins}, err
}

func (c *CLI) login(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("diga qual login: tuskfish login claude, ou tuskfish login gemini")
	}
	store, err := logins()
	if err != nil {
		return err
	}
	if err := c.Docker.EnsureNetwork(ctx); err != nil {
		return err
	}
	switch args[0] {
	case "claude":
		return c.loginClaude(ctx, store)
	case "gemini":
		return c.loginGemini(ctx, store)
	}
	return fmt.Errorf("não conheço o login %q", args[0])
}

func (c *CLI) loginClaude(ctx context.Context, store login.Store) error {
	image, err := c.Docker.Image(ctx, sandbox.Claude)
	if err != nil {
		return err
	}
	c.say("Abra o endereço que vai aparecer, entre com a sua conta e siga as instruções.\nNo fim, o Claude mostra uma chave que começa com sk-ant-oat. Copie a chave.\n\n")
	if err := c.interactive(ctx, sandbox.Box{Image: image, Command: []string{"claude", "setup-token"}}); err != nil {
		return err
	}
	token, err := c.secret("\nCole a chave aqui. Ela não aparece na tela.")
	if err != nil {
		return err
	}
	if err := store.SaveClaude(token); err != nil {
		return err
	}
	c.say("Login do Claude guardado. Vale por um ano.\n")
	return nil
}

func (c *CLI) loginGemini(ctx context.Context, store login.Store) error {
	image, err := c.Docker.Image(ctx, sandbox.Gemini)
	if err != nil {
		return err
	}
	home, err := store.GeminiHome()
	if err != nil {
		return err
	}
	c.say("O Antigravity vai abrir. Entre com a sua conta do Google e depois saia com /exit.\n\n")
	box := sandbox.Box{Image: image, Command: []string{"agy"}, Mounts: []sandbox.Mount{{Host: home, Path: sandbox.Home}}}
	if err := c.interactive(ctx, box); err != nil {
		return err
	}
	if _, err := store.Gemini(); err != nil {
		return errors.New("o login do Gemini não foi concluído")
	}
	c.say("Login do Gemini guardado.\n")
	return nil
}

// interactive gives the container this terminal.
func (c *CLI) interactive(ctx context.Context, b sandbox.Box) error {
	b.Net, b.Terminal = sandbox.Agents, true
	b.Stdin, b.Stdout, b.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Docker.Run(ctx, b)
}

// secret reads an answer without showing it.
func (c *CLI) secret(question string) (string, error) {
	stty := func(arg string) error {
		cmd := exec.Command("stty", arg)
		cmd.Stdin = os.Stdin
		return cmd.Run()
	}
	if stty("-echo") == nil {
		defer func() { _ = stty("echo") }()
	}
	return c.Ask.Text(question)
}
