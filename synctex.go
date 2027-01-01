package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"time"
)

type TexForwardResult struct {
	Page int     `json:"page"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

type TexInverseResult struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

type syncRecord struct {
	tag, line, col, page       int
	kind                       byte
	x, y, width, height, depth float64
}

type syncDocument struct {
	files                       map[int]string
	records                     []syncRecord
	unit, mag, xOffset, yOffset float64
	postMag                     float64
	postX, postY                *float64
}

const (
	syncUnpackedLimit = 200 * 1024 * 1024
	syncRecordLimit   = 2000000
	syncSPPerPoint    = 65536.0 * 72.27 / 72.0
)

func (a *App) readSyncTex(id, pdf string) (syncDocument, error) {
	s, err := a.session(id)
	if err != nil {
		return syncDocument{}, err
	}
	if !path.IsAbs(pdf) || !strings.EqualFold(path.Ext(pdf), ".pdf") {
		return syncDocument{}, errors.New(L("jalur PDF tidak valid", "invalid PDF path"))
	}
	filename := strings.TrimSuffix(pdf, path.Ext(pdf)) + ".synctex.gz"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	files, closeFiles, err := texFileSystem(ctx, s)
	if err != nil {
		return syncDocument{}, err
	}
	defer closeFiles()
	info, err := files.stat(filename)
	if err != nil {
		return syncDocument{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > syncUnpackedLimit {
		return syncDocument{}, errors.New(L("berkas SyncTeX tidak valid atau terlalu besar", "invalid or oversized SyncTeX file"))
	}
	file, err := files.open(path.Dir(filename), filename)
	if err != nil {
		return syncDocument{}, err
	}
	defer file.Close()
	doc, err := parseSyncTex(texContextReader{ctx, file}, path.Dir(pdf))
	if err != nil {
		return syncDocument{}, fmt.Errorf(L("gagal membaca SyncTeX: %w", "read SyncTeX: %w"), err)
	}
	return doc, nil
}

func (a *App) TexForward(id, pdf, file string, line, col int) (TexForwardResult, error) {
	doc, err := a.readSyncTex(id, pdf)
	if err != nil {
		return TexForwardResult{}, err
	}
	return doc.forward(file, line, col)
}

func (a *App) TexInverse(id, pdf string, page int, x, y float64) (TexInverseResult, error) {
	doc, err := a.readSyncTex(id, pdf)
	if err != nil {
		return TexInverseResult{}, err
	}
	return doc.inverse(page, x, y)
}

func parseSyncTex(input io.Reader, folder string) (syncDocument, error) {
	doc := syncDocument{files: make(map[int]string), unit: 1, mag: 1000, postMag: 1}
	compressed := &io.LimitedReader{R: input, N: syncUnpackedLimit + 1}
	gzipReader, err := gzip.NewReader(compressed)
	if err != nil {
		return doc, err
	}
	defer gzipReader.Close()
	limited := &io.LimitedReader{R: gzipReader, N: syncUnpackedLimit + 1}
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	page := 0
	header := false
	postscript := false
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "SyncTeX Version:") {
			version, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "SyncTeX Version:")))
			header = err == nil && version > 0
		}
		if line == "Post scriptum:" {
			postscript = true
			continue
		}
		if postscript {
			doc.postscript(line)
			continue
		}
		switch line[0] {
		case 'I', 'M', 'U', 'X', 'Y':
			doc.header(line, folder)
		case '{':
			page, _ = strconv.Atoi(line[1:])
		case '}':
			page = 0
		case '[', '(', 'h', 'v', 'x', 'k', 'g', '$':
			if page <= 0 {
				continue
			}
			if record, ok := syncParseRecord(line[1:], page); ok {
				record.kind = line[0]
				if len(doc.records) >= syncRecordLimit {
					return doc, errors.New(L("SyncTeX terlalu besar", "SyncTeX is too large"))
				}
				doc.records = append(doc.records, record)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return doc, err
	}
	if compressed.N <= 0 || limited.N <= 0 || !header || doc.unit <= 0 || doc.mag <= 0 || len(doc.files) == 0 || len(doc.records) == 0 {
		return doc, errors.New(L("SyncTeX tidak lengkap atau terlalu besar", "SyncTeX is incomplete or too large"))
	}
	return doc, nil
}

func (d *syncDocument) postscript(line string) {
	key, value, ok := strings.Cut(line, ":")
	if !ok {
		return
	}
	if key == "Magnification" {
		mag, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err == nil && mag > 0 && mag < 1e6 {
			d.postMag = mag
		}
		return
	}
	if key != "X Offset" && key != "Y Offset" {
		return
	}
	value = strings.TrimSpace(value)
	if len(value) < 3 {
		return
	}
	unit := value[len(value)-2:]
	factors := map[string]float64{
		"bp": 1, "pt": 72 / 72.27, "in": 72, "cm": 72 / 2.54, "mm": 72 / 25.4,
		"sp": 1 / syncSPPerPoint, "pc": 12 * 72 / 72.27,
		"dd": 1238.0 / 1157 * 72 / 72.27, "cc": 12 * 1238.0 / 1157 * 72 / 72.27,
	}
	offset, err := strconv.ParseFloat(strings.TrimSpace(value[:len(value)-2]), 64)
	if err != nil || math.IsNaN(offset) || math.Abs(offset) > 1e12 || factors[unit] == 0 {
		return
	}
	offset *= factors[unit]
	if key == "X Offset" {
		d.postX = &offset
	} else {
		d.postY = &offset
	}
}

func (d *syncDocument) header(line, folder string) {
	key, value, ok := strings.Cut(line, ":")
	if !ok {
		return
	}
	if key == "Input" {
		tag, filename, ok := strings.Cut(value, ":")
		number, err := strconv.Atoi(tag)
		if ok && filename != "" && err == nil && number > 0 && len(d.files) < 100000 {
			d.files[number] = texPath(folder, filename)
		}
		return
	}
	number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || math.Abs(number) > 1e12 {
		return
	}
	switch key {
	case "Unit":
		d.unit = number
	case "Magnification":
		d.mag = number
	case "X Offset":
		d.xOffset = number
	case "Y Offset":
		d.yOffset = number
	}
}

func syncParseRecord(line string, page int) (syncRecord, bool) {
	record := syncRecord{page: page}
	source, coordinates, ok := strings.Cut(line, ":")
	if !ok {
		return record, false
	}
	positions := strings.SplitN(source, ",", 4)
	if len(positions) < 2 || len(positions) > 3 {
		return record, false
	}
	var err error
	record.tag, err = strconv.Atoi(positions[0])
	if err != nil || record.tag < 1 {
		return record, false
	}
	record.line, err = strconv.Atoi(positions[1])
	if err != nil || record.line < 1 {
		return record, false
	}
	if len(positions) == 3 {
		record.col, _ = strconv.Atoi(positions[2])
	}
	point, dimensions, _ := strings.Cut(coordinates, ":")
	xy := strings.SplitN(point, ",", 3)
	if len(xy) != 2 {
		return record, false
	}
	record.x, err = strconv.ParseFloat(xy[0], 64)
	if err != nil {
		return record, false
	}
	record.y, err = strconv.ParseFloat(xy[1], 64)
	if err != nil {
		return record, false
	}
	if dimensions != "" {
		values := strings.SplitN(dimensions, ",", 4)
		if len(values) > 3 {
			return record, false
		}
		fields := []*float64{&record.width, &record.height, &record.depth}
		for i, value := range values {
			*fields[i], err = strconv.ParseFloat(value, 64)
			if err != nil {
				return record, false
			}
		}
	}
	for _, value := range []float64{record.x, record.y, record.width, record.height, record.depth} {
		if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 1e15 {
			return record, false
		}
	}
	return record, true
}

func (d syncDocument) rectangle(record syncRecord) TexForwardResult {
	scale := d.unit * d.mag / 1000 / syncSPPerPoint * d.postMag
	xOffset := d.xOffset * scale
	yOffset := d.yOffset * scale
	if d.postX != nil {
		xOffset = *d.postX
	}
	if d.postY != nil {
		yOffset = *d.postY
	}
	x := record.x*scale + xOffset
	y := record.y*scale + yOffset
	return TexForwardResult{Page: record.page, X: x + min(0, record.width*scale), Y: y - max(0, record.height*scale), W: max(1, math.Abs(record.width*scale)), H: max(1, (max(0, record.height)+max(0, record.depth))*scale)}
}

func (d syncDocument) forward(file string, line, col int) (TexForwardResult, error) {
	var result TexForwardResult
	best := math.Inf(1)
	for _, record := range d.records {
		if d.files[record.tag] != file {
			continue
		}
		rect := d.rectangle(record)
		distance := math.Abs(float64(record.line)-float64(line)) * 1e8
		if col > 0 && record.col > 0 {
			distance += math.Abs(float64(record.col)-float64(col)) * 100
		}
		distance += math.Min(49, math.Log1p(rect.W*rect.H))
		if record.kind == '[' || record.kind == 'v' {
			distance += 50
		}
		if record.width == 0 && record.height == 0 {
			distance += 100
		}
		if distance < best {
			best = distance
			result = rect
		}
	}
	if result.Page == 0 {
		return result, errors.New(L("posisi sumber tidak ditemukan", "source position not found"))
	}
	return result, nil
}

func (d syncDocument) inverse(page int, x, y float64) (TexInverseResult, error) {
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return TexInverseResult{}, errors.New(L("posisi PDF tidak valid", "invalid PDF position"))
	}
	row, ok := d.nearestRow(page, x, y)
	if !ok {
		return TexInverseResult{}, errors.New(L("posisi PDF tidak ditemukan", "PDF position not found"))
	}
	record := d.nearestInRow(row, x)
	file := d.files[record.tag]
	if file == "" {
		return TexInverseResult{}, errors.New(L("bagian ini dibuat otomatis oleh LaTeX, misalnya daftar pustaka", "LaTeX generated this part, for example the bibliography"))
	}
	return TexInverseResult{file, record.line}, nil
}

// nearestRow finds the line of text at a point; page-sized boxes are the last choice.
func (d syncDocument) nearestRow(page int, x, y float64) (syncRecord, bool) {
	const horizontalWeight = 0.2
	const pageBoxPenalty = 1e6
	var nearest syncRecord
	best := math.Inf(1)
	for _, record := range d.records {
		if record.page != page || record.kind != '(' && record.kind != '[' && record.kind != 'h' && record.kind != 'v' {
			continue
		}
		rect := d.rectangle(record)
		dx := max(0, rect.X-x, x-rect.X-rect.W)
		dy := max(0, rect.Y-y, y-rect.Y-rect.H)
		distance := math.Hypot(dx*horizontalWeight, dy) + math.Min(1, rect.W*rect.H/1e6)
		if record.kind == '[' || record.kind == 'v' {
			distance += pageBoxPenalty
		}
		if distance < best {
			best = distance
			nearest = record
		}
	}
	return nearest, !math.IsInf(best, 1)
}

// nearestInRow prefers the words of a row: the row itself has the line on which its paragraph ends.
func (d syncDocument) nearestInRow(row syncRecord, x float64) syncRecord {
	nearest := row
	best := math.Inf(1)
	for _, record := range d.records {
		isWord := record.kind == 'k' || record.kind == 'g' || record.kind == 'x' || record.kind == '$'
		if !isWord || record.page != row.page || record.y != row.y || record.x < row.x || record.x > row.x+row.width {
			continue
		}
		if distance := math.Abs(d.rectangle(record).X - x); distance < best {
			best = distance
			nearest = record
		}
	}
	return nearest
}
