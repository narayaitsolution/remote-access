package main

import (
	"bytes"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

const (
	utf8BOM    = "\xef\xbb\xbf"
	utf16LEBOM = "\xff\xfe"
	utf16BEBOM = "\xfe\xff"
)

func textEncoding(name string) (encoding.Encoding, []byte, error) {
	switch name {
	case "", "utf-8":
		return nil, nil, nil
	case "utf-8-bom":
		return nil, []byte(utf8BOM), nil
	case "utf-16le":
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), []byte(utf16LEBOM), nil
	case "utf-16be":
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), []byte(utf16BEBOM), nil
	case "windows-1252":
		return charmap.Windows1252, nil, nil
	default:
		return nil, nil, fmt.Errorf(L("encoding:encoding tidak dikenal %q", "encoding:unknown encoding %q"), name)
	}
}

func detectEncoding(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte(utf8BOM)):
		return "utf-8-bom"
	case bytes.HasPrefix(b, []byte(utf16LEBOM)):
		return "utf-16le"
	case bytes.HasPrefix(b, []byte(utf16BEBOM)):
		return "utf-16be"
	}
	if len(b) >= 4 && len(b)%2 == 0 {
		var even, odd int
		for i, v := range b {
			if v == 0 {
				if i%2 == 0 {
					even++
				} else {
					odd++
				}
			}
		}
		if odd >= 2 && odd*4 >= len(b) && even == 0 {
			return "utf-16le"
		}
		if even >= 2 && even*4 >= len(b) && odd == 0 {
			return "utf-16be"
		}
	}
	if utf8.Valid(b) {
		return "utf-8"
	}
	return "windows-1252"
}

func binaryControls(b []byte) bool {
	controls := 0
	for _, v := range b {
		if v == 0 {
			return true
		}
		if (v < 32 && v != '\t' && v != '\r' && v != '\n' && v != '\f') || v == 127 {
			controls++
		}
	}
	return controls > 0 && controls*10 > len(b)
}

func decodeText(b []byte, name string) (string, string, error) {
	auto := name == ""
	if auto {
		name = detectEncoding(b)
	}
	enc, bom, err := textEncoding(name)
	if err != nil {
		return "", "", err
	}
	if name == "utf-8" {
		bom = []byte(utf8BOM)
	}
	b = bytes.TrimPrefix(b, bom)
	if enc != nil {
		b, err = enc.NewDecoder().Bytes(b)
		if err != nil {
			return "", "", fmt.Errorf(L("encoding:gagal membaca teks: %w", "encoding:cannot decode text: %w"), err)
		}
	}
	if auto && binaryControls(b) {
		return "", "", errors.New(L("file biner (bukan teks), tidak bisa dibuka di editor. Gunakan Download", "binary file (not text), cannot be opened in the editor. Use Download"))
	}
	if !utf8.Valid(b) {
		return "", "", errors.New(L("encoding:teks UTF-8 tidak valid", "encoding:invalid UTF-8 text"))
	}
	return string(b), name, nil
}

func encodeText(content, name string) ([]byte, error) {
	enc, bom, err := textEncoding(name)
	if err != nil {
		return nil, err
	}
	if !utf8.ValidString(content) {
		return nil, errors.New(L("encoding:teks UTF-8 tidak valid", "encoding:invalid UTF-8 text"))
	}
	b := []byte(content)
	if enc != nil {
		b, err = enc.NewEncoder().Bytes(b)
		if err != nil {
			return nil, fmt.Errorf(L("encoding:karakter tidak dapat disimpan sebagai %s: %w", "encoding:characters cannot be saved as %s: %w"), name, err)
		}
	}
	return append(bom, b...), nil
}

func looksBinary(b []byte) bool {
	_, _, err := decodeText(b, "")
	return err != nil
}
