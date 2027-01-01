package main

import (
	"errors"
	"os"
	"path"
	"slices"
	"strings"
)

var texAuxExtensions = []string{".aux", ".log", ".out", ".toc", ".lof", ".lot", ".bbl", ".blg", ".bcf", ".run.xml",
	".fls", ".fdb_latexmk", ".nav", ".snm", ".vrb", ".synctex.gz"}

// RemoveTexAux deletes only regular build files that belong to the main file.
func (a *App) RemoveTexAux(id, main string, names []string) error {
	s, err := a.session(id)
	if err != nil {
		return err
	}
	main = path.Clean(main)
	if !path.IsAbs(main) {
		return errors.New(L("berkas utama TeX tidak valid", "invalid TeX main file"))
	}
	stem := strings.TrimSuffix(path.Base(main), path.Ext(main))
	for _, name := range names {
		extension, ok := strings.CutPrefix(name, stem)
		if !ok || !slices.Contains(texAuxExtensions, extension) {
			return errors.New(L("bukan file bantu LaTeX: ", "not a LaTeX auxiliary file: ") + name)
		}
	}
	for _, name := range names {
		if err := s.removeRegular(path.Join(path.Dir(main), name)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Session) removeRegular(name string) error {
	notRegular := errors.New(L("bukan file biasa: ", "not a regular file: ") + path.Base(name))
	if s.ID == "local" {
		info, err := os.Lstat(nativePath(name))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return notRegular
		}
		return os.Remove(nativePath(name))
	}
	client, err := s.getSFTP()
	if err != nil {
		return err
	}
	info, err := client.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return notRegular
	}
	return client.Remove(name)
}
