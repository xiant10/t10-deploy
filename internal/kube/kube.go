// Package kube writes the kubernetes target: a Kustomize overlay that names
// the manifests of the modules that are on, the release's images, the wired
// settings as patches and how services are exposed. Secrets go into a small
// kustomization in the state directory that the overlay names, never into the
// overlay itself.
package kube

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"t10-deploy/internal/secrets"
	"t10-deploy/internal/wire"
)

// Options says where the output goes.
type Options struct {
	OutDir   string
	StateDir string
}

// Result is what Render wrote, or would write.
type Result struct {
	OutDir  string
	Files   map[string][]byte // relative to OutDir
	Secrets map[string][]byte // absolute, in the state directory
}

// SecretsName is the Secret holding a workload's wired secret settings.
func SecretsName(service string) string { return "t10-wired-" + service }

// Render builds the overlay.
func Render(w *wire.Wire, o Options) (*Result, error) {
	c := w.Config()
	res := &Result{OutDir: o.OutDir, Files: map[string][]byte{}, Secrets: map[string][]byte{}}
	rel := func(p string) (string, error) {
		r, err := filepath.Rel(o.OutDir, filepath.Join(c.Expose.Components, p))
		if err != nil {
			return "", err
		}
		return filepath.ToSlash(r), nil
	}

	// Module manifests go in base/, which puts them in the namespace (some name
	// none); those that name their own, and the overlay's own objects, stay here.
	baseRel := func(p string) (string, error) {
		r, err := filepath.Rel(filepath.Join(o.OutDir, "base"), filepath.Join(c.Expose.Components, p))
		return filepath.ToSlash(r), err
	}
	var resources, components, base []string
	seen := map[string]bool{}
	for _, m := range w.P.Modules() {
		paths := append([]string{}, m.Kubernetes.Resources...)
		if p, ok := m.Kubernetes.Infra["postgres"]; ok && c.Infra.Postgres.Internal {
			paths = append(paths, p)
		}
		if p, ok := m.Kubernetes.Infra["livekit"]; ok && c.Infra.LiveKit.Internal {
			paths = append(paths, p)
		}
		for _, p := range paths {
			if seen[p] {
				continue
			}
			seen[p] = true
			if m.Kubernetes.OwnNamespaces {
				r, err := rel(p)
				if err != nil {
					return nil, err
				}
				resources = append(resources, r)
				continue
			}
			r, err := baseRel(p)
			if err != nil {
				return nil, err
			}
			base = append(base, r)
		}
		for _, p := range m.Kubernetes.Components {
			r, err := rel(p)
			if err != nil {
				return nil, err
			}
			components = append(components, r)
		}
	}

	var patches []*yaml.Node
	secretEnv := map[string][]string{} // service: KEY=value lines
	for _, name := range w.Services() {
		svc := w.Service(name)
		env, err := w.Env(name)
		if err != nil {
			return nil, err
		}
		if len(env) == 0 {
			continue
		}
		list := seq()
		for _, e := range env {
			item := mapping()
			if e.Value.Secret && c.Infra.Secrets == "existing" {
				// The workload's own Secret holds it, or the secret says whose does.
				spec, _ := w.SecretSpec(e.Value.Ref)
				if e.Value.Ref == "" || spec.Kube == nil {
					continue
				}
				add(item, "name", str(e.Key.Value))
				add(item, "valueFrom", secretRef(spec.Kube.Secret, spec.Kube.Key))
				list.Content = append(list.Content, item)
				continue
			}
			add(item, "name", str(e.Key.Value))
			switch {
			case strings.HasPrefix(e.Value.Text, "secret:") && e.Value.Secret:
				// An existing Secret, one key per database: infra.postgres.secret.
				ref := strings.TrimPrefix(e.Value.Text, "secret:")
				secret, key, _ := strings.Cut(ref, "/")
				add(item, "valueFrom", secretRef(secret, key))
			case e.Value.Secret:
				secretEnv[name] = append(secretEnv[name], e.Key.Value+"="+quoteEnv(e.Value.Text))
				add(item, "valueFrom", secretRef(SecretsName(name), e.Key.Value))
			default:
				add(item, "value", quoted(e.Value.Text))
			}
			list.Content = append(list.Content, item)
		}
		if len(list.Content) == 0 {
			continue
		}
		container := mapping()
		add(container, "name", str(svc.Kube.Container))
		add(container, "env", list)
		patches = append(patches, workloadPatch(svc.Kube.Kind, svc.Kube.Name, c.Namespace, container))
	}

	// Exposure: LoadBalancer Services on one machine, or an Ingress host each.
	var ingress []*yaml.Node
	for _, name := range w.Services() {
		svc := w.Service(name)
		if svc.PublicHost == "" {
			continue
		}
		switch c.Expose.Kubernetes {
		case "loadbalancer":
			patches = append(patches, servicePatch(svc.Kube.Name, c.Namespace))
		case "domain":
			if c.Expose.NoIngress {
				continue
			}
			ingress = append(ingress, ingressFor(name, c.Namespace, svc.PublicHost+"."+c.Expose.Domain, svc.KubePort, c.Expose.TLS == "ingress"))
		}
	}
	if len(ingress) > 0 {
		var buf bytes.Buffer
		for i, n := range ingress {
			if i > 0 {
				buf.WriteString("---\n")
			}
			if err := encode(&buf, n); err != nil {
				return nil, err
			}
		}
		res.Files["ingress.yaml"] = buf.Bytes()
		resources = append(resources, "ingress.yaml")
	}

	// Secrets: a kustomization of generators in the state directory.
	if len(secretEnv) > 0 {
		dir := filepath.Join(o.StateDir, "k8s")
		gens := seq()
		for _, name := range sortedKeys(secretEnv) {
			file := name + ".env"
			res.Secrets[filepath.Join(dir, file)] = []byte(strings.Join(secretEnv[name], "\n") + "\n")
			g := mapping()
			add(g, "name", str(SecretsName(name)))
			add(g, "envs", flowSeq(file))
			gens.Content = append(gens.Content, g)
		}
		k := mapping()
		k.HeadComment = "Written by t10-deploy: the secret settings of " + c.Name + ". Keep this directory private."
		add(k, "apiVersion", str("kustomize.config.k8s.io/v1beta1"))
		add(k, "kind", str("Kustomization"))
		add(k, "namespace", str(c.Namespace))
		opts := mapping()
		add(opts, "disableNameSuffixHash", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		add(k, "generatorOptions", opts)
		add(k, "secretGenerator", gens)
		var buf bytes.Buffer
		if err := encode(&buf, k); err != nil {
			return nil, err
		}
		res.Secrets[filepath.Join(dir, "kustomization.yaml")] = buf.Bytes()
		r, err := filepath.Rel(o.OutDir, dir)
		if err != nil {
			return nil, err
		}
		resources = append(resources, filepath.ToSlash(r))
	}

	// Files a module names for people to use, written beside the overlay.
	for _, m := range w.P.Modules() {
		for _, f := range m.Kubernetes.Files {
			if _, err := w.Resolve(m, "{file:"+f+"}"); err != nil {
				return nil, err
			}
		}
	}
	// Rendered files, beside the overlay for people to use; nothing in the
	// cluster mounts them (auth-server's clients.yaml is in its image there).
	files, err := w.RenderFiles()
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		res.Files[filepath.Join("files", f.Name)] = f.Data
	}

	k := mapping()
	k.HeadComment = fmt.Sprintf("Written by t10-deploy from %s: don't edit it, edit that file and render again.\nTarget kubernetes, mode %s, release %s.\nModules: %s.",
		filepath.Base(c.Path), c.Mode, w.P.Release.Name, strings.Join(w.P.On, ", "))
	add(k, "apiVersion", str("kustomize.config.k8s.io/v1beta1"))
	add(k, "kind", str("Kustomization"))
	// No namespace here: base/ sets it for the modules' manifests, a module that
	// names its own keeps them (t10-sandbox's workspaces live in another), and
	// what this overlay adds names its own.
	if len(base) > 0 {
		b := mapping()
		b.HeadComment = "Written by t10-deploy: the modules' manifests, in the deployment's namespace."
		add(b, "apiVersion", str("kustomize.config.k8s.io/v1beta1"))
		add(b, "kind", str("Kustomization"))
		add(b, "namespace", str(c.Namespace))
		add(b, "resources", flowSeqBlock(base))
		var bb bytes.Buffer
		if err := encode(&bb, b); err != nil {
			return nil, err
		}
		res.Files["base/kustomization.yaml"] = bb.Bytes()
		resources = append([]string{"base"}, resources...)
	}
	add(k, "resources", flowSeqBlock(resources))
	if len(components) > 0 {
		add(k, "components", flowSeqBlock(components))
	}
	if imgs := images(w); len(imgs.Content) > 0 {
		add(k, "images", imgs)
	}
	var raw []string
	for _, m := range w.P.Modules() {
		raw = append(raw, m.Kubernetes.Patches...)
	}
	if len(patches) > 0 || len(raw) > 0 {
		ps := seq()
		for _, p := range patches {
			var buf bytes.Buffer
			if err := encode(&buf, p); err != nil {
				return nil, err
			}
			item, err := patchItem(buf.String())
			if err != nil {
				return nil, err
			}
			ps.Content = append(ps.Content, item)
		}
		for _, r := range raw {
			item, err := patchItem(strings.TrimRight(r, "\n") + "\n")
			if err != nil {
				return nil, err
			}
			ps.Content = append(ps.Content, item)
		}
		add(k, "patches", ps)
	}
	var buf bytes.Buffer
	if err := encode(&buf, k); err != nil {
		return nil, err
	}
	res.Files["kustomization.yaml"] = buf.Bytes()
	return res, nil
}

