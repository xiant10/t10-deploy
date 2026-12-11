package release

import (
	"strings"
	"testing"

	t10deploy "t10-deploy"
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
