package main

import (
	"bytes"
	"compress/gzip"
	"math"
	"testing"
)

func TestSyncTexSample(t *testing.T) {
	sample := `SyncTeX Version:1
Input:1:./paper.tex
Input:2:./chapter.tex
Output:pdf
Magnification:1000
Unit:1
X Offset:65536
Y Offset:131072
Content:
{1
h1,4:655360,1310720:655360,327680,65536
h2,9:2621440,3276800:655360,327680,65536
}1
Postamble:
Count:2
Post scriptum:
`
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if _, err := writer.Write([]byte(sample)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	doc, err := parseSyncTex(bytes.NewReader(compressed.Bytes()), "/project")
	if err != nil {
		t.Fatal(err)
	}
	forward, err := doc.forward("/project/paper.tex", 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	if forward.Page != 1 || math.Abs(forward.X-11*72/72.27) > 0.0001 || math.Abs(forward.Y-17*72/72.27) > 0.0001 {
		t.Fatalf("%+v", forward)
	}
	inverse, err := doc.inverse(1, 42, 50)
	if err != nil || inverse.File != "/project/chapter.tex" || inverse.Line != 9 {
		t.Fatalf("%+v %v", inverse, err)
	}
	for i := 0; i < compressed.Len(); i++ {
		_, _ = parseSyncTex(bytes.NewReader(compressed.Bytes()[:i]), "/project")
	}
}

func TestSyncTexScaleAndPostscript(t *testing.T) {
	document := syncDocument{unit: 2, mag: 1250, postMag: 1, xOffset: 65536, yOffset: 32768}
	record := syncRecord{x: 65536, y: 65536, height: 16384, width: 32768, page: 1}
	rect := document.rectangle(record)
	if math.Abs(rect.X-5*72/72.27) > 1e-9 || math.Abs(rect.Y-3.125*72/72.27) > 1e-9 {
		t.Fatalf("pre-offset and scaling: %+v", rect)
	}
	document.postscript("Magnification:2")
	document.postscript("X Offset:1in")
	document.postscript("Y Offset:2bp")
	rect = document.rectangle(record)
	if math.Abs(rect.X-(72+5*72/72.27)) > 1e-9 || math.Abs(rect.Y-(2+3.75*72/72.27)) > 1e-9 {
		t.Fatalf("post-offset and scaling: %+v", rect)
	}
}

func TestSyncTexInverseUsesWordsAndSkipsGeneratedFiles(t *testing.T) {
	document := syncDocument{unit: syncSPPerPoint, mag: 1000, postMag: 1, files: map[int]string{1: "/project/paper.tex"}, records: []syncRecord{
		{tag: 1, line: 16, page: 1, kind: '[', y: 800, width: 500, height: 800},
		{tag: 1, line: 10, page: 1, kind: '(', x: 100, y: 200, width: 300, height: 8},
		{tag: 1, line: 9, page: 1, kind: 'k', x: 150, y: 200},
		{tag: 2, line: 3, page: 1, kind: '(', x: 100, y: 400, width: 300, height: 8},
	}}
	for _, y := range []float64{196, 215} {
		if got, err := document.inverse(1, 140, y); err != nil || got.Line != 9 {
			t.Fatalf("y=%v: %+v %v", y, got, err)
		}
	}
	if got, err := document.inverse(1, 140, 396); err == nil {
		t.Fatalf("generated text led to %+v", got)
	}
}
