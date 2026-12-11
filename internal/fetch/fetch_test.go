package fetch

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func server(t *testing.T, body string) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s, &hits
}

func TestGetRightDigestIsCached(t *testing.T) {
	s, hits := server(t, "hello")
	c := &Cache{Dir: t.TempDir()}
	data, cached, err := c.Get(s.URL+"/f", Sum([]byte("hello")))
	if err != nil || string(data) != "hello" || cached {
		t.Fatalf("first get: %q %v %v", data, cached, err)
	}
	data, cached, err = c.Get(s.URL+"/f", Sum([]byte("hello")))
	if err != nil || string(data) != "hello" || !cached || *hits != 1 {
		t.Fatalf("second get: %q cached=%v err=%v hits=%d", data, cached, err, *hits)
	}
}

func TestGetWrongDigestKeepsNothing(t *testing.T) {
	s, _ := server(t, "hello")
	c := &Cache{Dir: t.TempDir()}
	_, _, err := c.Get(s.URL+"/f", Sum([]byte("other")))
	if err == nil {
		t.Fatal("want a digest error")
	}
	if entries, _ := os.ReadDir(filepath.Join(c.Dir, "blobs")); len(entries) != 0 {
		t.Errorf("cache kept %d files", len(entries))
	}
}

func TestGetOfflineWithCache(t *testing.T) {
	s, _ := server(t, "hello")
	c := &Cache{Dir: t.TempDir()}
	d := Sum([]byte("hello"))
	if _, _, err := c.Get(s.URL+"/f", d); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if data, cached, err := c.Get(s.URL+"/f", d); err != nil || !cached || string(data) != "hello" {
		t.Fatalf("offline with cache: %q %v %v", data, cached, err)
	}
}

func TestGetOfflineWithoutCache(t *testing.T) {
	s, _ := server(t, "hello")
	url := s.URL + "/f"
	s.Close()
	c := &Cache{Dir: t.TempDir()}
	_, _, err := c.Get(url, Sum([]byte("hello")))
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("want ErrOffline, got %v", err)
	}
}

func TestCorruptedCacheIsIgnored(t *testing.T) {
	s, hits := server(t, "hello")
	c := &Cache{Dir: t.TempDir()}
	d := Sum([]byte("hello"))
	if _, _, err := c.Get(s.URL+"/f", d); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.blob(d), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, cached, err := c.Get(s.URL+"/f", d)
	if err != nil || cached || string(data) != "hello" || *hits != 2 {
		t.Fatalf("after tamper: %q cached=%v err=%v hits=%d", data, cached, err, *hits)
	}
}

func TestDigestFile(t *testing.T) {
	d := Sum([]byte("x"))
	if got, err := DigestFile([]byte(d + "  v1.yaml\n")); err != nil || got != d {
		t.Errorf("DigestFile: %q %v", got, err)
	}
	if _, err := DigestFile([]byte("nope")); err == nil {
		t.Error("want an error")
	}
}
