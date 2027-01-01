package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type TexStatus struct {
	Engine      string   `json:"engine"`
	Engines     []string `json:"engines"`
	Version     string   `json:"version"`
	Installable bool     `json:"installable"`
}

type TexIssue struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type TexBuildRequest struct {
	ReqID  string `json:"reqId"`
	Main   string `json:"main"`
	Engine string `json:"engine"`
}

type TexBuildResult struct {
	OK        bool       `json:"ok"`
	PDF       string     `json:"pdf"`
	Log       string     `json:"log"`
	Issues    []TexIssue `json:"issues"`
	Sync      bool       `json:"sync"`
	Cancelled bool       `json:"cancelled"`
}

type texOperations struct {
	mu       sync.Mutex
	active   map[string]*texRequest
	warmed   map[string]bool
	stopping bool
}

type texRequest struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (t *texOperations) register(id string, timeout time.Duration) (context.Context, func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopping || t.active[id] != nil || id == "" {
		return nil, nil, errors.New(L("permintaan TeX tidak tersedia", "TeX request unavailable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	if t.active == nil {
		t.active = make(map[string]*texRequest)
	}
	request := &texRequest{cancel: cancel, done: make(chan struct{})}
	t.active[id] = request
	return ctx, func() {
		cancel()
		t.mu.Lock()
		delete(t.active, id)
		t.mu.Unlock()
		close(request.done)
	}, nil
}

func (t *texOperations) stop() {
	t.mu.Lock()
	t.stopping = true
	pending := make([]*texRequest, 0, len(t.active))
	for _, request := range t.active {
		request.cancel()
		pending = append(pending, request)
	}
	t.mu.Unlock()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for _, request := range pending {
		select {
		case <-request.done:
		case <-timeout.C:
			return
		}
	}
}

func (t *texOperations) texTimeout(id, engine, executable string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if engine == "tectonic" && !t.warmed[id+"\x00"+executable] {
		return 15 * time.Minute
	}
	return 5 * time.Minute
}

func (t *texOperations) markTectonicReady(id, executable string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.warmed == nil {
		t.warmed = make(map[string]bool)
	}
	t.warmed[id+"\x00"+executable] = true
}

func (a *App) CancelTexBuild(reqID string) {
	a.tex.mu.Lock()
	defer a.tex.mu.Unlock()
	if request := a.tex.active["build:"+reqID]; request != nil {
		request.cancel()
	}
}

var texPrograms = []string{"latexmk", "tectonic", "pdflatex", "xelatex", "lualatex", "biber", "bibtex"}

const texRemotePath = `for d in /usr/local/texlive/*/bin/* "$HOME"/texlive/*/bin/* "$HOME"/texlive/bin/* "$HOME"/.local/bin "$HOME"/bin /Library/TeX/texbin; do if [ -d "$d" ]; then PATH="$PATH:$d"; fi; done; export PATH; `

func texDetect(ctx context.Context, s *Session) (map[string]string, error) {
	programs := make(map[string]string)
	if s.ID == "local" {
		for _, name := range texPrograms {
			if found, err := exec.LookPath(name); err == nil && texExecutable(found) {
				programs[name] = found
			}
		}
		if programs["tectonic"] == "" {
			if found, err := installedTectonic(); err == nil {
				programs["tectonic"] = found
			}
		}
		return programs, nil
	}
	command := texRemotePath + `for p in latexmk tectonic pdflatex xelatex lualatex biber bibtex; do f=$(command -v "$p") && printf '%s\t%s\n' "$p" "$f"; done; true`
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var output texOutput
	if err := texSSH(ctx, s, command, &output, false); err != nil {
		return nil, err
	}
	for _, line := range strings.Split(output.String(), "\n") {
		name, value, ok := strings.Cut(line, "\t")
		if ok && strings.HasPrefix(value, "/") && !strings.ContainsAny(value, "\x00\r") {
			programs[name] = value
		}
	}
	return programs, nil
}

func texExecutable(filename string) bool {
	return filepath.IsAbs(filename) && (runtime.GOOS != "windows" || strings.EqualFold(filepath.Ext(filename), ".exe"))
}

func (a *App) TexCheck(id string) (TexStatus, error) {
	status := TexStatus{Engines: []string{}, Installable: id == "local" && tectonicAssetForPlatform() != nil}
	s, err := a.session(id)
	if err != nil {
		return status, err
	}
	programs, err := texDetect(context.Background(), s)
	if err != nil {
		return status, err
	}
	for _, name := range texPrograms[:3] {
		if programs[name] != "" {
			status.Engines = append(status.Engines, name)
		}
	}
	if len(status.Engines) != 0 {
		status.Engine = status.Engines[0]
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var output texOutput
		if texRun(ctx, s, "", []string{programs[status.Engine], "--version"}, &output) == nil {
			status.Version, _, _ = strings.Cut(strings.TrimSpace(output.String()), "\n")
		}
	}
	return status, nil
}

func texCommand(programs map[string]string, engine, main string) ([]string, string, error) {
	if engine == "" || engine == "auto" {
		for _, candidate := range []string{"latexmk-pdf", "tectonic", "pdflatex"} {
			if args, selected, err := texCommand(programs, candidate, main); err == nil {
				return args, selected, nil
			}
		}
	}
	if strings.HasPrefix(main, "-") {
		main = "./" + main
	}
	flags := []string{"-interaction=nonstopmode", "-file-line-error", "-synctex=1", "-no-shell-escape"}
	switch engine {
	case "tectonic":
		if programs[engine] != "" {
			return []string{programs[engine], "-X", "compile", "--synctex", "--keep-logs", "--untrusted", main}, engine, nil
		}
	case "latexmk-pdf", "latexmk-xe", "latexmk-lua":
		if programs["latexmk"] != "" {
			mode := map[string]string{"latexmk-pdf": "-pdf", "latexmk-xe": "-xelatex", "latexmk-lua": "-lualatex"}[engine]
			args := []string{programs["latexmk"], "-norc", mode}
			args = append(args, flags...)
			return append(args, main), "latexmk", nil
		}
	case "pdflatex":
		if programs[engine] != "" {
			args := append([]string{programs[engine]}, flags...)
			return append(args, main), engine, nil
		}
	}
	return nil, "", errors.New("notex:" + L("mesin LaTeX tidak tersedia", "LaTeX engine unavailable"))
}

func texRegular(stat func(string) (os.FileInfo, error), filename string) bool {
	info, err := stat(filename)
	return err == nil && info.Mode().IsRegular()
}

func (a *App) TexBuild(id string, request TexBuildRequest) (TexBuildResult, error) {
	result := TexBuildResult{Issues: []TexIssue{}}
	ctx, finish, err := a.tex.register("build:"+request.ReqID, 15*time.Minute)
	if err != nil {
		return result, err
	}
	defer finish()
	s, err := a.session(id)
	if err != nil {
		return result, err
	}
	main := path.Clean(request.Main)
	if request.ReqID == "" || !path.IsAbs(main) || strings.ContainsAny(main, "\x00\r\n") ||
		!strings.EqualFold(path.Ext(main), ".tex") {
		return result, errors.New(L("berkas utama TeX tidak valid", "invalid TeX main file"))
	}
	files, closeFiles, err := texFileSystem(ctx, s)
	if err != nil {
		return result, err
	}
	defer closeFiles()
	if !texRegular(files.stat, main) {
		return result, errors.New(L("berkas utama TeX tidak valid", "invalid TeX main file"))
	}
	programs, err := texDetect(ctx, s)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			result.Cancelled = true
			return result, nil
		}
		return result, err
	}
	if request.Engine == "" {
		request.Engine = a.settings().LatexEngine
	}
	args, engine, err := texCommand(programs, request.Engine, path.Base(main))
	if err != nil {
		return result, err
	}
	buildCtx, cancel := context.WithTimeout(ctx, a.tex.texTimeout(id, engine, args[0]))
	defer cancel()
	stopFiles := context.AfterFunc(buildCtx, closeFiles)
	defer stopFiles()
	ctx = buildCtx
	var output texOutput
	folder := path.Dir(main)
	stem := strings.TrimSuffix(main, path.Ext(main))
	err = texRun(ctx, s, folder, args, &output)
	if err == nil && engine == "pdflatex" {
		err = texBibliography(ctx, s, files, programs, stem, &output)
		for pass := 0; pass < 2 && err == nil; pass++ {
			err = texRun(ctx, s, folder, args, &output)
		}
	}
	result.Cancelled = errors.Is(ctx.Err(), context.Canceled)
	log := output.String()
	result.Issues = parseTexLog(log, folder)
	if len(log) > 200*1024 {
		log = log[len(log)-200*1024:]
	}
	result.Log = log
	if ctx.Err() == nil && texRegular(files.stat, stem+".pdf") {
		result.PDF = stem + ".pdf"
	}
	result.Sync = result.PDF != "" && ctx.Err() == nil && texRegular(files.stat, stem+".synctex.gz")
	noPages := strings.Contains(log, "No pages of output")
	result.OK = err == nil && result.PDF != "" && !noPages
	if result.OK && engine == "tectonic" {
		a.tex.markTectonicReady(id, args[0])
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = errors.New(L("waktu kompilasi TeX habis", "TeX build timed out"))
	}
	if !result.OK && !result.Cancelled {
		addTexBuildError(&result, err)
	}
	return result, nil
}

