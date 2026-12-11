// Package app runs t10-deploy's commands.
package app

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing/fstest"

	t10deploy "t10-deploy"
	"t10-deploy/internal/catalog"
	"t10-deploy/internal/compose"
	"t10-deploy/internal/config"
	"t10-deploy/internal/fetch"
	"t10-deploy/internal/kube"
	"t10-deploy/internal/plan"
	"t10-deploy/internal/release"
	"t10-deploy/internal/schema"
	"t10-deploy/internal/secrets"
	"t10-deploy/internal/wire"
)

// ExitError ends the command with a code and no further message.
type ExitError int

func (e ExitError) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// Options are the flags of plan, render and up.
type Options struct {
	Config     string
	Out        string
	File       string
	State      string
	Rotate     bool
	PrintStart bool
	Check      bool // render in memory and compare with what's on disk; write nothing
	ModuleDirs []string
	// Catalog and Releases replace the built-in ones, for tests.
	Catalog  []fs.FS
	Releases fs.FS
	// CacheDir holds fetched releases (default ~/.t10/cache); ReleasesURL is where
	// they come from (default T10_RELEASES_URL, else the t10-deploy GitHub releases).
	CacheDir    string
	ReleasesURL string
	Client      *http.Client // for fetches; tests give a TLS test server's
	// Release replaces the config's release, and drops its release_digest: upgrade's preview.
	Release string
}

// Load reads the config and checks it into a plan.
func Load(o Options) (*plan.Plan, error) {
	c, err := config.Load(o.Config)
	if err != nil {
		return nil, err
	}
	if o.Release != "" {
		c.Release, c.ReleaseDigest = o.Release, ""
	}
	return Check(c, o)
}

var (
	builtinOnce sync.Once
	builtin     *catalog.Catalog
	builtinErr  error
)

// Check makes a plan for a config that is already read.
func Check(c *config.Config, o Options) (*plan.Plan, error) {
	dirs := o.Catalog
	extra := append(append([]string{}, c.ModulePaths...), o.ModuleDirs...)
	if dirs == nil && len(extra) == 0 && len(c.ModuleURLs) == 0 {
		// The built-in catalog alone: read once. Plans don't change it.
		builtinOnce.Do(func() { builtin, builtinErr = catalog.Load(t10deploy.Modules()) })
		if builtinErr != nil {
			return nil, builtinErr
		}
		return finish(c, o, builtin)
	}
	if dirs == nil {
		dirs = []fs.FS{t10deploy.Modules()}
	}
	for _, d := range extra {
		if _, err := os.Stat(d); err != nil {
			return nil, fmt.Errorf("module path %s: %w", d, err)
		}
		dirs = append(dirs, catalog.DirFS(d))
	}
	for _, m := range c.ModuleURLs {
		data, _, err := o.cache().Get(m.URL, m.SHA256)
		if err != nil {
			return nil, fmt.Errorf("module_paths: %w", err)
		}
		dirs = append(dirs, urlModule{fstest.MapFS{path.Base(m.URL): {Data: data}}, m.URL})
	}
	cat, err := catalog.Load(dirs...)
	if err != nil {
		return nil, err
	}
	return finish(c, o, cat)
}

// urlModule is a module file fetched by address, named by its URL in errors. It
// has no sibling files, so a module that names files beside it can't come this way.
type urlModule struct {
	fs.FS
	name string
}

func (u urlModule) Name() string { return u.name }

func finish(c *config.Config, o Options, cat *catalog.Catalog) (*plan.Plan, error) {
	rels := o.Releases
	if rels == nil {
		rels = t10deploy.Releases()
	}
	rel, err := release.Resolve(rels, o.cache(), o.releasesURL(), c.Release, c.ReleaseDigest)
	if err != nil {
		return nil, err
	}
	fromBundle := false
	if c.Target == "kubernetes" && c.Expose.Components == "" && rel.Manifests != nil {
		dir, err := o.cache().Bundle(rel.Manifests.URL, rel.Manifests.SHA256)
		if err != nil {
			return nil, fmt.Errorf("release %s: manifests bundle: %w", rel.Name, err)
		}
		c.Expose.Components, fromBundle = dir, true
	}
	p := plan.Make(c, cat, rel)
	if fromBundle {
		missingFromBundle(p)
	}
	return p, nil
}

// missingFromBundle names each module that is on whose manifests the bundle
// doesn't hold, such as a private add-on's: those need expose.kubernetes.components.
func missingFromBundle(p *plan.Plan) {
	c := p.Config
	for _, m := range p.Modules() {
		paths := append(append([]string{}, m.Kubernetes.Resources...), m.Kubernetes.Components...)
		for _, path := range paths {
			if _, err := os.Stat(filepath.Join(c.Expose.Components, path)); err != nil {
				p.AddError("modules.%s: its manifests (%s) aren't in release %s's manifests bundle: set expose.kubernetes.components to a folder that has them", m.ID, path, p.Release.Name)
				break
			}
		}
	}
}

