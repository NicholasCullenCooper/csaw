package main

import (
	"os"
	"testing"
)

func TestIsInteractiveIsFalseForTheNullDevice(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Skipf("cannot open %s: %v", os.DevNull, err)
	}
	defer null.Close()

	old := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = old }()
	t.Setenv("CI", "")

	// The null device is a character device, like a terminal, but nobody
	// can answer a prompt read from it.
	if isInteractive() {
		t.Fatal("isInteractive() = true with stdin on the null device")
	}
}

func TestIsInteractiveIsFalseForAPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	old := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = old }()
	t.Setenv("CI", "")

	if isInteractive() {
		t.Fatal("isInteractive() = true with stdin on a pipe")
	}
}

func TestIsInteractiveIsFalseInCI(t *testing.T) {
	t.Setenv("CI", "true")
	if isInteractive() {
		t.Fatal("isInteractive() = true with CI set")
	}
}