func addTexBuildError(result *TexBuildResult, err error) {
	if len(result.Issues) > 0 && result.Issues[0].Severity == "error" {
		return
	}
	message := L("kompilasi TeX tidak menghasilkan PDF", "TeX build did not produce a PDF")
	if err != nil {
		message = fmt.Sprintf(L("kompilasi TeX gagal: %v", "TeX build failed: %v"), err)
	}
	result.Issues = append([]TexIssue{{Severity: "error", Message: message}}, result.Issues[:min(499, len(result.Issues))]...)
}

func texBibliography(ctx context.Context, s *Session, files texProjectFS, programs map[string]string, stem string, output *texOutput) error {
	name := path.Base(stem)
	if strings.HasPrefix(name, "-") {
		name = "./" + name
	}
	if texRegular(files.stat, stem+".bcf") {
		if programs["biber"] == "" {
			return errors.New(L("Biber diperlukan untuk daftar pustaka", "Biber is required for the bibliography"))
		}
		return texRun(ctx, s, path.Dir(stem), []string{programs["biber"], name}, output)
	}
	file, err := files.open(path.Dir(stem), stem+".aux")
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 2*1024*1024))
	if err != nil {
		return err
	}
	if strings.Contains(string(data), "\\bibdata") {
		if programs["bibtex"] == "" {
			return errors.New(L("BibTeX diperlukan untuk daftar pustaka", "BibTeX is required for the bibliography"))
		}
		return texRun(ctx, s, path.Dir(stem), []string{programs["bibtex"], name}, output)
	}
	return nil
}

