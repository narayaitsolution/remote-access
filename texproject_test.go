package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTexProjectIncludes(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(folder, "chapters"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"project/paper.tex": `\documentclass{article}
% \input{ignored}
\section{Start}
\input{chapters/intro}
\bibliography{refs}
\input{../outside}
\begin{verbatim}
\section{ignored}
\end{verbatim}
`,
		"project/chapters/intro.tex": `% !TeX root = ../paper.tex
\subsection{Intro}
\label{sec:intro}
\input{../paper}
`,
		"project/refs.bib": `@article{sample, title={Test {Title}}, author="A B", year=2024}`,
		"outside.tex":      `\label{outside}`,
	}
	for file, source := range files {
		if err := os.WriteFile(filepath.Join(root, file), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app := NewApp()
	project, err := app.TexProjectInfo("local", localPath(filepath.Join(folder, "chapters", "intro.tex")))
	if err != nil {
		t.Fatal(err)
	}
	if project.Main != localPath(filepath.Join(folder, "paper.tex")) || len(project.Files) != 4 || len(project.Labels) != 1 || len(project.Cites) != 1 || len(project.Outline) != 3 {
		t.Fatalf("%+v", project)
	}
	if !slices.Contains(project.Files, localPath(filepath.Join(root, "outside.tex"))) || project.Cites[0].Key != "sample" || project.Cites[0].Year != "2024" {
		t.Fatalf("%+v", project)
	}
}

func TestTexDocumentClassIgnoresComments(t *testing.T) {
	if texDocumentClass("% \\documentclass{article}\n\\verb|\\documentclass{article}|") {
		t.Fatal("found commented or verbatim document class")
	}
}

func TestTexProjectFindsParent(t *testing.T) {
	folder := t.TempDir()
	chapter := filepath.Join(folder, "one", "two", "chapter.tex")
	if err := os.MkdirAll(filepath.Dir(chapter), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chapter, []byte("\\section{Chapter}"), 0600); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(folder, "paper.tex")
	if err := os.WriteFile(main, []byte("\\documentclass{article}\n\\input one/two/chapter\n"), 0600); err != nil {
		t.Fatal(err)
	}
	project, err := NewApp().TexProjectInfo("local", localPath(chapter))
	if err != nil || project.Main != localPath(main) {
		t.Fatalf("parent main = %q, err = %v", project.Main, err)
	}
}
