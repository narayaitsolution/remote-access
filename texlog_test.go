package main

import "testing"

func TestTexLogFormats(t *testing.T) {
	log := `(./paper.tex
Package example Warning: Citation missing
(example)                on input line 12.
Overfull \hbox (2.0pt too wide) in paragraph at lines 13--14
! Undefined control sequence.
l.17 \oops
./chapter.tex:22: Undefined control sequence.
./chapter.tex:22: Undefined control sequence.
error: refs.tex:9: Bad syntax
WARN - missing reference
Repeated entry---line 7 of file refs.bib
)
`
	issues := parseTexLog(log, "/project")
	if len(issues) != 7 {
		t.Fatalf("%+v", issues)
	}
	if issues[0].File != "/project/paper.tex" || issues[0].Line != 17 || issues[0].Severity != "error" {
		t.Fatalf("%+v", issues[0])
	}
	if issues[1].File != "/project/chapter.tex" || issues[1].Line != 22 {
		t.Fatalf("%+v", issues[1])
	}
	if issues[2].File != "/project/refs.tex" || issues[2].Line != 9 {
		t.Fatalf("%+v", issues[2])
	}
	if issues[4].Severity != "warning" || issues[4].Line != 12 {
		t.Fatalf("%+v", issues[4])
	}
	if issues[6].Severity != "info" || issues[6].Line != 13 {
		t.Fatalf("%+v", issues[6])
	}
}

func TestTexLogShowsTectonicErrorOnce(t *testing.T) {
	log := `error: main.tex:8: Undefined control sequence
error: something bad happened inside XeTeX; its output follows:
main.tex:8: Undefined control sequence.
error: the XeTeX engine had an unrecoverable error
`
	issues := parseTexLog(log, "/project")
	if len(issues) != 1 || issues[0].Line != 8 {
		t.Fatalf("%+v", issues)
	}
}
