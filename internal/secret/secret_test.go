package secret

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func store(t *testing.T) *Store {
	t.Helper()
	t.Setenv("CWL_HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoundTripHidesTheValueOnDisk(t *testing.T) {
	s := store(t)
	const key = "sk-runtime-key-value-123456789"
	if err := s.Set("home", key); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("home")
	if err != nil {
		t.Fatal(err)
	}
	if got != key {
		t.Fatalf("get: %q", got)
	}
	blob, err := os.ReadFile(filepath.Join(s.dir, "home"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), key) {
		t.Fatal("the key is stored in clear text")
	}
	if runtime.GOOS == "windows" && s.Backend() != "dpapi" {
		t.Fatalf("windows backend: %q", s.Backend())
	}
}

func TestReplaceAndDelete(t *testing.T) {
	s := store(t)
	if err := s.Set("work", "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("work", "second"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("work"); got != "second" {
		t.Fatalf("replace: %q", got)
	}
	if !s.Has("work") {
		t.Fatal("Has after set")
	}
	if err := s.Delete("work"); err != nil {
		t.Fatal(err)
	}
	if s.Has("work") {
		t.Fatal("Has after delete")
	}
	if _, err := s.Get("work"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
	// Deleting twice is not an error: the operator may have removed it already.
	if err := s.Delete("work"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
}

func TestRefusesNamesThatEscapeTheStore(t *testing.T) {
	s := store(t)
	for _, name := range []string{"../escape", "a/b", "", ".", "with space", strings.Repeat("x", 65)} {
		if _, err := s.Get(name); !errors.Is(err, ErrInvalidName) {
			t.Fatalf("name %q accepted: %v", name, err)
		}
	}
}

func TestRefusesEmptyValue(t *testing.T) {
	s := store(t)
	if err := s.Set("home", "   "); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestNamesListsSavedCredentials(t *testing.T) {
	s := store(t)
	for _, n := range []string{"a", "b"} {
		if err := s.Set(n, "v-"+n); err != nil {
			t.Fatal(err)
		}
	}
	names := s.Names()
	if len(names) != 2 {
		t.Fatalf("names: %v", names)
	}
}
