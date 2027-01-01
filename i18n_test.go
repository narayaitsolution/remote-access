package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every t('…') text in the UI must have an English translation.
func TestUITextsHaveEnglish(t *testing.T) {
	translations, err := filepath.Glob(filepath.Join("frontend", "src", "i18n-en*.ts"))
	if err != nil {
		t.Fatal(err)
	}
	var english strings.Builder
	for _, f := range translations {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		english.WriteByte('\n')
		english.Write(src)
	}
	call := regexp.MustCompile(`\bt(?:In)?\((?:[a-z]+, )?'((?:[^'\\n]|\.)*)'`)
	files, _ := filepath.Glob(filepath.Join("frontend", "src", "*.ts"))
	n := 0
	for _, f := range files {
		if strings.HasPrefix(filepath.Base(f), "i18n-en") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range call.FindAllStringSubmatch(string(src), -1) {
			n++
			if !strings.Contains(english.String(), "\n  '"+m[1]+"': ") {
				t.Errorf("%s: no English text for '%s'", filepath.Base(f), m[1])
			}
		}
	}
	if n < 100 {
		t.Errorf("only %d t() calls found; is the pattern still right?", n)
	}
}

func TestLangFromLocale(t *testing.T) {
	for in, want := range map[string]string{"id-ID": "id", "id": "id", "in_ID.UTF-8": "id", "en-US": "en", "nl-NL": "en", "": "en"} {
		if got := langFromLocale(in); got != want {
			t.Errorf("langFromLocale(%q) = %q, want %q", in, got, want)
		}
	}
	if resolveLang("en") != "en" || resolveLang("id") != "id" {
		t.Error("explicit language not kept")
	}
}
