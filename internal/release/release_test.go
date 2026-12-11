package release

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	t10deploy "t10-deploy"
	"t10-deploy/internal/fetch"
)

func TestShippedReleasesArePinned(t *testing.T) {
	names := List(t10deploy.Releases())
	if len(names) == 0 {
		t.Fatal("no releases")
	}
	for _, n := range names {
		if _, err := Load(t10deploy.Releases(), n); err != nil {
			t.Error(err)
		}
	}
}

func TestMovingTagRefused(t *testing.T) {
	_, err := Parse([]byte("release: r\nimages:\n  livekit-server: livekit/livekit-server:latest\n  ok: ghcr.io/x/y:sha-abcdef1\n"), "r")
	if err == nil || !strings.Contains(err.Error(), "livekit-server") || strings.Contains(err.Error(), "ok (") {
		t.Fatalf("got %v", err)
	}
}

func TestNameMustMatch(t *testing.T) {
	if _, err := Parse([]byte("release: other\nimages: {}\n"), "r"); err == nil {
		t.Fatal("want an error")
	}
}

func releaseServer(t *testing.T, name, body string) *httptest.Server {
	t.Helper()
	sum := fetch.Sum([]byte(body))
	mux := http.NewServeMux()
	mux.HandleFunc("/"+name+"/"+name+".yaml", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
	mux.HandleFunc("/"+name+"/"+name+".yaml.sha256", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "%s  %s.yaml\n", sum, name) })
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

const newer = "release: v2999\nimages:\n  workbench: ghcr.io/x/workbench:sha-abcdef1\n"

func TestResolveFetchesAReleaseNewerThanTheTool(t *testing.T) {
	s := releaseServer(t, "v2999", newer)
	cache := &fetch.Cache{Dir: t.TempDir()}
	r, err := Resolve(t10deploy.Releases(), cache, s.URL, "v2999", "")
	if err != nil || r.Source != "fetched" || r.Images["workbench"] == "" {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	// Offline afterwards: the cache answers.
	s.Close()
	r, err = Resolve(t10deploy.Releases(), cache, s.URL, "v2999", "")
	if err != nil || r.Source != "cache" {
		t.Fatalf("offline with cache: %+v %v", r, err)
	}
}

func TestResolveOfflineNeverFetched(t *testing.T) {
	s := releaseServer(t, "v2999", newer)
	url := s.URL
	s.Close()
	_, err := Resolve(t10deploy.Releases(), &fetch.Cache{Dir: t.TempDir()}, url, "v2999", "")
	if err == nil || !strings.Contains(err.Error(), "v2999") || !strings.Contains(err.Error(), "network") {
		t.Fatalf("got %v", err)
	}
}

func TestResolveChangedAsset(t *testing.T) {
	// The checksum file says one thing; the release file is another.
	mux := http.NewServeMux()
	mux.HandleFunc("/v2999/v2999.yaml", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(newer)) })
	mux.HandleFunc("/v2999/v2999.yaml.sha256", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(fetch.Sum([]byte("something else")) + "\n"))
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	cache := &fetch.Cache{Dir: t.TempDir()}
	if _, err := Resolve(t10deploy.Releases(), cache, s.URL, "v2999", ""); err == nil {
		t.Fatal("want a checksum error")
	}
	if entries, _ := os.ReadDir(filepath.Join(cache.Dir, "blobs")); len(entries) != 0 {
		t.Errorf("cache kept %d files", len(entries))
	}
}

func TestResolveEmbeddedOffline(t *testing.T) {
	names := List(t10deploy.Releases())
	cache := &fetch.Cache{Dir: t.TempDir(), Client: &http.Client{Transport: failing{}}}
	r, err := Resolve(t10deploy.Releases(), cache, "http://127.0.0.1:1", names[len(names)-1], "")
	if err != nil || r.Source != "embedded" {
		t.Fatalf("embedded: %+v %v", r, err)
	}
}

type failing struct{}

func (failing) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no network") }

func TestResolveReleaseDigest(t *testing.T) {
	names := List(t10deploy.Releases())
	name := names[len(names)-1]
	data, _ := fs.ReadFile(t10deploy.Releases(), name+".yaml")
	if _, err := Resolve(t10deploy.Releases(), nil, "", name, fetch.Sum(data)); err != nil {
		t.Fatalf("right digest: %v", err)
	}
	wrong := fetch.Sum([]byte("x"))
	_, err := Resolve(t10deploy.Releases(), nil, "", name, wrong)
	if err == nil || !strings.Contains(err.Error(), wrong) || !strings.Contains(err.Error(), fetch.Sum(data)) {
		t.Fatalf("wrong digest: %v", err)
	}
}

// The assets scripts/release-assets.sh writes are what Resolve fetches.
func TestPublishedAssetsResolve(t *testing.T) {
	names := List(t10deploy.Releases())
	name := names[len(names)-1]
	out, err := exec.Command("../../scripts/release-assets.sh", name, t.TempDir()).Output()
	if err != nil {
		t.Skipf("script unavailable: %v", err)
	}
	dir := strings.TrimSpace(string(out))
	mux := http.NewServeMux()
	mux.Handle("/"+name+"/", http.StripPrefix("/"+name+"/", http.FileServer(http.Dir(dir))))
	s := httptest.NewServer(mux)
	defer s.Close()
	// An empty embedded set forces the fetch.
	r, err := Resolve(fstest.MapFS{}, &fetch.Cache{Dir: t.TempDir()}, s.URL, name, "")
	if err != nil || r.Source != "fetched" {
		t.Fatalf("got %+v, %v", r, err)
	}
}

func TestListOrdersByNumber(t *testing.T) {
	fsys := fstest.MapFS{}
	for _, n := range []string{"v2026.12.11", "v2026.12.11.10", "v2026.12.11.3", "v2026.12.10.5", "v2026.12.11.1"} {
		fsys[n+".yaml"] = &fstest.MapFile{}
	}
	got := strings.Join(List(fsys), " ")
	want := "v2026.12.10.5 v2026.12.11 v2026.12.11.1 v2026.12.11.3 v2026.12.11.10"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
