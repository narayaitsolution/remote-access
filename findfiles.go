package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

type FindQuery struct {
	ReqID     string `json:"reqId"`
	Dir       string `json:"dir"`
	Pattern   string `json:"pattern"`
	Glob      string `json:"glob"`
	Regex     bool   `json:"regex"`
	MatchCase bool   `json:"matchCase"`
	WholeWord bool   `json:"wholeWord"`
	Recursive bool   `json:"recursive"`
}

type FindMatch struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
	Length int    `json:"length"`
	Text   string `json:"text"`
}

type FindResult struct {
	Matches   []FindMatch `json:"matches"`
	Files     int         `json:"files"`
	Truncated bool        `json:"truncated"`
}

type findRequest struct {
	cancel context.CancelFunc
}

const (
	findTimeout    = 2 * time.Minute
	findWorkers    = 6
	maxFindMatches = 2000
	// Candidates per line before the whole word filter; keeps memory bounded.
	maxWordCandidates = 200000
)

type fileSearch struct {
	query   FindQuery
	pattern *regexp.Regexp
	globs   []string
	ctx     context.Context
	cancel  context.CancelFunc
	client  *sftp.Client
	jobs    chan string
	mu      sync.Mutex
	result  FindResult
}

func (a *App) CancelFind(reqID string) {
	a.findMu.Lock()
	defer a.findMu.Unlock()
	if req := a.finds[reqID]; req != nil {
		req.cancel()
	}
}

func compileFindPattern(q FindQuery) (*regexp.Regexp, []string, error) {
	var globs []string
	if strings.TrimSpace(q.Glob) != "" {
		for glob := range strings.SplitSeq(strings.ToLower(q.Glob), ";") {
			glob = strings.TrimSpace(glob)
			if _, err := path.Match(glob, ""); err != nil {
				return nil, nil, fmt.Errorf(L("glob tidak valid %q: %w", "invalid glob %q: %w"), glob, err)
			}
			globs = append(globs, glob)
		}
	}
	pattern := q.Pattern
	if pattern == "" {
		return nil, globs, nil
	}
	if !q.Regex {
		pattern = regexp.QuoteMeta(pattern)
	}
	if !q.MatchCase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, nil, fmt.Errorf(L("regex tidak valid: %w", "invalid regex: %w"), err)
	}
	return re, globs, nil
}

func (a *App) FindInFiles(id string, q FindQuery) (FindResult, error) {
	search := fileSearch{query: q, result: FindResult{Matches: []FindMatch{}}}
	pattern, globs, err := compileFindPattern(q)
	if err != nil || pattern == nil {
		return search.result, err
	}
	search.pattern, search.globs = pattern, globs
	s, err := a.session(id)
	if err != nil {
		return search.result, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), findTimeout)
	defer cancel()
	search.ctx, search.cancel = ctx, cancel
	defer a.registerFind(q.ReqID, cancel)()
	client, closeConnection, err := a.openFindConnection(ctx, s, id)
	if err != nil {
		return search.result, err
	}
	defer closeConnection()
	search.client = client
	err = search.run()
	return search.result, err
}

func (a *App) registerFind(id string, cancel context.CancelFunc) func() {
	req := &findRequest{cancel: cancel}
	a.findMu.Lock()
	if a.finds == nil {
		a.finds = map[string]*findRequest{}
	}
	if old := a.finds[id]; old != nil {
		old.cancel()
	}
	a.finds[id] = req
	a.findMu.Unlock()
	return func() {
		a.findMu.Lock()
		if a.finds[id] == req {
			delete(a.finds, id)
		}
		a.findMu.Unlock()
	}
}

func (a *App) openFindConnection(ctx context.Context, s *Session, id string) (*sftp.Client, func(), error) {
	if id == "local" {
		return nil, func() {}, nil
	}
	s.mu.Lock()
	profile, password, connected := s.prof, s.pw, s.state == stateConnected
	s.mu.Unlock()
	if !connected {
		return nil, nil, errors.New(L("tidak terhubung", "not connected"))
	}
	// A dedicated connection lets cancellation leave other SFTP users alone.
	sshClient, err := a.dialContext(ctx, profile, password)
	if err != nil {
		return nil, nil, err
	}
	client, err := sftp.NewClient(sshClient, sftp.UseConcurrentReads(true))
	if err != nil {
		sshClient.Close()
		return nil, nil, err
	}
	return client, func() {
		sshClient.Close()
		client.Close()
	}, nil
}

func (search *fileSearch) run() error {
	search.jobs = make(chan string)
	var wg sync.WaitGroup
	for range findWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range search.jobs {
				if search.ctx.Err() != nil {
					return
				}
				search.searchFile(p)
			}
		}()
	}
	var err error
	if search.client == nil {
		err = search.walkLocal()
	} else if st, statErr := search.client.Lstat(search.query.Dir); statErr == nil && st.IsDir() {
		search.walkRemote(search.query.Dir)
	}
	close(search.jobs)
	wg.Wait()
	if search.ctx.Err() != nil {
		search.result.Truncated = true
	}
	search.sortMatches()
	return err
}

