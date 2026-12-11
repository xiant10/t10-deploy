package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"t10-deploy/internal/app"
)

func TestPlanExitCodes(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	bad := filepath.Join(dir, "bad.yaml")
	os.WriteFile(good, []byte("target: compose\nrelease: v2026.12.10.3\nmodules:\n  ti: on\n"), 0o644)
	os.WriteFile(bad, []byte("target: compose\nrelease: v2026.12.10.3\nmodules:\n  ti: on\n  gateway: off\n"), 0o644)
	var out, errOut bytes.Buffer
	if err := run([]string{"plan", good}, &out, &errOut); err != nil {
		t.Fatalf("good: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Warnings:") || !strings.Contains(out.String(), "OK") {
		t.Fatalf("a plan with warnings exits zero and says OK:\n%s", out.String())
	}
	out.Reset()
	err := run([]string{"plan", "-f", bad}, &out, &errOut)
	var exit app.ExitError
	if !errors.As(err, &exit) || exit != 1 || !strings.Contains(out.String(), "ti needs gateway") {
		t.Fatalf("bad: %v\n%s", err, out.String())
	}
}

func TestFlagsAfterConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "t10.yaml")
	os.WriteFile(cfg, []byte("target: compose\nrelease: v2026.12.10.3\n"), 0o644)
	out := filepath.Join(dir, "elsewhere")
	var buf bytes.Buffer
	if err := run([]string{"render", cfg, "--out", out, "--file", "compose.light.yml"}, &buf, &buf); err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	if _, err := os.Stat(filepath.Join(out, "compose.light.yml")); err != nil {
		t.Fatal(err)
	}
}

func TestUsage(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(nil, &out, &errOut); err == nil || !strings.Contains(errOut.String(), "plan") {
		t.Fatal("usage on no command")
	}
	if err := run([]string{"modules"}, &out, &errOut); err != nil || !strings.Contains(out.String(), "external-agents") {
		t.Fatalf("modules: %v", err)
	}
}
