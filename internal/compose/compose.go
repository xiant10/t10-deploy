// Package compose writes the compose target: one self-contained Compose file
// and the files beside it, which plain docker compose runs and inspects.
package compose

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"t10-deploy/internal/catalog"
	"t10-deploy/internal/secrets"
	"t10-deploy/internal/wire"
)

// Options says where the output goes.
type Options struct {
	OutDir   string // the output directory
	File     string // the Compose file's name in it
	StateDir string // production: where secrets and env files live
	Command  string // how to re-render, for the header
}

// Result is what Render wrote, or would write.
type Result struct {
	ComposePath string
	Compose     []byte
	Files       []wire.File       // relative to OutDir
	EnvFiles    map[string][]byte // absolute paths in the state directory
}

// Render builds the Compose file and its files.
func Render(w *wire.Wire, o Options) (*Result, error) {
	c := w.Config()
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	root.HeadComment = header(w, o)
	add(root, "name", str(c.Name))
	res := &Result{ComposePath: filepath.Join(o.OutDir, o.File), EnvFiles: map[string][]byte{}}

	services := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, name := range w.Services() {
		node, err := service(w, name, o, res)
		if err != nil {
			return nil, err
		}
		key := str(name)
		if comp := w.Service(name).Compose; comp.Kind != 0 {
			key.HeadComment = comp.HeadComment
		}
		services.Content = append(services.Content, key, node)
	}
	add(root, "services", services)

	for _, part := range []string{"volumes", "networks", "configs"} {
		merged := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		seen := map[string]bool{}
		for _, m := range w.P.Modules() {
			n := &m.Compose.Volumes
			switch part {
			case "networks":
				n = &m.Compose.Networks
			case "configs":
				n = &m.Compose.Configs
			}
			r, err := w.ResolveNode(m, n)
			if err != nil {
				return nil, err
			}
			if r == nil {
				continue
			}
			for i := 0; i < len(r.Content); i += 2 {
				if seen[r.Content[i].Value] {
					continue
				}
				seen[r.Content[i].Value] = true
				merged.Content = append(merged.Content, r.Content[i], r.Content[i+1])
			}
		}
		if len(merged.Content) > 0 {
			k := str(part)
			if part == "networks" {
				k.HeadComment = ""
			}
			add(root, part, merged)
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	res.Compose = buf.Bytes()
	files, err := w.RenderFiles()
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		f.Name = filepath.Join(strings.TrimPrefix(w.FilesRel, "./"), f.Name)
		res.Files = append(res.Files, f)
	}
	return res, nil
}

func header(w *wire.Wire, o Options) string {
	c := w.Config()
	var mods []string
	for _, id := range w.P.On {
		mods = append(mods, id)
	}
	cmd := o.Command
	if cmd == "" {
		cmd = "t10 render " + filepath.Base(c.Path)
	}
	return fmt.Sprintf(`Written by t10-deploy from %s: don't edit it, edit that file and run
  %s
Target compose, mode %s, release %s.
Modules: %s.`, filepath.Base(c.Path), cmd, c.Mode, w.P.Release.Name, strings.Join(mods, ", "))
}

// before these keys, environment goes after them.
var envAfter = []string{"image", "build", "restart", "entrypoint", "command", "working_dir", "group_add"}

func service(w *wire.Wire, name string, o Options, res *Result) (*yaml.Node, error) {
	m, s := w.Module(name), w.Service(name)
	c := w.Config()
	var node *yaml.Node
	if s.Compose.Kind != 0 {
		var err error
		node, err = w.ResolveNode(m, &s.Compose)
		if err != nil {
			return nil, err
		}
	}
	if node == nil {
		node = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	node.HeadComment = ""
	for _, lm := range w.P.Modules() {
		for _, l := range lm.Links {
			patch, ok := l.Compose[name]
			if !ok || !w.LinkOn(lm, l) {
				continue
			}
			r, err := w.ResolveNode(lm, &patch)
			if err != nil {
				return nil, err
			}
			merge(node, r)
		}
	}
	if get(node, "image") == nil {
		if ref := w.ImageRef(name); ref != "" {
			node.Content = append([]*yaml.Node{str("image"), str(ref)}, node.Content...)
		}
	}

	env, err := w.Env(name)
	if err != nil {
		return nil, err
	}
	if s.Accounts {
		acc, err := w.Accounts()
		if err != nil {
			return nil, err
		}
		env = append(env, acc...)
	}
	// The fragment's own environment holds what only Compose needs (listen
	// addresses, the Docker driver); the wired settings follow and win.
	if own := get(node, "environment"); own != nil && own.Kind == yaml.MappingNode {
		var merged []wire.EnvVar
		index := map[string]bool{}
		for _, e := range env {
			index[e.Key.Value] = true
		}
		for i := 0; i+1 < len(own.Content); i += 2 {
			if !index[own.Content[i].Value] {
				merged = append(merged, wire.EnvVar{Key: own.Content[i], Value: wire.Value{Text: own.Content[i+1].Value}})
			}
		}
		env = append(merged, env...)
	}
	envNode := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	var secretLines []string
	for _, e := range env {
		if e.Value.Secret && c.Mode == "production" {
			secretLines = append(secretLines, e.Key.Value+"="+quoteEnv(e.Value.Text))
			continue
		}
		k := str(e.Key.Value)
		k.HeadComment = e.Key.HeadComment
		k.LineComment = e.Key.LineComment
		envNode.Content = append(envNode.Content, k, str(e.Value.Text))
	}
	remove(node, "environment")
	if len(secretLines) > 0 {
		path := filepath.Join(o.StateDir, "env", name+".env")
		res.EnvFiles[path] = []byte("# Written by t10-deploy: " + name + "'s secrets. Keep it private.\n" + strings.Join(secretLines, "\n") + "\n")
		files := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle, Content: []*yaml.Node{str(path)}}
		insertAfter(node, "env_file", files, envAfter)
	}
	if len(envNode.Content) > 0 {
		insertAfter(node, "environment", envNode, append(envAfter, "env_file"))
	}

	if c.Mode == "production" {
		remove(node, "ports")
	} else if s.HostPort > 0 && get(node, "ports") == nil {
		hp, _ := w.Resolve(m, "{hostport:"+name+"}")
		port := fmt.Sprintf("%s:%s:%d", c.Expose.Bind, hp.Text, s.Port)
		ports := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{quoted(port)}}
		insertAfter(node, "ports", ports, append(envAfter, "env_file", "environment", "volumes", "networks", "extra_hosts"))
	}

	if dep := get(node, "depends_on"); dep != nil && dep.Kind == yaml.MappingNode {
		var kept []*yaml.Node
		for i := 0; i < len(dep.Content); i += 2 {
			if w.Has(dep.Content[i].Value) {
				kept = append(kept, dep.Content[i], dep.Content[i+1])
			}
		}
		dep.Content = kept
		if len(kept) == 0 {
			remove(node, "depends_on")
		}
	}
	return node, nil
}

