package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	t10deploy "t10-deploy"
	"t10-deploy/internal/release"
)

// twoReleases is the oldest and newest the tool has.
func twoReleases(t *testing.T) (old, newest string) {
	t.Helper()
	names := release.List(t10deploy.Releases())
	if len(names) < 2 {
		t.Skip("needs two releases")
	}
	return names[0], names[len(names)-1]
}

func upgradeConfig(t *testing.T, rel string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "t10.yaml")
	body := "# keep this comment\nname: up\ntarget: compose\nrelease: " + rel + "   # and this one\nmodules:\n  gateway: on\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUpgradePreviewChangesNothing(t *testing.T) {
	old, newest := twoReleases(t)
	path := upgradeConfig(t, old)
	before, _ := os.ReadFile(path)
	var out, errb bytes.Buffer
	err := Upgrade(&out, &errb, UpgradeOptions{Options: Options{Config: path, State: t.TempDir()}, To: newest})
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out.String(), errb.String())
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Errorf("the config changed:\n%s", after)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), ".t10")); err == nil {
		t.Error("preview rendered into .t10")
	}
	if !strings.Contains(out.String(), "Images:") || !strings.Contains(out.String(), "Nothing was changed") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestUpgradeApplyEditsOnlyTheReleaseLine(t *testing.T) {
	log := fakeTools(t)
	old, newest := twoReleases(t)
	path := upgradeConfig(t, old)
	var out, errb bytes.Buffer
	err := Upgrade(&out, &errb, UpgradeOptions{Options: Options{Config: path, State: t.TempDir()}, To: newest, Apply: true})
	if err != nil {
		t.Fatalf("%v\n%s%s", err, out.String(), errb.String())
	}
	got, _ := os.ReadFile(path)
	want := "# keep this comment\nname: up\ntarget: compose\nrelease: " + newest + "   # and this one\nmodules:\n  gateway: on\n"
	if string(got) != want {
		t.Errorf("config:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(calls(t, log), "up -d --wait") {
		t.Errorf("didn't start it: %s", calls(t, log))
	}
}

func TestUpgradeAlreadyThere(t *testing.T) {
	_, newest := twoReleases(t)
	path := upgradeConfig(t, newest)
	var out bytes.Buffer
	if err := Upgrade(&out, &out, UpgradeOptions{Options: Options{Config: path}}); err != nil || !strings.Contains(out.String(), "already on") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestLineDiff(t *testing.T) {
	got := lineDiff([]string{"a", "b", "c"}, []string{"a", "x", "c"})
	if strings.Join(got, "|") != "- b|+ x" {
		t.Errorf("got %v", got)
	}
}
