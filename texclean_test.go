package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveTexAuxKeepsOtherFiles(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"paper.tex", "paper.aux", "paper.synctex.gz", "other.aux"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(folder, "paper.log"), 0700); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	main := localPath(filepath.Join(folder, "paper.tex"))
	for _, name := range []string{"paper.tex", "other.aux", "../paper.aux", "paper.log"} {
		if app.RemoveTexAux("local", main, []string{name}) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := app.RemoveTexAux("local", main, []string{"paper.aux", "paper.synctex.gz"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"paper.tex": true, "other.aux": true, "paper.log": true, "paper.aux": false, "paper.synctex.gz": false} {
		_, err := os.Stat(filepath.Join(folder, name))
		if (err == nil) != want {
			t.Errorf("%s exists = %v", name, err == nil)
		}
	}
}