// merge adds patch's keys to node: lists are appended (without repeating an
// item), maps merged, anything else replaced.
func merge(node, patch *yaml.Node) {
	if patch == nil || patch.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(patch.Content); i += 2 {
		k, v := patch.Content[i], patch.Content[i+1]
		cur := get(node, k.Value)
		switch {
		case cur == nil:
			node.Content = append(node.Content, k, v)
		case cur.Kind == yaml.SequenceNode && v.Kind == yaml.SequenceNode:
			for _, item := range v.Content {
				dup := false
				for _, c := range cur.Content {
					if c.Kind == yaml.ScalarNode && item.Kind == yaml.ScalarNode && c.Value == item.Value {
						dup = true
					}
				}
				if !dup {
					cur.Content = append(cur.Content, item)
				}
			}
		case cur.Kind == yaml.MappingNode && v.Kind == yaml.MappingNode:
			merge(cur, v)
		default:
			for j := 0; j+1 < len(node.Content); j += 2 {
				if node.Content[j].Value == k.Value {
					node.Content[j+1] = v
				}
			}
		}
	}
}

func quoteEnv(v string) string {
	v = strings.TrimRight(v, "\n") // a PEM's last newline, as gen.py wrote it
	if !strings.ContainsAny(v, " \"'\\#\n$") {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `$$`).Replace(v) + `"`
}

func str(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func quoted(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: yaml.DoubleQuotedStyle}
}

func add(m *yaml.Node, k string, v *yaml.Node) { m.Content = append(m.Content, str(k), v) }

func get(m *yaml.Node, k string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == k {
			return m.Content[i+1]
		}
	}
	return nil
}

func remove(m *yaml.Node, k string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == k {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// insertAfter puts k after the last of the keys in after that the map has, or first.
func insertAfter(m *yaml.Node, k string, v *yaml.Node, after []string) {
	pos := 0
	for i := 0; i+1 < len(m.Content); i += 2 {
		for _, a := range after {
			if m.Content[i].Value == a {
				pos = i + 2
			}
		}
	}
	m.Content = append(m.Content[:pos], append([]*yaml.Node{str(k), v}, m.Content[pos:]...)...)
}

// Write puts the result on disk: the Compose file and its files under OutDir,
// env files in the state directory, and a link to the config's .env when the
// output is elsewhere, so Compose finds it for ${NAME}.
func Write(res *Result, configDir string) error {
	outDir := filepath.Dir(res.ComposePath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(res.ComposePath, res.Compose, 0o644); err != nil {
		return err
	}
	for _, f := range res.Files {
		p := filepath.Join(outDir, f.Name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.Data, 0o644); err != nil {
			return err
		}
	}
	paths := make([]string, 0, len(res.EnvFiles))
	for p := range res.EnvFiles {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := secrets.WriteFile(p, res.EnvFiles[p]); err != nil {
			return err
		}
	}
	absOut, _ := filepath.Abs(outDir)
	absCfg, _ := filepath.Abs(configDir)
	if absOut != absCfg {
		if _, err := os.Stat(filepath.Join(absCfg, ".env")); err == nil {
			link := filepath.Join(absOut, ".env")
			rel, err := filepath.Rel(absOut, filepath.Join(absCfg, ".env"))
			if err != nil {
				return err
			}
			if cur, err := os.Readlink(link); err != nil || cur != rel {
				os.Remove(link)
				if err := os.Symlink(rel, link); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Module returns the module of a service, for callers that report on output.
func Module(w *wire.Wire, name string) *catalog.Module { return w.Module(name) }