// patchItem targets a patch by its own kind and name, so it matches whatever
// namespace the component's manifests give the object.
func patchItem(body string) (*yaml.Node, error) {
	var head struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal([]byte(body), &head); err != nil {
		return nil, fmt.Errorf("a patch: %w", err)
	}
	item := mapping()
	if head.Kind != "" && head.Metadata.Name != "" {
		t := mapping()
		add(t, "kind", str(head.Kind))
		add(t, "name", str(head.Metadata.Name))
		add(item, "target", t)
	}
	add(item, "patch", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: body, Style: yaml.LiteralStyle})
	return item, nil
}

// images maps each image the modules that are on run to the release's pin.
func images(w *wire.Wire) *yaml.Node {
	out := seq()
	seen := map[string]bool{}
	var names []string
	from := map[string]string{} // image name: a setting's reference
	// Every service of a module that is on, Compose-only ones too: a component
	// can run the same image another way (t10-agents as agent-ti's init container).
	for _, m := range w.P.Modules() {
		for _, ns := range m.ServiceList() {
			img := ns.Image
			if ns.ImageFrom != "" {
				img = ns.Name
				v, _ := w.P.Setting(m.ID, ns.ImageFrom)
				from[ns.Name] = v
			}
			if img != "" && !seen[img] {
				seen[img] = true
				names = append(names, img)
			}
		}
	}
	sort.Strings(names)
	for _, name := range names {
		ref, ok := w.Image(name)
		if f, isFrom := from[name]; isFrom {
			ref, ok = f, f != ""
		}
		if !ok {
			continue
		}
		item := mapping()
		add(item, "name", str(name))
		repo, digest, hasDigest := strings.Cut(ref, "@")
		if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
			if !hasDigest {
				add(item, "newName", str(repo[:i]))
				add(item, "newTag", str(repo[i+1:]))
			} else {
				add(item, "newName", str(repo[:i]))
			}
		} else {
			add(item, "newName", str(repo))
		}
		if hasDigest {
			add(item, "digest", str(digest))
		}
		out.Content = append(out.Content, item)
	}
	return out
}

