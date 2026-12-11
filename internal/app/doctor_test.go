package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func okProbes() Probes {
	return Probes{
		Run: func(name string, args ...string) (string, error) {
			if len(args) > 1 && args[0] == "compose" {
				return "2.29.0", nil
			}
			return "27.0.1", nil
		},
		Listen:    func(string) error { return nil },
		FreeBytes: func(string) (uint64, bool) { return 100 << 30, true },
	}
}

func doctorConfig(t *testing.T, body string) Options {
	t.Helper()
	dir := t.TempDir()
	rels, _ := filepath.Glob("../../releases/*.yaml")
	rel := strings.TrimSuffix(filepath.Base(rels[len(rels)-1]), ".yaml")
	path := filepath.Join(dir, "t10.yaml")
	if err := os.WriteFile(path, []byte("name: doc\ntarget: compose\nrelease: "+rel+"\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	return Options{Config: path}
}

func TestDoctorAllGood(t *testing.T) {
	var out bytes.Buffer
	if err := Doctor(&out, doctorConfig(t, ""), okProbes()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "All checks passed") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestDoctorPortInUse(t *testing.T) {
	pr := okProbes()
	pr.Listen = func(addr string) error {
		if strings.HasSuffix(addr, ":28083") {
			return errors.New("address already in use")
		}
		return nil
	}
	var out bytes.Buffer
	err := Doctor(&out, doctorConfig(t, ""), pr)
	var exit ExitError
	if !errors.As(err, &exit) || int(exit) != 1 {
		t.Fatalf("want exit 1, got %v", err)
	}
	if !strings.Contains(out.String(), "28083") || !strings.Contains(out.String(), "workbench") {
		t.Errorf("should name the port and the service:\n%s", out.String())
	}
}

func TestDoctorMissingKey(t *testing.T) {
	o := doctorConfig(t, "modules:\n  gateway:\n    fast_model: ${DOCTOR_TEST_KEY_UNSET}\n")
	var out bytes.Buffer
	if err := Doctor(&out, o, okProbes()); err == nil {
		t.Fatalf("want a failure\n%s", out.String())
	}
	if !strings.Contains(out.String(), "DOCTOR_TEST_KEY_UNSET") {
		t.Errorf("should name the key:\n%s", out.String())
	}
}

func TestDoctorOldComposeAndNoDocker(t *testing.T) {
	pr := okProbes()
	pr.Run = func(name string, args ...string) (string, error) {
		if len(args) > 1 && args[0] == "compose" {
			return "2.20.1", nil
		}
		return "", errors.New("Cannot connect to the Docker daemon")
	}
	var out bytes.Buffer
	if err := Doctor(&out, doctorConfig(t, ""), pr); err == nil {
		t.Fatal("want failures")
	}
	for _, want := range []string{"Docker daemon", "2.24.4"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q:\n%s", want, out.String())
		}
	}
}

func TestDoctorDisk(t *testing.T) {
	pr := okProbes()
	pr.FreeBytes = func(string) (uint64, bool) { return 1 << 30, true }
	var out bytes.Buffer
	if err := Doctor(&out, doctorConfig(t, ""), pr); err == nil || !strings.Contains(out.String(), "disk") {
		t.Fatalf("want a disk failure: %v\n%s", err, out.String())
	}
}

func TestAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"2.24.4": true, "2.29.0": true, "v2.24.4-desktop.1": true, "2.24.3": false, "1.29.2": false, "3.0.0": true} {
		if got := atLeast(v, MinCompose); got != want {
			t.Errorf("atLeast(%q) = %v", v, got)
		}
	}
}

func TestDoctorNoConfigSuggestsInit(t *testing.T) {
	var out bytes.Buffer
	err := Doctor(&out, Options{Config: filepath.Join(t.TempDir(), "t10.yaml")}, okProbes())
	if err == nil || !strings.Contains(out.String(), "t10-deploy init") {
		t.Fatalf("want a failure that suggests init: %v\n%s", err, out.String())
	}
}