func (search *fileSearch) enqueue(p string, size int64) {
	if size > maxEditBytes || !findGlob(search.globs, path.Base(p)) {
		return
	}
	select {
	case search.jobs <- p:
	case <-search.ctx.Done():
	}
}

func (search *fileSearch) walkLocal() error {
	root := nativePath(search.query.Dir)
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if search.ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && (!search.query.Recursive || skipFindDir(d.Name())) {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			if st, err := d.Info(); err == nil {
				search.enqueue(localPath(p), st.Size())
			}
		}
		return nil
	})
}

func (search *fileSearch) walkRemote(dir string) {
	if search.ctx.Err() != nil {
		return
	}
	entries, err := search.client.ReadDirContext(search.ctx, dir)
	if err != nil {
		return
	}
	for _, st := range entries {
		if search.ctx.Err() != nil {
			return
		}
		name := st.Name()
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			continue
		}
		p := path.Join(dir, name)
		if st.IsDir() && search.query.Recursive && !skipFindDir(st.Name()) {
			search.walkRemote(p)
		} else if st.Mode().IsRegular() {
			search.enqueue(p, st.Size())
		}
	}
}

func (search *fileSearch) searchFile(p string) {
	content, err := readFindFile(search.client, p)
	if err != nil {
		return
	}
	search.mu.Lock()
	search.result.Files++
	search.mu.Unlock()
	lineNo := 0
	for line := range findLines(content) {
		lineNo++
		if search.ctx.Err() != nil {
			return
		}
		search.searchLine(p, line, lineNo)
	}
}

func (search *fileSearch) searchLine(p, line string, lineNo int) {
	col, previous := 1, 0
	for _, span := range search.matches(line) {
		col += utf16Length(line[previous:span[0]])
		previous = span[0]
		match := FindMatch{Path: p, Line: lineNo, Col: col,
			Length: utf16Length(line[span[0]:span[1]]), Text: matchPreview(line, span[0])}
		search.collect(match)
		if search.ctx.Err() != nil {
			return
		}
	}
}

func (search *fileSearch) matches(line string) [][]int {
	if !search.query.WholeWord {
		return search.pattern.FindAllStringIndex(line, maxFindMatches)
	}
	spans := search.pattern.FindAllStringIndex(line, maxWordCandidates)
	return slices.DeleteFunc(spans, func(span []int) bool { return !wholeWord(line, span[0], span[1]) })
}

func (search *fileSearch) collect(match FindMatch) {
	search.mu.Lock()
	defer search.mu.Unlock()
	if len(search.result.Matches) < maxFindMatches {
		search.result.Matches = append(search.result.Matches, match)
	}
	if len(search.result.Matches) == maxFindMatches {
		search.result.Truncated = true
		search.cancel()
	}
}

func (search *fileSearch) sortMatches() {
	sort.Slice(search.result.Matches, func(i, j int) bool {
		a, b := search.result.Matches[i], search.result.Matches[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
}

func skipFindDir(name string) bool {
	return name == ".git" || name == "node_modules"
}

func findLines(text string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for {
			i := strings.IndexAny(text, "\r\n")
			if i < 0 {
				yield(text)
				return
			}
			if !yield(text[:i]) {
				return
			}
			if strings.HasPrefix(text[i:], "\r\n") {
				i++
			}
			text = text[i+1:]
		}
	}
}

func findGlob(globs []string, name string) bool {
	if len(globs) == 0 {
		return true
	}
	name = strings.ToLower(name)
	for _, glob := range globs {
		if ok, _ := path.Match(glob, name); ok {
			return true
		}
	}
	return false
}

func readFindFile(c *sftp.Client, p string) (string, error) {
	var f io.ReadCloser
	var err error
	if c == nil {
		f, err = os.Open(nativePath(p))
	} else {
		f, err = c.Open(p)
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxEditBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxEditBytes {
		return "", errors.New(L("file terlalu besar", "file too large"))
	}
	content, _, err := decodeText(b, "")
	return content, err
}

func wholeWord(line string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(line[:start])
	after, _ := utf8.DecodeRuneInString(line[end:])
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	return !word(before) && !word(after)
}

func utf16Length(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}

func matchPreview(line string, start int) string {
	from := start
	for range 100 {
		if from == 0 {
			break
		}
		_, size := utf8.DecodeLastRuneInString(line[:from])
		from -= size
	}
	to, n := len(line), 0
	for i := range line[from:] {
		if n == 300 {
			to = from + i
			break
		}
		n++
	}
	for n < 300 && from > 0 {
		_, size := utf8.DecodeLastRuneInString(line[:from])
		from -= size
		n++
	}
	return strings.Clone(line[from:to])
}