func workloadPatch(kind, name, ns string, container *yaml.Node) *yaml.Node {
	group := "apps/v1"
	if kind == "Job" || kind == "CronJob" {
		group = "batch/v1"
	}
	p := mapping()
	add(p, "apiVersion", str(group))
	add(p, "kind", str(kind))
	meta := mapping()
	add(meta, "name", str(name)) // matched by kind and name: the overlay sets the namespace after
	add(p, "metadata", meta)
	podSpec := mapping()
	add(podSpec, "containers", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{container}})
	tmpl := mapping()
	add(tmpl, "spec", podSpec)
	spec := mapping()
	add(spec, "template", tmpl)
	if kind == "CronJob" {
		jt := mapping()
		js := mapping()
		add(js, "template", tmpl)
		add(jt, "spec", js)
		spec = mapping()
		add(spec, "jobTemplate", jt)
	}
	add(p, "spec", spec)
	return p
}

func servicePatch(name, ns string) *yaml.Node {
	p := mapping()
	add(p, "apiVersion", str("v1"))
	add(p, "kind", str("Service"))
	meta := mapping()
	add(meta, "name", str(name))
	add(p, "metadata", meta)
	spec := mapping()
	add(spec, "type", str("LoadBalancer"))
	add(p, "spec", spec)
	return p
}