// Modules lists the catalog.
func Modules(w io.Writer, extra []string) error {
	dirs := []fs.FS{t10deploy.Modules()}
	for _, d := range extra {
		dirs = append(dirs, catalog.DirFS(d))
	}
	cat, err := catalog.Load(dirs...)
	if err != nil {
		return err
	}
	for _, id := range cat.IDs() {
		m := cat.Modules[id]
		var svcs []string
		for _, s := range m.ServiceList() {
			svcs = append(svcs, s.Name)
		}
		fmt.Fprintf(w, "%-16s %s\n", id, m.Title)
		fmt.Fprintf(w, "  %s\n", m.Summary)
		if len(svcs) > 0 {
			fmt.Fprintf(w, "  runs:   %s\n", strings.Join(svcs, ", "))
		}
		if needs := m.Needs(); len(needs) > 0 {
			fmt.Fprintf(w, "  needs:  %s\n", strings.Join(needs, ", "))
		}
		var links []string
		for _, l := range m.Links {
			links = append(links, l.With...)
		}
		if links = uniq(links); len(links) > 0 {
			fmt.Fprintf(w, "  links:  %s\n", strings.Join(links, ", "))
		}
		if s := m.SettingList(); len(s) > 0 {
			var names []string
			for _, x := range s {
				names = append(names, x.Name)
			}
			fmt.Fprintf(w, "  settings: %s\n", strings.Join(names, ", "))
		}
	}
	return nil
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// Plan prints what would run and why. It exits 1 when there's an error.
func Plan(w io.Writer, o Options) error {
	p, err := Load(o)
	if err != nil {
		return err
	}
	Print(w, p)
	if !p.OK() {
		return ExitError(1)
	}
	return nil
}

// Print writes a plan for a person.
func Print(w io.Writer, p *plan.Plan) {
	c := p.Config
	fmt.Fprintf(w, "%s: target %s, mode %s, release %s (%s)\n\n", filepath.Base(c.Path), c.Target, c.Mode, p.Release.Name, p.Release.Source)
	if len(p.On) > 0 {
		fmt.Fprintln(w, "Modules:")
		for _, id := range p.On {
			m := p.Catalog.Modules[id]
			fmt.Fprintf(w, "  %-16s %s\n", id, p.Reasons[id])
			var svcs []string
			for _, s := range m.ServiceList() {
				if c.Target == "kubernetes" && s.Kube.Skip {
					continue
				}
				if s.Infra == "postgres" && !c.Infra.Postgres.Internal || s.Infra == "livekit" && !c.Infra.LiveKit.Internal {
					continue
				}
				svcs = append(svcs, s.Name)
			}
			if len(svcs) > 0 {
				fmt.Fprintf(w, "  %-16s runs %s\n", "", strings.Join(svcs, ", "))
			}
		}
		var off []string
		for _, id := range p.Catalog.IDs() {
			if !p.IsOn(id) {
				off = append(off, id)
			}
		}
		if len(off) > 0 {
			fmt.Fprintf(w, "  off: %s\n", strings.Join(off, ", "))
		}
	}
	section := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(w, "\n%s:\n", title)
		for _, l := range lines {
			fmt.Fprintf(w, "  - %s\n", l)
		}
	}
	var notes []string
	notes = append(notes, p.Notes...)
	for _, m := range p.Modules() {
		notes = append(notes, m.Notes...)
	}
	section("Notes", notes)
	section("Warnings", p.Warnings)
	section("Errors", p.Errors)
	if p.OK() {
		fmt.Fprintln(w, "\nOK")
	}
}

// Rendered is what render wrote.
type Rendered struct {
	Plan  *plan.Plan
	Start string // the shell command that starts it
	Dir   string
}

// Render checks, then writes the deployment. Nothing is written when a check fails.
func Render(w io.Writer, o Options) (*Rendered, error) {
	p, err := Load(o)
	if err != nil {
		return nil, err
	}
	return RenderPlan(w, p, o)
}

