package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type TexOutlineItem struct {
	File  string `json:"file"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Level int    `json:"level"`
}

type TexLabel struct {
	Name string `json:"name"`
	File string `json:"file"`
	Line int    `json:"line"`
}

type TexCite struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Author string `json:"author"`
	Year   string `json:"year"`
	File   string `json:"file"`
	Line   int    `json:"line"`
}

type TexProject struct {
	Main      string           `json:"main"`
	Files     []string         `json:"files"`
	Labels    []TexLabel       `json:"labels"`
	Cites     []TexCite        `json:"cites"`
	Outline   []TexOutlineItem `json:"outline"`
	Truncated bool             `json:"truncated"`
}

type texProjectFS struct {
	open func(string, string) (io.ReadCloser, error)
	stat func(string) (os.FileInfo, error)
	real func(string) (string, error)
	list func(context.Context, string) ([]string, error)
}

const (
	texProjectFileLimit = 200
	texProjectBytes     = 2 * 1024 * 1024
)

func texPathWithin(root, filename string) bool {
	return root == filename || strings.HasPrefix(filename, strings.TrimSuffix(root, "/")+"/")
}

func texFileSystem(ctx context.Context, s *Session) (texProjectFS, func(), error) {
	if s.ID != "local" {
		client, closeClient, err := texSFTP(ctx, s)
		if err != nil {
			return texProjectFS{}, nil, err
		}
		return texProjectFS{
			open: func(_, name string) (io.ReadCloser, error) { return client.Open(name) },
			stat: client.Stat,
			real: client.RealPath,
			list: func(ctx context.Context, folder string) ([]string, error) {
				entries, err := client.ReadDirContext(ctx, folder)
				names := make([]string, 0, min(len(entries), texProjectFileLimit+1))
				for _, entry := range entries {
					if !entry.IsDir() && strings.EqualFold(path.Ext(entry.Name()), ".tex") {
						names = append(names, entry.Name())
					}
					if len(names) > texProjectFileLimit {
						break
					}
				}
				slices.Sort(names)
				return names, err
			},
		}, closeClient, nil
	}
	return texProjectFS{
		open: openLocalTexProject,
		stat: func(name string) (os.FileInfo, error) { return os.Stat(nativePath(name)) },
		real: func(name string) (string, error) {
			real, err := filepath.EvalSymlinks(nativePath(name))
			if err != nil {
				return "", err
			}
			return localPath(real), nil
		},
		list: localTexCandidates,
	}, func() {}, nil
}

func openLocalTexProject(folder, filename string) (io.ReadCloser, error) {
	root, err := os.OpenRoot(nativePath(folder))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	relative, err := filepath.Rel(nativePath(folder), nativePath(filename))
	if err != nil {
		return nil, err
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err == nil {
			err = os.ErrInvalid
		}
		return nil, err
	}
	return file, nil
}

func localTexCandidates(ctx context.Context, folder string) ([]string, error) {
	dir, err := os.Open(nativePath(folder))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var names []string
	for ctx.Err() == nil && len(names) <= texProjectFileLimit {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(path.Ext(entry.Name()), ".tex") {
				names = append(names, entry.Name())
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	return names, ctx.Err()
}

type texProjectScan struct {
	ctx       context.Context
	fs        texProjectFS
	cache     map[string]string
	truncated bool
}

func (a *App) TexProjectInfo(id, filename string) (TexProject, error) {
	s, err := a.session(id)
	if err != nil {
		return TexProject{}, err
	}
	if !path.IsAbs(filename) {
		return TexProject{}, errors.New(L("jalur proyek TeX tidak valid", "invalid TeX project path"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fs, closeFS, err := texFileSystem(ctx, s)
	if err != nil {
		return TexProject{}, err
	}
	defer closeFS()
	scan := texProjectScan{ctx: ctx, fs: fs, cache: make(map[string]string)}
	project, err := scan.project(path.Clean(filename))
	if err != nil {
		return project, fmt.Errorf(L("gagal membaca proyek TeX: %w", "read TeX project: %w"), err)
	}
	return project, nil
}

var texMagicRoot = regexp.MustCompile(`(?i)^%[\t ]*!TeX[\t ]+root[\t ]*=[\t ]*(.+)$`)

func (s *texProjectScan) project(filename string) (TexProject, error) {
	result := TexProject{Files: []string{}, Outline: []TexOutlineItem{}, Labels: []TexLabel{}, Cites: []TexCite{}}
	folder := path.Dir(filename)
	root := texParentFolder(texParentFolder(folder))
	source, _, err := s.read(root, filename)
	if err != nil {
		return result, err
	}
	main := s.findMain(filename, root, source)
	if main == "" && strings.EqualFold(path.Ext(filename), ".tex") {
		main = filename
	}
	result.Main = main
	entry := main
	if entry == "" {
		entry = filename
	}
	visit := texProjectVisit{scan: s, root: path.Dir(entry), seen: make(map[string]bool), result: &result}
	visit.walk(entry)
	result.Truncated = s.truncated || s.ctx.Err() != nil
	return result, nil
}

func texParentFolder(folder string) string {
	if len(folder) == 3 && folder[0] == '/' && folder[2] == ':' || strings.HasPrefix(folder, "/UNC/") && strings.Count(folder, "/") == 3 {
		return folder
	}
	return path.Dir(folder)
}

func (s *texProjectScan) read(root, filename string) (string, string, error) {
	if err := s.ctx.Err(); err != nil {
		return "", "", err
	}
	if !texPathWithin(root, filename) {
		return "", "", os.ErrPermission
	}
	realRoot, err := s.fs.real(root)
	if err != nil {
		return "", "", err
	}
	realFile, err := s.fs.real(filename)
	if err != nil {
		return "", "", err
	}
	if !texPathWithin(realRoot, realFile) {
		return "", "", os.ErrPermission
	}
	if source, found := s.cache[realFile]; found {
		return source, realFile, nil
	}
	if len(s.cache) >= texProjectFileLimit {
		s.truncated = true
		return "", "", errors.New(L("terlalu banyak berkas TeX", "too many TeX files"))
	}
	info, err := s.fs.stat(realFile)
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() {
		return "", "", os.ErrInvalid
	}
	if info.Size() > texProjectBytes {
		s.truncated = true
		return "", "", errors.New(L("berkas TeX terlalu besar", "TeX file is too large"))
	}
	file, err := s.fs.open(realRoot, realFile)
	if err != nil {
		return "", "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(texContextReader{s.ctx, file}, texProjectBytes+1))
	if err != nil {
		return "", "", err
	}
	if len(data) > texProjectBytes {
		s.truncated = true
		return "", "", errors.New(L("berkas TeX terlalu besar", "TeX file is too large"))
	}
	source := string(data)
	s.cache[realFile] = source
	return source, realFile, nil
}

func (s *texProjectScan) findMain(filename, root, source string) string {
	for token := range texCommands(source) {
		if token.name != "!root" {
			continue
		}
		main := texPath(path.Dir(filename), strings.Trim(strings.TrimSpace(token.value), "\""))
		if strings.EqualFold(path.Ext(main), ".tex") {
			if _, _, err := s.read(root, main); err == nil {
				return main
			}
		}
		break
	}
	if strings.EqualFold(path.Ext(filename), ".tex") && texDocumentClass(source) {
		return filename
	}
	for folder := path.Dir(filename); s.ctx.Err() == nil; folder = texParentFolder(folder) {
		names, err := s.fs.list(s.ctx, folder)
		if err != nil {
			s.truncated = true
		}
		for _, name := range names {
			if path.Base(name) != name {
				continue
			}
			if len(s.cache) >= texProjectFileLimit || s.ctx.Err() != nil {
				s.truncated = true
				return ""
			}
			candidate := path.Join(folder, name)
			data, _, err := s.read(folder, candidate)
			if err != nil || !texDocumentClass(data) {
				continue
			}
			probe := TexProject{}
			visit := texProjectVisit{scan: s, root: folder, seen: make(map[string]bool), result: &probe, target: filename}
			if visit.walk(candidate) {
				return candidate
			}
		}
		if folder == root || folder == texParentFolder(folder) {
			break
		}
	}
	return ""
}

type texProjectVisit struct {
	scan   *texProjectScan
	root   string
	seen   map[string]bool
	result *TexProject
	target string
}

func (v *texProjectVisit) walk(filename string) bool {
	if filename == v.target {
		return true
	}
	if v.scan.ctx.Err() != nil || v.seen[filename] {
		return false
	}
	if len(v.seen) >= texProjectFileLimit {
		v.scan.truncated = true
		return false
	}
	v.seen[filename] = true
	v.result.Files = append(v.result.Files, filename)
	source, real, err := v.scan.read(v.root, filename)
	if err != nil {
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, os.ErrNotExist) {
			v.scan.truncated = true
		}
		return false
	}
	if real != filename && v.seen[real] {
		return false
	}
	v.seen[real] = true
	if strings.EqualFold(path.Ext(filename), ".bib") {
		v.result.Cites = append(v.result.Cites, parseTexBib(source, filename)...)
		return false
	}
	for command := range texCommands(source) {
		if v.scan.ctx.Err() != nil {
			break
		}
		switch command.name {
		case "input", "include", "subfile", "bibliography", "addbibresource":
			extension := ".tex"
			if command.name == "bibliography" || command.name == "addbibresource" {
				extension = ".bib"
			}
			for name := range strings.SplitSeq(command.value, ",") {
				name = strings.TrimSpace(name)
				if name == "" || strings.ContainsAny(name, "\\\x00\n\r{}") {
					continue
				}
				if path.Ext(name) == "" {
					name += extension
				}
				include := texPath(path.Dir(filename), name)
				if !texPathWithin(v.root, include) {
					if !v.seen[include] && len(v.seen) < texProjectFileLimit {
						v.seen[include] = true
						v.result.Files = append(v.result.Files, include)
					}
					continue
				}
				if !path.IsAbs(name) && path.Dir(filename) != v.root && include != v.target {
					fromMain := texPath(v.root, name)
					if _, err := v.scan.fs.stat(include); errors.Is(err, os.ErrNotExist) && texPathWithin(v.root, fromMain) {
						include = fromMain
					}
				}
				if v.walk(include) {
					return true
				}
			}
		default:
			if v.target == "" {
				v.record(filename, command)
			}
		}
	}
	return false
}

var texSectionLevels = map[string]int{"part": 0, "chapter": 1, "section": 2, "subsection": 3, "subsubsection": 4, "paragraph": 5, "subparagraph": 6}

func (v *texProjectVisit) record(filename string, command texToken) {
	kind, title := command.name, command.value
	level, section := texSectionLevels[kind]
	if !section {
		switch kind {
		case "label":
			v.result.Labels = append(v.result.Labels, TexLabel{title, filename, command.line})
		case "begin":
			kind = strings.TrimSuffix(title, "*")
			if kind != "figure" && kind != "table" {
				return
			}
		default:
			return
		}
	}
	v.result.Outline = append(v.result.Outline, TexOutlineItem{filename, title, kind, command.line, level})
}