func ingressFor(name, ns, host string, port int, tls bool) *yaml.Node {
	p := mapping()
	add(p, "apiVersion", str("networking.k8s.io/v1"))
	add(p, "kind", str("Ingress"))
	meta := mapping()
	add(meta, "name", str(name))
	add(meta, "namespace", str(ns))
	add(p, "metadata", meta)
	backend := mapping()
	svc := mapping()
	add(svc, "name", str(name))
	portN := mapping()
	add(portN, "number", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(port)})
	add(svc, "port", portN)
	add(backend, "service", svc)
	path := mapping()
	add(path, "path", str("/"))
	add(path, "pathType", str("Prefix"))
	add(path, "backend", backend)
	httpN := mapping()
	add(httpN, "paths", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{path}})
	rule := mapping()
	add(rule, "host", str(host))
	add(rule, "http", httpN)
	spec := mapping()
	add(spec, "rules", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{rule}})
	if tls {
		t := mapping()
		add(t, "hosts", flowSeq(host))
		add(t, "secretName", str(name+"-tls"))
		add(spec, "tls", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{t}})
	}
	add(p, "spec", spec)
	return p
}

func secretRef(name, key string) *yaml.Node {
	ref := mapping()
	add(ref, "name", str(name))
	add(ref, "key", str(key))
	v := mapping()
	add(v, "secretKeyRef", ref)
	return v
}

func quoteEnv(v string) string {
	v = strings.TrimRight(v, "\n") // a PEM's last newline, as gen.py wrote it
	if !strings.ContainsAny(v, " \"'\\#\n") {
		return v
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v) + `"`
}

// Write puts the overlay on disk, and the secrets in the state directory.
func Write(res *Result) error {
	for _, name := range sortedKeys(res.Files) {
		p := filepath.Join(res.OutDir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, res.Files[name], 0o644); err != nil {
			return err
		}
	}
	for _, p := range sortedKeys(res.Secrets) {
		if err := secrets.WriteFile(p, res.Secrets[p]); err != nil {
			return err
		}
	}
	return nil
}

// StartCommand applies an overlay. Its secrets live outside it, which kubectl
// apply -k refuses, so it builds with the load restrictor off and applies that.
func StartCommand(dir string) string {
	return "kubectl kustomize --load-restrictor LoadRestrictionsNone '" + strings.ReplaceAll(dir, "'", `'\''`) + "' | kubectl apply -f -"
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func encode(buf *bytes.Buffer, n *yaml.Node) error {
	enc := yaml.NewEncoder(buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return err
	}
	return enc.Close()
}

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }
func seq() *yaml.Node     { return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"} }
func str(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}
func quoted(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: yaml.DoubleQuotedStyle}
}
func add(m *yaml.Node, k string, v *yaml.Node) { m.Content = append(m.Content, str(k), v) }
func flowSeq(items ...string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, it := range items {
		n.Content = append(n.Content, str(it))
	}
	return n
}
func flowSeqBlock(items []string) *yaml.Node {
	n := seq()
	for _, it := range items {
		n.Content = append(n.Content, str(it))
	}
	return n
}