const texOutputLimit = 4 * 1024 * 1024

type texOutput struct {
	mu   sync.Mutex
	data []byte
	next int
}

func (o *texOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(p) >= texOutputLimit {
		o.data = append(o.data[:0], p[len(p)-texOutputLimit:]...)
		o.next = 0
		return len(p), nil
	}
	grow := min(texOutputLimit-len(o.data), len(p))
	o.data = append(o.data, p[:grow]...)
	if grow < len(p) {
		written := copy(o.data[o.next:], p[grow:])
		o.next = (o.next + written) % texOutputLimit
		o.next += copy(o.data[o.next:], p[grow+written:])
	}
	return len(p), nil
}

func (o *texOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.data[o.next:]) + string(o.data[:o.next])
}

func texRun(ctx context.Context, s *Session, folder string, args []string, output *texOutput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ID == "local" {
		cmd := exec.Command(args[0], args[1:]...)
		if folder != "" {
			cmd.Dir = nativePath(folder)
		}
		cmd.Stdout, cmd.Stderr = output, output
		stop, err := startTexProcess(cmd)
		if err != nil {
			return fmt.Errorf(L("gagal menjalankan TeX: %w", "start TeX: %w"), err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			stop()
			return err
		case <-ctx.Done():
			stop()
			<-done
			return ctx.Err()
		}
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	command := texRemotePath
	if folder != "" {
		command += "cd " + shellQuote(folder) + " && "
	}
	return texSSH(ctx, s, command+strings.Join(quoted, " "), output, true)
}

func texPath(folder, file string) string {
	file = strings.ReplaceAll(file, "\\", "/")
	if path.IsAbs(file) {
		return path.Clean(file)
	}
	if filepath.VolumeName(filepath.FromSlash(file)) != "" {
		return localPath(file)
	}
	return path.Join(folder, file)
}
