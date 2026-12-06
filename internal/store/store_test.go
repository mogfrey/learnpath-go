package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"learnpath/internal/store"
)

func TestFirstLoadIsSample(t *testing.T) {
	s := store.New(filepath.Join(t.TempDir(), "state.json"))
	st, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Profile.GoalID != "k8s-stack" || st.AIMode != store.DefaultAIMode {
		t.Errorf("state = %+v", st)
	}
}

func TestUpdatePersistsAndRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	s := store.New(path)
	if err := s.Update(func(st *store.State) error {
		st.Profile.Name = "Renamed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	errNope := errors.New("nope")
	if err := s.Update(func(st *store.State) error {
		st.Profile.Name = "Not saved"
		return errNope
	}); !errors.Is(err, errNope) {
		t.Fatalf("err = %v", err)
	}
	// A fresh store on the same file sees only the first change.
	st, err := store.New(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if st.Profile.Name != "Renamed" {
		t.Errorf("name = %q", st.Profile.Name)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestCorruptFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.New(path).Load(); err == nil {
		t.Fatal("corrupt state must not be silently replaced")
	}
}
