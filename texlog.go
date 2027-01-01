package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	texFileMessage         = regexp.MustCompile(`^(?:(error|warning|note):\s*)?(.+?\.[[:alnum:]]+):(\d+)(?::\d+)?:\s*(.+)$`)
	texLineNumber          = regexp.MustCompile(`^l\.(\d+)\b`)
	texWarningLine         = regexp.MustCompile(`(?i)\b(?:on input line|at lines?|in paragraph at lines?)\s+(\d+)`)
	texWarning             = regexp.MustCompile(`^(LaTeX(?: Font)?|Package [^:]+|Class [^:]+) Warning:\s*(.*)`)
	texWarningContinuation = regexp.MustCompile(`^\([\w@.:-]+\)\s+(.+)$`)
	texBibLine             = regexp.MustCompile(`---line (\d+) of file (.+)$`)
	texBiberMessage        = regexp.MustCompile(`(?:^|> )(ERROR|WARN) - (.+)$`)
	texOpenFile            = regexp.MustCompile(`^\(\s*(?:"([^"]+\.(?:tex|ltx|sty|cls|bib|aux|bbl))"|([^()\s]+\.(?:tex|ltx|sty|cls|bib|aux|bbl)))(?:\s|[()]|$)`)
)

type texLogFile struct {
	name  string
	depth int
}

type texLogParser struct {
	folder         string
	files          []texLogFile
	depth          int
	pending        TexIssue
	warning        bool
	previousLength int
	seen           map[TexIssue]bool
	issues         [3][]TexIssue
}

func parseTexLog(log, folder string) []TexIssue {
	parser := texLogParser{folder: folder, seen: make(map[TexIssue]bool)}
	for line := range strings.SplitSeq(log, "\n") {
		parser.line(strings.TrimRight(line, "\r"))
	}
	parser.flush()
	parser.issues[0] = dropEngineErrors(parser.issues[0])
	issues := make([]TexIssue, 0)
	for _, group := range parser.issues {
		issues = append(issues, group[:min(len(group), 500-len(issues))]...)
	}
	return issues
}

// Tectonic adds general engine errors after the one that has a line number.
func dropEngineErrors(issues []TexIssue) []TexIssue {
	if !slices.ContainsFunc(issues, func(issue TexIssue) bool { return issue.Line > 0 }) {
		return issues
	}
	return slices.DeleteFunc(issues, func(issue TexIssue) bool {
		return issue.Line == 0 && strings.HasPrefix(issue.Message, "error: ") && strings.Contains(issue.Message, "XeTeX")
	})
}

func (p *texLogParser) flush() {
	issue := p.pending
	p.pending = TexIssue{}
	p.warning = false
	if issue.Message == "" {
		return
	}
	if issue.Line == 0 {
		if parts := texWarningLine.FindStringSubmatch(issue.Message); parts != nil {
			issue.Line, _ = strconv.Atoi(parts[1])
		}
	}
	if issue.File != "" {
		issue.File = texPath(p.folder, issue.File)
	}
	issue.Message = strings.TrimSuffix(issue.Message, ".")
	index := 0
	switch issue.Severity {
	case "warning":
		index = 1
	case "info":
		index = 2
	}
	if len(p.issues[index]) < 500 && !p.seen[issue] {
		p.seen[issue] = true
		p.issues[index] = append(p.issues[index], issue)
	}
}

func (p *texLogParser) line(raw string) {
	line := strings.TrimSpace(raw)
	if number := texLineNumber.FindStringSubmatch(line); number != nil && p.pending.Severity == "error" {
		p.pending.Line, _ = strconv.Atoi(number[1])
		p.flush()
		return
	}
	if parts := texBibLine.FindStringSubmatch(line); parts != nil && p.pending.Message != "" && strings.HasPrefix(line, "---line ") {
		p.pending.Line, _ = strconv.Atoi(parts[1])
		p.pending.File = parts[2]
		p.flush()
		return
	}
	issue, warning := texLogMessage(line)
	if issue.Message != "" {
		p.flush()
		if parts := texBibLine.FindStringSubmatch(line); parts != nil {
			issue.Line, _ = strconv.Atoi(parts[1])
			issue.File = parts[2]
		}
		if issue.File == "" && len(p.files) != 0 {
			issue.File = p.files[len(p.files)-1].name
		}
		p.pending, p.warning = issue, warning
		p.previousLength = len(raw)
		return
	}
	if p.warning && line != "" {
		continuation := texWarningContinuation.FindStringSubmatch(line)
		if continuation != nil && len(p.pending.Message) < 4096 {
			p.pending.Message += " " + continuation[1]
			p.previousLength = len(raw)
			return
		}
		if (len(raw) > len(line) && raw[0] == ' ' || p.previousLength >= 79) && !strings.HasPrefix(line, "(") && !strings.HasPrefix(line, ")") && len(p.pending.Message) < 4096 {
			if p.previousLength == 79 && raw[0] != ' ' {
				p.pending.Message += line
			} else {
				p.pending.Message += " " + line
			}
			p.previousLength = len(raw)
			return
		}
	}
	if p.pending.Severity != "error" {
		p.flush()
	}
	p.trackFiles(raw)
}

func texLogMessage(line string) (TexIssue, bool) {
	if parts := texFileMessage.FindStringSubmatch(line); parts != nil {
		number, _ := strconv.Atoi(parts[3])
		severity := parts[1]
		if severity == "" {
			severity = "error"
			if texWarning.MatchString(parts[4]) {
				severity = "warning"
			}
		} else if severity == "note" {
			severity = "info"
		}
		return TexIssue{File: parts[2], Line: number, Severity: severity, Message: parts[4]}, severity == "warning"
	}
	if strings.HasPrefix(line, "! ") {
		return TexIssue{Severity: "error", Message: line[2:]}, false
	}
	if texWarning.MatchString(line) || strings.HasPrefix(line, "Warning--") {
		return TexIssue{Severity: "warning", Message: line}, true
	}
	if strings.HasPrefix(line, "Overfull \\") || strings.HasPrefix(line, "Underfull \\") {
		return TexIssue{Severity: "info", Message: line}, false
	}
	if parts := texBiberMessage.FindStringSubmatch(line); parts != nil {
		severity := "warning"
		if parts[1] == "ERROR" {
			severity = "error"
		}
		return TexIssue{Severity: severity, Message: parts[2]}, false
	}
	for _, prefix := range []string{"I couldn't ", "I found no ", "Illegal, ", "You're missing ", "Repeated entry", "error:"} {
		if strings.HasPrefix(line, prefix) {
			return TexIssue{Severity: "error", Message: line}, false
		}
	}
	if strings.HasPrefix(line, "warning:") {
		return TexIssue{Severity: "warning", Message: line}, true
	}
	return TexIssue{}, false
}

func (p *texLogParser) trackFiles(line string) {
	for offset, character := range line {
		switch character {
		case '(':
			p.depth++
			if parts := texOpenFile.FindStringSubmatch(line[offset:]); parts != nil {
				p.files = append(p.files, texLogFile{name: parts[1] + parts[2], depth: p.depth})
			}
		case ')':
			if len(p.files) != 0 && p.files[len(p.files)-1].depth == p.depth {
				p.files = p.files[:len(p.files)-1]
			}
			p.depth = max(0, p.depth-1)
		}
	}
}
