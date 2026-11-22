package main

import (
	"path/filepath"
	"strings"
	"testing"

	"driver/internal/config"
)

// The daemon judges the address it will listen on, and names where that value came from: driver.json's listen, or
// the -listen flag when one was given (the flag overrides the file, in either direction).
func TestTheListenRefusalNamesItsSeatAndItsFix(t *testing.T) {
	root := t.TempDir()
	cfg := config.Default(root)

	cfg.Listen = "0.0.0.0:8178"
	_, err := checkListen(cfg, false)
	if err == nil {
		t.Fatalf("driver.json listen 0.0.0.0:8178 was accepted")
	}
	path := filepath.Join(root, "driver.json")
	for _, says := range []string{`driver.json listen = "0.0.0.0:8178"`, "sudoedit " + path, "driverd -root " + root} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}

	_, err = checkListen(cfg, true)
	if err == nil {
		t.Fatalf("-listen 0.0.0.0:8178 was accepted")
	}
	for _, says := range []string{`the -listen flag = "0.0.0.0:8178"`, "-listen 127.0.0.1:8178", "without -listen"} {
		if !strings.Contains(err.Error(), says) {
			t.Errorf("the refusal does not say %q: %v", says, err)
		}
	}

	cfg.Listen = "127.0.0.1:8178"
	if got, err := checkListen(cfg, false); err != nil || got != cfg.Listen {
		t.Errorf("the default listen address gave %q, %v; want it to listen there", got, err)
	}
	if got, err := checkListen(cfg, true); err != nil || got != cfg.Listen {
		t.Errorf("-listen 127.0.0.1:8178 gave %q, %v; want it to listen there", got, err)
	}
}
