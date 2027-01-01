package main

import (
	"strings"
	"testing"
)

func TestPaperFormatting(t *testing.T) {
	paper := Paper{Title: "A &amp; B Research {test}", Authors: []string{"Anne Example"}, Year: 2024, DOI: "https://doi.org/10.1234/test", Type: "article", Abstract: "<p>First</p> " + strings.Repeat("x", 2000)}
	if !finalizePaper(&paper, true) {
		t.Fatal("paper discarded")
	}
	if !strings.HasPrefix(paper.Title, "[RETRACTED]") || len([]rune(paper.Abstract)) != 1500 || !strings.HasPrefix(paper.Bibtex, "@article{example2024research,") || !strings.Contains(paper.Bibtex, `A \& B Research \{test\}`) {
		t.Fatalf("%+v", paper)
	}
	if finalizePaper(&Paper{URL: "javascript:alert(1)"}, false) {
		t.Fatal("unsafe URL accepted")
	}
	if abstract := openAlexAbstract(map[string][]int{"world": {1}, "Hello": {0}}); strings.TrimSpace(abstract) != "Hello world" {
		t.Fatalf("%q", abstract)
	}
}

func TestPaperQueryRejectsPrivateInput(t *testing.T) {
	app := NewApp()
	for _, query := range []string{"name@example.com", "C:\\Users\\me\\paper.tex", "draft.pdf", ""} {
		if _, err := app.SearchPapers(query, 5); err == nil {
			t.Errorf("accepted invalid query %q", query)
		}
	}
	for _, limit := range []int{0, 21} {
		if _, err := app.SearchPapers("scholarly papers", limit); err == nil {
			t.Errorf("accepted invalid limit %d", limit)
		}
	}
}
