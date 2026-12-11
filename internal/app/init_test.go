package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitNonInteractive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t10.yaml")
	var out bytes.Buffer
	if err := Init(InitOptions{Config: path, Profile: "light", Yes: true, Out: &out}); err != nil {
		t.Fatal(err)
	}
	p, err := Load(Options{Config: path})
	if err != nil || !p.OK() {
		t.Fatalf("plan: %v %v", err, p)
	}
	data, _ := os.ReadFile(path)
	// Every module is there, on or as a commented line with its title.
	if !strings.Contains(string(data), "# gateway: on") {
		t.Errorf("a module left out isn't listed:\n%s", data)
	}
}

func TestInitFullProfileTurnsModulesOnFromCatalogData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t10.yaml")
	if err := Init(InitOptions{Config: path, Profile: "full", Yes: true, Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	p, err := Load(Options{Config: path})
	if err != nil || !p.OK() {
		t.Fatalf("plan: %v", err)
	}
	for _, id := range []string{"gateway", "control", "ti", "knowledge"} {
		if !p.IsOn(id) {
			t.Errorf("%s should be on in full", id)
		}
	}
}

func TestInitAlsoHostAccessIsAcknowledged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t10.yaml")
	if err := Init(InitOptions{Config: path, Profile: "full", Also: []string{"sandbox"}, Yes: true, Out: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	if p, err := Load(Options{Config: path}); err != nil || !p.OK() || !p.IsOn("sandbox") {
		t.Fatalf("sandbox: %v", err)
	}
}

func TestInitQuestions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t10.yaml")
	in := strings.NewReader("standard\nkubernetes\nnone\n")
	var out bytes.Buffer
	if err := Init(InitOptions{Config: path, In: in, Out: &out}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "target: kubernetes") || !strings.Contains(string(data), "gateway: on") {
		t.Errorf("answers not used:\n%s", data)
	}
}

func TestInitDoesNotOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t10.yaml")
	if err := os.WriteFile(path, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Init(InitOptions{Config: path, Profile: "light", Yes: true, Out: &bytes.Buffer{}}); err == nil {
		t.Fatal("want an error")
	}
	if b, _ := os.ReadFile(path); string(b) != "mine\n" {
		t.Errorf("file changed: %q", b)
	}
}

func TestInitUnknownProfile(t *testing.T) {
	err := Init(InitOptions{Config: filepath.Join(t.TempDir(), "t10.yaml"), Profile: "huge", Yes: true, Out: &bytes.Buffer{}})
	if err == nil || !strings.Contains(err.Error(), "light") {
		t.Fatalf("got %v", err)
	}
}
