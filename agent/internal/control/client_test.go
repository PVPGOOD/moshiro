package control

import (
	"errors"
	"testing"
)

func TestDetectRuntimeMode(t *testing.T) {
	origStat := osStat
	t.Cleanup(func() { osStat = origStat })

	t.Run("podman containerenv", func(t *testing.T) {
		t.Setenv("container", "")
		osStat = func(path string) (any, error) {
			if path == "/run/.containerenv" {
				return struct{}{}, nil
			}
			return nil, errors.New("not found")
		}
		if got := detectRuntimeMode(); got != "container" {
			t.Fatalf("got %q, want container", got)
		}
	})

	t.Run("docker dockerenv", func(t *testing.T) {
		t.Setenv("container", "")
		osStat = func(path string) (any, error) {
			if path == "/.dockerenv" {
				return struct{}{}, nil
			}
			return nil, errors.New("not found")
		}
		if got := detectRuntimeMode(); got != "container" {
			t.Fatalf("got %q, want container", got)
		}
	})

	t.Run("container env var", func(t *testing.T) {
		t.Setenv("container", "podman")
		osStat = func(string) (any, error) { return nil, errors.New("not found") }
		if got := detectRuntimeMode(); got != "container" {
			t.Fatalf("got %q, want container", got)
		}
	})

	t.Run("native", func(t *testing.T) {
		t.Setenv("container", "")
		osStat = func(string) (any, error) { return nil, errors.New("not found") }
		if got := detectRuntimeMode(); got != "native" {
			t.Fatalf("got %q, want native", got)
		}
	})
}
