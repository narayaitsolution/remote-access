package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLocalFileKind(t *testing.T) {
	dir := t.TempDir()
	type fileCase struct {
		name, contents, kind string
		size                 int64
		mode                 os.FileMode
	}
	cases := []fileCase{
		{name: "main.go", contents: "package main\n", kind: "text"},
		{name: "main.ts", contents: "export const count = 0;\n", kind: "text"},
		{name: "README", contents: "read this\n", kind: "text"},
		{name: "unknown.custom", contents: utf16LEBOM + "a\x00b\x00", kind: "text"},
		{name: "unknown-binary.custom", contents: "\x00\x00\xff", kind: "app"},
		{name: "manual.pdf", kind: "viewer", size: maxViewBytes},
		{name: "photo.AVIF", kind: "viewer"},
		{name: "large.png", kind: "app", size: maxViewBytes + 1},
		{name: "large.txt", kind: "app", size: maxLocalEditBytes + 1},
		{name: "letter.rtf", contents: "{\\rtf1 text}", kind: "office"},
		{name: "sheet.ods", kind: "office"},
		{name: "archive.tar", kind: "app"},
		{name: "song.mp3", contents: "ID3", kind: "app"},
		{name: "movie.mp4", kind: "app"},
		{name: "script.js", contents: "console.log('hello');\n", kind: "text"},
		{name: "large.cmd", kind: "program", size: maxLocalEditBytes + 1},
		{name: "photo.jpg.exe", contents: "misleading", kind: "program"},
		{name: "setup.msi", kind: "program"},
		{name: "link.lnk", kind: "program"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, fileCase{name: "native-binary", contents: "\x00\x00\xff", kind: "program", mode: 0o700})
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			mode := test.mode
			if mode == 0 {
				mode = 0o600
			}
			file := filepath.Join(dir, test.name)
			if err := os.WriteFile(file, []byte(test.contents), mode); err != nil {
				t.Fatal(err)
			}
			if test.size != 0 {
				if err := os.Truncate(file, test.size); err != nil {
					t.Fatal(err)
				}
			}
			kind, err := (&App{}).LocalFileKind(localPath(file))
			if err != nil || kind != test.kind {
				t.Fatalf("LocalFileKind = %q, %v; want %q", kind, err, test.kind)
			}
		})
	}
}

func TestOpenLocalFileConfirmation(t *testing.T) {
	app := &App{}
	dir := t.TempDir()
	var opened []string
	originalOpen := openLocalFileWithDefault
	openLocalFileWithDefault = func(path string, office bool) error {
		opened = append(opened, path)
		return nil
	}
	t.Cleanup(func() { openLocalFileWithDefault = originalOpen })
	for _, name := range []string{"photo.jpg.exe", "script.cmd", "letter.docx"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("echo hello\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"photo.jpg.exe", "script.cmd"} {
		file := localPath(filepath.Join(dir, name))
		err := app.OpenLocalFile(file, false)
		if err == nil || !strings.HasPrefix(err.Error(), "confirm:") {
			t.Fatalf("OpenLocalFile(%q, false) = %v; want confirm error", name, err)
		}
	}
	for _, file := range []string{dir, filepath.Join(dir, "missing.txt")} {
		if err := app.OpenLocalFile(localPath(file), true); err == nil {
			t.Fatalf("OpenLocalFile(%q, true) accepted a non-file", file)
		}
	}
	if len(opened) != 0 {
		t.Fatalf("opened files without authorization: %v", opened)
	}
	for _, name := range []string{"photo.jpg.exe", "letter.docx"} {
		file := filepath.Join(dir, name)
		if err := app.OpenLocalFile(localPath(file), name == "photo.jpg.exe"); err != nil {
			t.Fatal(err)
		}
		if got := opened[len(opened)-1]; got != file {
			t.Fatalf("opened %q, want original file %q", got, file)
		}
	}
}

func TestLocalFileWindowsNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path rules")
	}
	t.Setenv("PATHEXT", ".EXE;.CUSTOM")
	originalOpen := openLocalFileWithDefault
	openLocalFileWithDefault = func(path string, office bool) error {
		t.Fatalf("unexpected attempt to launch %q", path)
		return nil
	}
	t.Cleanup(func() { openLocalFileWithDefault = originalOpen })
	dir := t.TempDir()
	for _, name := range []string{"a.EXE", "a.txt", "script.custom"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("text\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app := &App{}
	for _, name := range []string{"a.EXE ", "a.EXE. ", "script.custom"} {
		kind, err := app.LocalFileKind(localPath(filepath.Join(dir, name)))
		if err != nil || kind != "program" {
			t.Errorf("LocalFileKind(%q) = %q, %v; want program", name, kind, err)
		}
		if err := app.OpenLocalFile(localPath(filepath.Join(dir, name)), false); err == nil || !strings.HasPrefix(err.Error(), "confirm:") {
			t.Errorf("OpenLocalFile(%q, false) = %v; want confirm error", name, err)
		}
	}
	stream := filepath.Join(dir, "a.txt:b.exe")
	if err := os.WriteFile(stream, []byte("alternate stream"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.LocalFileKind(localPath(stream)); err == nil {
		t.Error("LocalFileKind accepted an alternate data stream")
	}
	if err := app.OpenLocalFile(localPath(stream), true); err == nil {
		t.Error("OpenLocalFile accepted an alternate data stream")
	}
}
