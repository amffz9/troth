package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	m "troth/internal/model"
)

func oneQuery(text string) []m.SavedQuery {
	return []m.SavedQuery{{Title: "Query 1", Profile: "p1", Database: "d1", Place: "billing-dev, Billing", Text: text}}
}

func TestSavedQueriesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	if saved, err := store.SavedQueries(); err != nil || saved.Off || len(saved.Queries) != 0 {
		t.Fatalf("at first: %+v, %v", saved, err)
	}
	if err := store.SaveQueries(m.SavedQueries{Queries: oneQuery("SELECT 'ä'\n")}); err != nil {
		t.Fatal(err)
	}
	saved, err := openStore(t, dir).SavedQueries()
	if err != nil || len(saved.Queries) != 1 || saved.Queries[0].Text != "SELECT 'ä'\n" {
		t.Errorf("after a restart: %+v, %v", saved, err)
	}
}

// Switching it off leaves no text in any file of the folder (X35).
func TestSavingQueriesOffLeavesNothing(t *testing.T) {
	const secret = "planted-secret"
	dir := t.TempDir()
	store := openStore(t, dir)
	if err := store.SaveQueries(m.SavedQueries{Queries: oneQuery(secret)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, damagedQueries), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveQueries(m.SavedQueries{Off: true, Queries: oneQuery(secret)}); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(dir, file.Name()))
		if err != nil || strings.Contains(string(data), secret) {
			t.Errorf("%s still holds the text (%v)", file.Name(), err)
		}
	}
	if saved, err := openStore(t, dir).SavedQueries(); err != nil || !saved.Off {
		t.Errorf("the choice is not kept: %+v, %v", saved, err)
	}
}

func TestDamagedQueriesArePutAside(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, queriesFile), []byte(`{"queries":[{"text":"SELECT 1`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if _, err := store.SavedQueries(); err == nil || strings.Contains(err.Error(), "SELECT 1") {
		t.Errorf("the error is %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, damagedQueries)); err != nil {
		t.Errorf("the damaged file is gone: %v", err)
	}
	if saved, err := openStore(t, dir).SavedQueries(); err != nil || !saved.Off || len(saved.Queries) != 0 {
		t.Errorf("afterwards: %+v, %v", saved, err)
	}
}

func TestUnreadableQueriesStayInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, queriesFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := openStore(t, dir).SavedQueries(); err == nil {
		t.Fatal("expected a read error")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("unreadable path was moved", err)
	}
}
