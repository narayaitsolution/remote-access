package main

import (
	"iter"
	"strings"
)

type texToken struct {
	name, value string
	line        int
}

func texLetter(character byte) bool {
	return character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character == '@'
}

func texSpace(character byte) bool {
	return character == ' ' || character == '\t' || character == '\n' || character == '\r'
}

func texGroup(source string, start int, open, close byte) (string, int, bool) {
	if start >= len(source) || source[start] != open {
		return "", start, false
	}
	depth := 1
	for i := start + 1; i < len(source); i++ {
		if source[i] == '\\' {
			i++
			continue
		}
		if source[i] == '%' {
			end := strings.IndexByte(source[i:], '\n')
			if end < 0 {
				return "", len(source), false
			}
			i += end
			continue
		}
		if source[i] == open {
			depth++
		}
		if source[i] == close {
			depth--
			if depth == 0 {
				return source[start+1 : i], i + 1, true
			}
		}
	}
	return "", len(source), false
}

func texCommands(source string) iter.Seq[texToken] {
	return func(yield func(texToken) bool) {
		line := 1
		for i := 0; i < len(source); {
			start := i
			switch source[i] {
			case '%':
				end := len(source)
				if offset := strings.IndexByte(source[i:], '\n'); offset >= 0 {
					end = i + offset
				}
				if match := texMagicRoot.FindStringSubmatch(source[i:end]); match != nil && !yield(texToken{"!root", match[1], line}) {
					return
				}
				i = end
			case '\n':
				i++
				line++
			case '\\':
				token, next := texReadCommand(source, i, line)
				if next <= i {
					return
				}
				i = next
				if token.name != "" && !yield(token) {
					return
				}
				line += strings.Count(source[start:i], "\n")
			default:
				i++
			}
		}
	}
}

func texReadCommand(source string, start, line int) (texToken, int) {
	i := start + 1
	if i >= len(source) {
		return texToken{}, i
	}
	if !texLetter(source[i]) {
		return texToken{}, i + 1
	}
	for i < len(source) && texLetter(source[i]) {
		i++
	}
	name := source[start+1 : i]
	if i < len(source) && source[i] == '*' {
		i++
	}
	if name == "verb" || name == "Verb" {
		if i >= len(source) || source[i] == '\n' {
			return texToken{}, i
		}
		end := strings.IndexByte(source[i+1:], source[i])
		newline := strings.IndexByte(source[i+1:], '\n')
		if end >= 0 && (newline < 0 || end < newline) {
			return texToken{}, i + end + 2
		}
		if newline >= 0 {
			return texToken{}, i + newline + 1
		}
		return texToken{}, len(source)
	}
	if name != "documentclass" && name != "include" && name != "input" && name != "subfile" && name != "bibliography" && name != "addbibresource" && name != "label" && name != "begin" {
		if _, ok := texSectionLevels[name]; !ok {
			return texToken{}, i
		}
	}
	for i < len(source) && texSpace(source[i]) {
		i++
	}
	if _, next, ok := texGroup(source, i, '[', ']'); ok {
		i = next
		for i < len(source) && texSpace(source[i]) {
			i++
		}
	} else if next > i {
		return texToken{}, next
	}
	value, next, ok := texGroup(source, i, '{', '}')
	if !ok {
		if name == "input" {
			for next = i; next < len(source) && !texSpace(source[next]) && source[next] != '%' && source[next] != '\\'; next++ {
			}
			if next > i {
				return texToken{name, source[i:next], line}, next
			}
		}
		return texToken{}, next
	}
	if name == "begin" {
		switch value {
		case "verbatim", "verbatim*", "Verbatim", "lstlisting", "minted", "comment":
			endMarker := "\\end{" + value + "}"
			if end := strings.Index(source[next:], endMarker); end >= 0 {
				return texToken{}, next + end + len(endMarker)
			}
			return texToken{}, len(source)
		}
	}
	return texToken{name, texRemoveComments(value), line}, next
}

func texRemoveComments(source string) string {
	var result strings.Builder
	for i := 0; i < len(source); i++ {
		if source[i] == '\\' && i+1 < len(source) {
			result.WriteByte(source[i])
			i++
		} else if source[i] == '%' {
			end := strings.IndexByte(source[i:], '\n')
			if end < 0 {
				break
			}
			i += end
		}
		result.WriteByte(source[i])
	}
	return strings.TrimSpace(result.String())
}

func texDocumentClass(source string) bool {
	for command := range texCommands(source) {
		if command.name == "documentclass" {
			return true
		}
	}
	return false
}

func parseTexBib(source, filename string) []TexCite {
	var cites []TexCite
	line := 1
	for i := 0; i < len(source); {
		if source[i] == '%' {
			end := strings.IndexByte(source[i:], '\n')
			if end < 0 {
				break
			}
			i += end
			continue
		}
		if source[i] != '@' {
			if source[i] == '\n' {
				line++
			}
			i++
			continue
		}
		start := i
		i++
		for i < len(source) && texLetter(source[i]) {
			i++
		}
		kind := strings.ToLower(source[start+1 : i])
		for i < len(source) && texSpace(source[i]) {
			i++
		}
		if i >= len(source) {
			break
		}
		open, close := byte('{'), byte('}')
		if source[i] == '(' {
			open, close = '(', ')'
		}
		body, end, ok := texGroup(source, i, open, close)
		if !ok {
			i = max(i, end)
			continue
		}
		if kind != "comment" && kind != "string" && kind != "preamble" {
			key, fields, ok := strings.Cut(body, ",")
			if ok && strings.TrimSpace(key) != "" {
				cite := TexCite{Key: strings.TrimSpace(key), File: filename, Line: line}
				texBibFields(fields, &cite)
				cites = append(cites, cite)
			}
		}
		line += strings.Count(source[start:end], "\n")
		i = end
	}
	return cites
}

func texBibFields(fields string, cite *TexCite) {
	for i := 0; i < len(fields); {
		for i < len(fields) && (texSpace(fields[i]) || fields[i] == ',') {
			i++
		}
		start := i
		for i < len(fields) && texLetter(fields[i]) {
			i++
		}
		name := strings.ToLower(fields[start:i])
		for i < len(fields) && texSpace(fields[i]) {
			i++
		}
		if i >= len(fields) || fields[i] != '=' {
			return
		}
		i++
		for i < len(fields) && texSpace(fields[i]) {
			i++
		}
		if i >= len(fields) {
			return
		}
		value, next, ok := texGroup(fields, i, '{', '}')
		if !ok && fields[i] == '"' {
			end := strings.IndexByte(fields[i+1:], '"')
			if end < 0 {
				return
			}
			value, next, ok = fields[i+1:i+1+end], i+end+2, true
		}
		if !ok {
			next = i
			for next < len(fields) && fields[next] != ',' {
				next++
			}
			value = fields[i:next]
		}
		switch name {
		case "title":
			cite.Title = strings.TrimSpace(value)
		case "author":
			cite.Author = strings.TrimSpace(value)
		case "year":
			cite.Year = strings.TrimSpace(value)
		}
		i = next
	}
}
