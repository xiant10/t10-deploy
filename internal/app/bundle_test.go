package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	t10deploy "t10-deploy"
	"t10-deploy/internal/config"
	"t10-deploy/internal/fetch"
	"t10-deploy/internal/release"
)

// tarGz packs a folder's files, paths relative to it.
func tarGz(t *testing.T, root string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		data, _ := os.ReadFile(p)
		if err := tw.WriteHeader(&tar.Header{Name: filepath.ToSlash(rel), Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

// bundleRelease is the newest embedded release with a manifests entry.
func bundleRelease(t *testing.T, bundle []byte, url string) fstest.MapFS {
	t.Helper()
	names := release.List(t10deploy.Releases())
	name := names[len(names)-1]
	data, _ := os.ReadFile("../../releases/" + name + ".yaml")
	text := string(data) + "manifests:\n  url: " + url + "/bundle.tar.gz\n  sha256: " + fetch.Sum(bundle) + "\n"
	return fstest.MapFS{name + ".yaml": {Data: []byte(text)}}
}

func bundleOptions(t *testing.T, bundle []byte) (Options, *config.Config, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(bundle) }))
	t.Cleanup(srv.Close)
	rels := bundleRelease(t, bundle, srv.URL)
	var name string
	for n := range rels {
		name = strings.TrimSuffix(n, ".yaml")
	}
	cfgPath := filepath.Join(t.TempDir(), "t10.yaml")
	c, err := config.Parse([]byte("target: kubernetes\nrelease: "+name+"\nmodules:\n  gateway: on\n"), cfgPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	return Options{Releases: rels, CacheDir: t.TempDir(), Client: srv.Client()}, c, srv
}

func TestKubeFromBundleNeedsNoCheckouts(t *testing.T) {
	kubectl(t)
	root := fixtures(t)
	o, c, _ := bundleOptions(t, tarGz(t, root))
	p, err := Check(c, o)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, p)
	out := t.TempDir()
	if _, err := RenderPlan(&bytes.Buffer{}, p, Options{Out: out, State: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	fromBundle := build(t, out)

	// The same config from the checkouts builds to the same objects.
	c2, _ := config.Parse([]byte("target: kubernetes\nrelease: "+c.Release+"\nexpose:\n  kubernetes: {components: "+root+"}\nmodules:\n  gateway: on\n"), filepath.Join(t.TempDir(), "t10.yaml"), nil)
	p2, err := Check(c2, o)
	if err != nil {
		t.Fatal(err)
	}
	out2 := t.TempDir()
	if _, err := RenderPlan(&bytes.Buffer{}, p2, Options{Out: out2, State: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if fromCheckouts := build(t, out2); fromCheckouts != fromBundle {
		t.Errorf("a bundle and checkouts build differently")
	}
}

func TestKubeAddOnNotInBundle(t *testing.T) {
	root := fixtures(t)
	o, c, _ := bundleOptions(t, tarGz(t, root))
	// An add-on whose manifests are in no bundle.
	mods := t.TempDir()
	if err := os.WriteFile(filepath.Join(mods, "ops.yaml"), []byte("id: ops\ntitle: Ops\nsummary: An add-on.\nrequires: [gateway]\nkubernetes:\n  resources: [t10-ops/deploy/k8s]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.ModuleDirs = []string{mods}
	c.Modules = append(c.Modules, config.ModuleChoice{ID: "ops", On: true})
	p, err := Check(c, o)
	if err != nil {
		t.Fatal(err)
	}
	if p.OK() {
		t.Fatal("want an error naming ops")
	}
	if got := strings.Join(p.Errors, "\n"); !strings.Contains(got, "modules.ops") || !strings.Contains(got, "components") {
		t.Errorf("errors: %s", got)
	}
}

func TestKubeBundleChangedIsNotUsed(t *testing.T) {
	root := fixtures(t)
	good := tarGz(t, root)
	o, c, srv := bundleOptions(t, good)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not the bundle")) })
	if _, err := Check(c, o); err == nil || !strings.Contains(err.Error(), "not used") {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(o.CacheDir, "bundles")); len(entries) != 0 {
		t.Errorf("a changed bundle was unpacked")
	}
}

func TestKubeNeitherCheckoutsNorBundle(t *testing.T) {
	names := release.List(t10deploy.Releases())
	c, _ := config.Parse([]byte("target: kubernetes\nrelease: "+names[len(names)-1]+"\n"), filepath.Join(t.TempDir(), "t10.yaml"), nil)
	p, err := Check(c, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p.OK() || !strings.Contains(strings.Join(p.Errors, "\n"), "manifests bundle") {
		t.Errorf("errors: %v", p.Errors)
	}
}

func TestUntarRefusesEscape(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	tw.WriteHeader(&tar.Header{Name: "../evil", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	tw.Write([]byte("x"))
	tw.Close()
	zw.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) }))
	defer srv.Close()
	c := &fetch.Cache{Dir: t.TempDir(), Client: srv.Client()}
	if _, err := c.Bundle(srv.URL, fetch.Sum(buf.Bytes())); err == nil || !strings.Contains(err.Error(), "leaves the folder") {
		t.Fatalf("got %v", err)
	}
}
