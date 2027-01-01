package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnpackTectonicZip(t *testing.T) {
	archive, err := os.CreateTemp(t.TempDir(), "*.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	writer := zip.NewWriter(archive)
	for _, name := range []string{"../tectonic.exe", "sub/tectonic.exe", "tectonic.exe"} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stat, err := archive.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var binary bytes.Buffer
	if err := unpackTectonic(context.Background(), archive, stat.Size(), "tectonic.exe", &binary); err != nil {
		t.Fatal(err)
	}
	if binary.String() != "tectonic.exe" {
		t.Fatalf("extracted %q", binary.String())
	}
}

func TestLiveTectonic(t *testing.T) {
	if os.Getenv("RT_TEX_LIVE") != "1" {
		t.Skip("RT_TEX_LIVE is off")
	}
	asset := tectonicAssetForPlatform()
	if asset == nil {
		t.Skip("no pinned Tectonic asset for this platform")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	folder := t.TempDir()
	t.Setenv("TECTONIC_CACHE_DIR", filepath.Join(folder, "cache"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(folder, "cache"))
	if err := installTectonic(ctx, folder, *asset, func(texInstallProgress) {}); err != nil {
		t.Fatal(err)
	}
	contents := map[string]string{
		"paper.tex": `\documentclass{article}
\begin{document}
See \cite{example}.
\bibliographystyle{plain}
\bibliography{refs}
\end{document}
`,
		"refs.bib": `@book{example, author={Example, Alice}, title={Example Book}, year={2020}, publisher={Example Press}}`,
	}
	for filename, source := range contents {
		if err := os.WriteFile(filepath.Join(folder, filename), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	programs := map[string]string{"tectonic": filepath.Join(folder, tectonicBinary())}
	args, _, err := texCommand(programs, "tectonic", "paper.tex")
	if err != nil {
		t.Fatal(err)
	}
	var output texOutput
	session := &Session{ID: "local"}
	if err := texRun(ctx, session, localPath(folder), args, &output); err != nil {
		t.Fatalf("compile: %v\n%s", err, output.String())
	}
	for _, filename := range []string{"paper.pdf", "paper.log", "paper.synctex.gz"} {
		if !texRegular(os.Stat, filepath.Join(folder, filename)) {
			t.Errorf("missing %s", filename)
		}
	}
	if strings.Contains(output.String(), "Citation `example'") && strings.Contains(output.String(), "unresolved") {
		t.Fatalf("citation unresolved:\n%s", output.String())
	}
}
