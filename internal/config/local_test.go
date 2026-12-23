package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLocalRejectsInvalidFiles(t *testing.T) {
	name := filepath.Join(t.TempDir(), "private.json")
	check := func() {
		t.Helper()
		if doc, err := ReadLocal(name); err == nil || doc != nil || strings.Contains(err.Error(), name) {
			t.Fatalf("unexpected config or unsafe error: %+v, %v", doc, err)
		}
	}
	check()
	for _, body := range []string{
		"", "{", `{"urls":[]}`, `{"sites":[]}`,
		`{"sites":[{"key":"a","api":"./source.js"}]}`,
		`{"sites":[{"key":"a","api":"file:///private/source.js"}]}`,
	} {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		check()
	}
	if err := os.Truncate(name, maxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLocal(name); err == nil || !strings.Contains(err.Error(), "32 MB") {
		t.Fatalf("oversized file: %v", err)
	}
}
