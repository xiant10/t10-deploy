package app

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	t10deploy "t10-deploy"
	"t10-deploy/internal/catalog"
	"t10-deploy/internal/release"
)

// InitOptions are init's flags. With Yes, nothing is asked and the flags (or
// their defaults) decide.
type InitOptions struct {
	Config  string   // the file to write (default t10.yaml)
	Profile string   // light, or a profile some module file names
	Target  string   // compose (default) or kubernetes
	Also    []string // modules to turn on besides the profile's
	Yes     bool
	In      io.Reader
	Out     io.Writer
	// Releases replaces the built-in releases, for tests.
	Releases fs.FS
}

// lightProfile is the profile of core alone; the others come from the module files.
const lightProfile = "light"

// Init writes a commented t10.yaml for a profile, and refuses to overwrite one.
func Init(o InitOptions) error {
	path := o.Config
	if path == "" {
		path = "t10.yaml"
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists: init doesn't overwrite it", path)
	}
	cat, err := catalog.Load(t10deploy.Modules())
	if err != nil {
		return err
	}
	profiles := profileNames(cat)
	in := bufio.NewReader(o.In)
	ask := func(question, def string) string {
		if o.Yes || o.In == nil {
			return def
		}
		fmt.Fprintf(o.Out, "%s [%s] ", question, def)
		line, _ := in.ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
		return def
	}

	profile := o.Profile
	if profile == "" {
		profile = ask("Profile ("+strings.Join(profiles, ", ")+")?", lightProfile)
	}
	if !contains(profiles, profile) {
		return fmt.Errorf("profile %q: choose one of %s", profile, strings.Join(profiles, ", "))
	}
	target := o.Target
	if target == "" {
		target = ask("Target (compose, kubernetes)?", "compose")
	}
	if target != "compose" && target != "kubernetes" {
		return fmt.Errorf("target %q: choose compose or kubernetes", target)
	}

	on := map[string]bool{}
	for _, m := range cat.Modules {
		if contains(m.Profiles, profile) {
			on[m.ID] = true
		}
	}
	also := o.Also
	if len(also) == 0 && !o.Yes && o.In != nil {
		fmt.Fprintln(o.Out, "More modules you can turn on:")
		for _, id := range cat.IDs() {
			if id != catalog.Core && !on[id] {
				fmt.Fprintf(o.Out, "  %-16s %s\n", id, cat.Modules[id].Title)
			}
		}
		if line := ask("Turn on (names separated by commas, or none)?", "none"); line != "none" {
			for _, n := range strings.Split(line, ",") {
				if n = strings.TrimSpace(n); n != "" {
					also = append(also, n)
				}
			}
		}
	}
	for _, id := range also {
		if _, ok := cat.Modules[id]; !ok {
			return fmt.Errorf("module %q: not in the catalog (%s)", id, strings.Join(cat.IDs(), ", "))
		}
		on[id] = true
	}

	rels := o.Releases
	if rels == nil {
		rels = t10deploy.Releases()
	}
	names := release.List(rels)
	if len(names) == 0 {
		return fmt.Errorf("no release to name")
	}
	data := initFile(cat, on, profile, target, names[len(names)-1], projectName(path))
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		return err
	}
	// What was written must be accepted.
	if _, err := Load(Options{Config: path, Releases: rels}); err != nil {
		os.Remove(path)
		return fmt.Errorf("the config init would write doesn't check: %w", err)
	}
	fmt.Fprintf(o.Out, "wrote %s (profile %s, %s)\nnext: t10-deploy plan, then t10-deploy up\n", path, profile, target)
	return nil
}

func initFile(cat *catalog.Catalog, on map[string]bool, profile, target, rel, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by `t10-deploy init`: profile %s. Edit it, then:\n#   t10-deploy plan     what would run and why; starts nothing\n#   t10-deploy up       writes the deployment and starts it\n#\n", profile)
	b.WriteString("# Keys and other secrets never go in this file: write ${NAME} and set NAME in .env.\n")
	fmt.Fprintf(&b, "# Every module and setting: docs/modules.md in t10-deploy.\nname: %s\ntarget: %s\nrelease: %s\n\nmodules:\n", name, target, rel)
	ids := cat.IDs()
	sort.SliceStable(ids, func(i, j int) bool { return cat.Modules[ids[i]].Order < cat.Modules[ids[j]].Order })
	for _, id := range ids {
		m := cat.Modules[id]
		if id == catalog.Core {
			fmt.Fprintf(&b, "  # %s always runs: %s\n", id, m.Summary)
			continue
		}
		if on[id] {
			ack := ""
			if a, ok := m.Acknowledge[target]; ok {
				ack = fmt.Sprintf(" {acknowledge: %s}", a.Name)
				fmt.Fprintf(&b, "  # %s\n", a.Reason)
			}
			if ack == "" {
				ack = " on"
			}
			fmt.Fprintf(&b, "  %s:%s   # %s\n", id, ack, m.Title)
		} else {
			fmt.Fprintf(&b, "  # %s: on   # %s\n", id, m.Title)
		}
	}
	return b.String()
}

// profileNames is light, then every profile a module file names.
func profileNames(cat *catalog.Catalog) []string {
	seen := map[string]bool{}
	for _, m := range cat.Modules {
		for _, p := range m.Profiles {
			seen[p] = true
		}
	}
	names := make([]string, 0, len(seen))
	for p := range seen {
		names = append(names, p)
	}
	// Smaller profiles first: fewer modules.
	count := func(p string) int {
		n := 0
		for _, m := range cat.Modules {
			if contains(m.Profiles, p) {
				n++
			}
		}
		return n
	}
	sort.Slice(names, func(i, j int) bool {
		return count(names[i]) < count(names[j]) || count(names[i]) == count(names[j]) && names[i] < names[j]
	})
	return append([]string{lightProfile}, names...)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var nameRe = regexp.MustCompile(`[^a-z0-9]+`)

// projectName is the folder's name made into a deployment name.
func projectName(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "t10"
	}
	n := strings.Trim(nameRe.ReplaceAllString(strings.ToLower(filepath.Base(filepath.Dir(abs))), "-"), "-")
	if n == "" {
		return "t10"
	}
	return n
}
