package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The choice is there after a restart, and until there is one Troth goes on.
func TestBackgroundChoiceIsKept(t *testing.T) {
	dir := t.TempDir()
	first, err := OpenBackground(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stays, chosen := first.StaysRunning(); !stays || chosen {
		t.Fatalf("before any choice: stays %v, chosen %v", stays, chosen)
	}
	if err := first.SetStaysRunning(false); err != nil {
		t.Fatal(err)
	}
	second, err := OpenBackground(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stays, chosen := second.StaysRunning(); stays || !chosen {
		t.Fatalf("after a restart: stays %v, chosen %v", stays, chosen)
	}
}

// A damaged file is reported and does not stop the program.
func TestDamagedBackgroundChoice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, backgroundFile), []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	background, err := OpenBackground(dir)
	if err == nil {
		t.Error("the damage was not reported")
	}
	if stays, chosen := background.StaysRunning(); !stays || chosen {
		t.Fatalf("stays %v, chosen %v", stays, chosen)
	}
}
