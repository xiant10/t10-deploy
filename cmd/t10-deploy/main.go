// Command t10-deploy turns a t10.yaml into a deployment: it checks the config
// against the module catalog, writes Compose or Kustomize output, and starts it.
//
//	t10-deploy plan    [-f t10.yaml]                 check, and show what would run and why
//	t10-deploy render  [-f t10.yaml] [--out DIR]     check, then write the deployment
//	t10-deploy up      [-f t10.yaml]                 render, then start it
//	t10-deploy modules                               list the catalog
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"t10-deploy/internal/app"
)

const usage = `t10-deploy: a t10 deployment from one config file.

  plan     check the config and show what would run and why; starts nothing
  render   check, then write the deployment under .t10/ (or --out)
  up       render, then start it with docker compose or kubectl
  modules  list the module catalog
  version  print this build's version

Flags for plan, render and up:
  -f FILE          the config (default t10.yaml)
  --out DIR        where render writes (default .t10 beside the config)
  --file NAME      compose: the Compose file's name (default compose.yml)
  --state DIR      where production secrets live (default ~/.t10/<name>)
  --rotate         production: make new secrets, discarding the old ones
  --modules DIR    more module files, as module_paths in the config (repeatable)
  --print-start    render: print the command that starts the output, for the ./t10 wrapper
  --check          render, compose: compare with the files on disk and fail on a difference; write nothing
`

var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		var exit app.ExitError
		if errors.As(err, &exit) {
			os.Exit(int(exit))
		}
		fmt.Fprintln(os.Stderr, "t10-deploy:", err)
		os.Exit(1)
	}
}

type multi []string

func (m *multi) String() string     { return fmt.Sprint(*m) }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return app.ExitError(2)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "modules":
		fs := flag.NewFlagSet("modules", flag.ContinueOnError)
		var dirs multi
		fs.Var(&dirs, "modules", "more module files")
		doc := fs.Bool("doc", false, "write docs/modules.md's text")
		if err := fs.Parse(rest); err != nil {
			return app.ExitError(2)
		}
		if *doc {
			return app.ModulesDoc(stdout)
		}
		return app.Modules(stdout, dirs)
	case "plan", "render", "up":
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", cmd, usage)
		return app.ExitError(2)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	o := app.Options{}
	var dirs multi
	fs.StringVar(&o.Config, "f", "t10.yaml", "the config")
	fs.StringVar(&o.Out, "out", "", "where render writes")
	fs.StringVar(&o.File, "file", "", "the Compose file's name")
	fs.StringVar(&o.State, "state", "", "where production secrets live")
	fs.BoolVar(&o.Rotate, "rotate", false, "make new secrets")
	fs.BoolVar(&o.PrintStart, "print-start", false, "print the start command")
	fs.BoolVar(&o.Check, "check", false, "compare with the files on disk; write nothing")
	fs.Var(&dirs, "modules", "more module files")
	// The config may come before or after the flags.
	var positional []string
	for {
		if err := fs.Parse(rest); err != nil {
			return app.ExitError(2)
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(positional) == 1 {
		o.Config = positional[0]
	} else if len(positional) > 1 {
		return fmt.Errorf("one config at a time")
	}
	o.ModuleDirs = dirs
	switch cmd {
	case "plan":
		return app.Plan(stdout, o)
	case "render":
		_, err := app.Render(stdout, o)
		return err
	default:
		return app.Up(stdout, stderr, o)
	}
}