// RenderPlan writes a checked plan.
func RenderPlan(w io.Writer, p *plan.Plan, o Options) (*Rendered, error) {
	if !p.OK() {
		Print(w, p)
		return nil, ExitError(1)
	}
	c := p.Config
	out, err := outDir(c, o)
	if err != nil {
		return nil, err
	}
	store := secrets.Local()
	state := o.State
	if state == "" {
		home, _ := os.UserHomeDir()
		state = filepath.Join(home, ".t10", c.Name)
	}
	if c.Mode == "production" {
		var err error
		store, err = secrets.Open(state, o.Rotate)
		if err != nil {
			return nil, err
		}
	}
	filesRel := "./config/" + c.Name
	r := &Rendered{Plan: p, Dir: out}
	switch c.Target {
	case "compose":
		file := o.File
		if file == "" {
			file = "compose.yml"
		}
		wi := wire.New(p, store, filesRel)
		wi.StateDir = state
		res, err := compose.Render(wi, compose.Options{OutDir: out, File: file, StateDir: state, Command: renderCommand(c, o, out, file)})
		if err != nil {
			return nil, err
		}
		if o.Check {
			return r, compareCompose(w, res, c, o)
		}
		if err := store.Save(); err != nil {
			return nil, err
		}
		if err := compose.Write(res, c.Dir); err != nil {
			return nil, err
		}
		r.Start = "docker compose -f " + shellQuote(res.ComposePath) + " up -d --wait"
		fmt.Fprintf(w, "wrote %s and %d files beside it\n", rel(res.ComposePath), len(res.Files))
	case "kubernetes":
		wi := wire.New(p, store, "files")
		wi.StateDir = state
		res, err := kube.Render(wi, kube.Options{OutDir: out, StateDir: state})
		if err != nil {
			return nil, err
		}
		if err := store.Save(); err != nil {
			return nil, err
		}
		if err := kube.Write(res); err != nil {
			return nil, err
		}
		r.Start = kube.StartCommand(out)
		fmt.Fprintf(w, "wrote %s\n", rel(filepath.Join(out, "kustomization.yaml")))
	}
	if o.PrintStart {
		fmt.Fprintf(w, "start: %s\n", r.Start)
	}
	return r, nil
}

// compareCompose reports each rendered file that differs from the one on disk.
func compareCompose(w io.Writer, res *compose.Result, c *config.Config, o Options) error {
	files := map[string][]byte{res.ComposePath: res.Compose}
	for _, f := range res.Files {
		files[filepath.Join(filepath.Dir(res.ComposePath), f.Name)] = f.Data
	}
	var stale []string
	for _, p := range SortedKeys(files) {
		have, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(have, files[p]) {
			stale = append(stale, rel(p))
		}
	}
	if len(stale) > 0 {
		fmt.Fprintf(w, "out of date: %s\nedit %s, not these, then: %s\n", strings.Join(stale, ", "), filepath.Base(c.Path), renderCommand(c, o, filepath.Dir(res.ComposePath), filepath.Base(res.ComposePath)))
		return ExitError(1)
	}
	fmt.Fprintf(w, "%s is current\n", rel(res.ComposePath))
	return nil
}

func renderCommand(c *config.Config, o Options, out, file string) string {
	parts := []string{"./t10 render", filepath.Base(c.Path)}
	if o.Out != "" {
		r, err := filepath.Rel(c.Dir, out)
		if err == nil {
			parts = append(parts, "--out", r)
		}
	}
	if file != "compose.yml" {
		parts = append(parts, "--file", file)
	}
	return strings.Join(parts, " ")
}

func rel(p string) string {
	wd, err := os.Getwd()
	if err != nil {
		return p
	}
	if r, err := filepath.Rel(wd, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

// Up renders, then starts the output with the target's own tool.
func Up(stdout, stderr io.Writer, o Options) error {
	r, err := Render(stdout, o)
	if err != nil {
		return err
	}
	return Start(stdout, stderr, r.Start)
}

// Start runs a start command with sh.
func Start(stdout, stderr io.Writer, start string) error {
	cmd := exec.Command("sh", "-c", start)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// SortedKeys is a helper for callers listing maps.
func SortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// outDir is where render writes: --out, or .t10 beside the config (.t10/k8s on a cluster).
func outDir(c *config.Config, o Options) (string, error) {
	out := o.Out
	if out == "" {
		out = filepath.Join(c.Dir, ".t10")
		if c.Target == "kubernetes" {
			out = filepath.Join(out, "k8s")
		}
		return out, nil
	}
	if !filepath.IsAbs(out) {
		return filepath.Abs(out)
	}
	return out, nil
}

func (o Options) cache() *fetch.Cache {
	dir := o.CacheDir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".t10", "cache")
	}
	return &fetch.Cache{Dir: dir, Client: o.Client}
}

func (o Options) releasesURL() string {
	if o.ReleasesURL != "" {
		return o.ReleasesURL
	}
	if u := os.Getenv("T10_RELEASES_URL"); u != "" {
		return u
	}
	return release.DefaultURL
}

// Schema prints the JSON Schema of t10.yaml ("config", the default) or of a module file ("module").
func Schema(w io.Writer, args []string) error {
	which := "config"
	if len(args) > 0 {
		which = args[0]
	}
	var v map[string]any
	switch which {
	case "config":
		cat, err := catalog.Load(t10deploy.Modules())
		if err != nil {
			return err
		}
		v = schema.Config(cat)
	case "module":
		v = schema.Module()
	default:
		return fmt.Errorf("schema: want config or module, not %q", which)
	}
	b, err := schema.JSON(v)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
