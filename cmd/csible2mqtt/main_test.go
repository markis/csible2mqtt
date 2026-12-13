package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHealthcheckDisabled(t *testing.T) {
	if got := healthcheck("", time.Now()); got != 0 {
		t.Errorf("Empty path exit = %d, want 0", got)
	}
}

func TestHealthcheckFileMissing(t *testing.T) {
	if got := healthcheck(filepath.Join(t.TempDir(), "missing"), time.Now()); got != 1 {
		t.Errorf("Missing file exit = %d, want 1", got)
	}
}

func TestHealthcheckFreshFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "healthcheck")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("Failed to write heartbeat file: %v", err)
	}

	if got := healthcheck(path, time.Now()); got != 0 {
		t.Errorf("Fresh file exit = %d, want 0", got)
	}
}

func TestHealthcheckStaleFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "healthcheck")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("Failed to write heartbeat file: %v", err)
	}

	// Backdate the file past the maximum age.
	stale := time.Now().Add(-healthcheckMaxAge - time.Minute)
	if err := os.Chtimes(path, stale, stale); err != nil {
		t.Fatalf("Failed to backdate heartbeat file: %v", err)
	}
	if got := healthcheck(path, time.Now()); got != 1 {
		t.Errorf("Stale file exit = %d, want 1", got)
	}

	// Just inside the boundary the file is still healthy.
	fresh := time.Now().Add(-healthcheckMaxAge + time.Minute)
	if err := os.Chtimes(path, fresh, fresh); err != nil {
		t.Fatalf("Failed to set heartbeat file time: %v", err)
	}
	if got := healthcheck(path, time.Now()); got != 0 {
		t.Errorf("Boundary file exit = %d, want 0", got)
	}
}
