package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"t10-deploy/internal/config"
	"t10-deploy/internal/fetch"
)

// fakeTools puts docker and kubectl on PATH that record their arguments.
func fakeTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	for _, tool := range []string{"docker", "kubectl"} {
		script := "#!/bin/sh\necho \"" + tool + " $*\" >> '" + log + "'\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func lifecycleConfig(t *testing.T, target string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	cfg := "name: demo\ntarget: " + target + "\nrelease: v0\n"
	if err := os.WriteFile(filepath.Join(dir, "t10.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func calls(t *testing.T, log string) string {
	t.Helper()
	b, _ := os.ReadFile(log)
	return strings.TrimSpace(string(b))
}

func TestLifecycleCompose(t *testing.T) {
	log := fakeTools(t)
	dir := lifecycleConfig(t, "compose")
	out := filepath.Join(dir, ".t10")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(out, "compose.yml")
	l := Lifecycle{Options: Options{Config: filepath.Join(dir, "t10.yaml")}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}

	if err := l.Down(); err != nil {
		t.Fatal(err)
	}
	l.Volumes = true
	if err := l.Down(); err != nil {
		t.Fatal(err)
	}
	l.Volumes = false
	if err := l.Status(); err != nil {
		t.Fatal(err)
	}
	l.Service = "agent-ti"
	if err := l.Logs(); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"docker compose -f " + file + " down",
		"docker compose -f " + file + " down -v",
		"docker compose -f " + file + " ps",
		"docker compose -f " + file + " logs --tail 200 agent-ti",
	}, "\n")
	if got := calls(t, log); got != want {
		t.Errorf("calls:\n%s\nwant:\n%s", got, want)
	}
}

func TestDownKeepsDataWithoutV(t *testing.T) {
	log := fakeTools(t)
	dir := lifecycleConfig(t, "compose")
	out := filepath.Join(dir, ".t10")
	_ = os.MkdirAll(out, 0o755)
	_ = os.WriteFile(filepath.Join(out, "compose.yml"), []byte("services: {}\n"), 0o644)
	l := Lifecycle{Options: Options{Config: filepath.Join(dir, "t10.yaml")}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := l.Down(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(calls(t, log), " -v") {
		t.Errorf("down without -v passed -v: %s", calls(t, log))
	}
}

func TestLifecycleNothingRendered(t *testing.T) {
	fakeTools(t)
	dir := lifecycleConfig(t, "compose")
	l := Lifecycle{Options: Options{Config: filepath.Join(dir, "t10.yaml")}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := l.Status(); err == nil || !strings.Contains(err.Error(), "nothing rendered") {
		t.Errorf("want a nothing-rendered error, got %v", err)
	}
}

func TestLifecycleKubernetes(t *testing.T) {
	log := fakeTools(t)
	dir := lifecycleConfig(t, "kubernetes")
	l := Lifecycle{Options: Options{Config: filepath.Join(dir, "t10.yaml")}, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	if err := l.Status(); err != nil {
		t.Fatal(err)
	}
	if err := l.Down(); err != nil { // stops, keeps data
		t.Fatal(err)
	}
	l.Service = "agent-ti"
	if err := l.Logs(); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"kubectl -n t10 get pods",
		"kubectl -n t10 scale deployment,statefulset --all --replicas=0",
		"kubectl -n t10 logs --tail=200 -l app.kubernetes.io/name=agent-ti",
	}, "\n")
	if got := calls(t, log); got != want {
		t.Errorf("calls:\n%s\nwant:\n%s", got, want)
	}
}

// up renders and starts the output with docker on the host: no container of
// t10-deploy's own, so nothing but docker compose is called.
func TestUpRunsComposeOnTheHost(t *testing.T) {
	log := fakeTools(t)
	dir := t.TempDir()
	rels, _ := filepath.Glob("../../releases/*.yaml")
	if len(rels) == 0 {
		t.Skip("no releases")
	}
	rel := strings.TrimSuffix(filepath.Base(rels[len(rels)-1]), ".yaml")
	if err := os.WriteFile(filepath.Join(dir, "t10.yaml"), []byte("name: up-test\ntarget: compose\nrelease: "+rel+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if err := Up(&out, &errb, Options{Config: filepath.Join(dir, "t10.yaml")}); err != nil {
		t.Fatalf("up: %v\n%s%s", err, out.String(), errb.String())
	}
	got := calls(t, log)
	if !strings.HasPrefix(got, "docker compose -f ") || !strings.HasSuffix(got, " up -d --wait") || strings.Contains(got, "t10-deploy") && strings.Contains(got, "run") {
		t.Errorf("unexpected calls: %s", got)
	}
	if strings.Count(got, "\n") != 0 {
		t.Errorf("more than one call: %s", got)
	}
}

func moduleFile(id string) string {
	return "id: " + id + "\ntitle: " + id + "\nsummary: A module by address.\nrequires: []\n"
}

func TestModuleByURL(t *testing.T) {
	body := moduleFile("extra")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	dir := t.TempDir()
	rels, _ := filepath.Glob("../../releases/*.yaml")
	rel := strings.TrimSuffix(filepath.Base(rels[len(rels)-1]), ".yaml")
	write := func(entry string) string {
		cfg := "name: m\ntarget: compose\nrelease: " + rel + "\nmodule_paths:\n  - " + entry + "\n"
		path := filepath.Join(dir, "t10.yaml")
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	opts := Options{CacheDir: t.TempDir(), Client: srv.Client()}
	good := fetch.Sum([]byte(body))
	url := srv.URL + "/extra.yaml"

	// Right digest: the module is in the catalog (turned on, it's listed).
	cfgPath := write("{url: " + url + ", sha256: " + good + "}")
	c, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Check(c, opts)
	if err != nil {
		t.Fatalf("right digest: %v", err)
	}
	if _, ok := p.Catalog.Modules["extra"]; !ok {
		t.Error("the module from the URL isn't in the catalog")
	}
	// No digest.
	if _, err := config.Load(write("{url: " + url + "}")); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Errorf("no digest: %v", err)
	}
	// Wrong digest.
	c, err = config.Load(write("{url: " + url + ", sha256: " + fetch.Sum([]byte("other")) + "}"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(c, opts); err == nil || !strings.Contains(err.Error(), "not used") {
		t.Errorf("wrong digest: %v", err)
	}
}
