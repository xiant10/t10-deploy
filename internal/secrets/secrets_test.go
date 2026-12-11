package secrets

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalGivesDevValues(t *testing.T) {
	v, err := Local().Get("x", Spec{Dev: "dev-x"})
	if err != nil || v != "dev-x" {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := Local().Get("y", Spec{}); err == nil {
		t.Fatal("want an error without a dev value")
	}
}

func TestGeneratedOnceAndKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s, _ := Open(dir, false)
	a, _ := s.Get("agent_pi", Spec{Shape: "hex"})
	key, _ := s.Get("signing_key", Spec{Shape: "signing-key"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "secrets.json"): 0o600} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", p, st.Mode(), err)
		}
	}
	s2, _ := Open(dir, false)
	a2, _ := s2.Get("agent_pi", Spec{Shape: "hex"})
	key2, _ := s2.Get("signing_key", Spec{Shape: "signing-key"})
	if a != a2 || key != key2 || len(a) != 48 || !strings.HasPrefix(key, "-----BEGIN EC PRIVATE KEY-----") {
		t.Fatalf("not kept: %q %q", a, a2)
	}
	s3, _ := Open(dir, true)
	a3, _ := s3.Get("agent_pi", Spec{Shape: "hex"})
	if a3 == a {
		t.Fatal("rotate kept the old secret")
	}
}

// The demo's state directory, written by gen.py, is read as it is.
func TestReadsGenPySecrets(t *testing.T) {
	dir := t.TempDir()
	old := map[string]string{"agent_pi": "abc", "workbench_session": "Zm9v", "totp_key": "dG90cA==", "livekit_key": "t10abcd"}
	data, _ := json.Marshal(old)
	os.WriteFile(filepath.Join(dir, "secrets.json"), data, 0o600)
	s, err := Open(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range old {
		if got, _ := s.Get(k, Spec{Shape: "hex"}); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
}

func TestShapes(t *testing.T) {
	totp, _ := Make(Spec{Shape: "totp"})
	if b, err := base64.StdEncoding.DecodeString(totp); err != nil || len(b) != 32 {
		t.Fatalf("totp %q", totp)
	}
	lk, _ := Make(Spec{Shape: "livekit-secret"})
	if len(lk) != 40 || strings.ContainsAny(lk, "-_") {
		t.Fatalf("livekit secret %q", lk)
	}
	if _, err := Make(Spec{Shape: "nope"}); err == nil {
		t.Fatal("want an error")
	}
}
