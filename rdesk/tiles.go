package rdesk

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"runtime"
	"sync"
)

const tileSize = 64

// Picture quality steps (JPEG), always at full resolution: even the lowest one
// keeps text readable.
var levels = []int{40, 50, 60, 72, 84, 93}

const (
	startLevel = 3 // medium: a balance of speed and quality
	maxLevel   = 5
	lossless   = maxLevel + 1 // PNG, only for parts of the screen that stand still
	unsent     = -1
)

// tiler keeps a copy of the screen and what the viewer has of every tile.
type tiler struct {
	w, h, cols, rows int
	pix              []byte // BGRX, w*4 per row
	sent             []int8 // quality level the viewer has, per tile
}

func newTiler(w, h int) *tiler {
	t := &tiler{w: w, h: h, cols: (w + tileSize - 1) / tileSize, rows: (h + tileSize - 1) / tileSize, pix: make([]byte, w*h*4)}
	t.sent = make([]int8, t.cols*t.rows)
	t.invalidate()
	return t
}

func (t *tiler) invalidate() {
	for i := range t.sent {
		t.sent[i] = unsent
	}
}

// update copies the changed tiles of f and marks them unsent.
func (t *tiler) update(f *Frame) (changed bool) {
	res := make([]bool, t.rows)
	parallel(t.rows, func(ty int) {
		y1 := min((ty+1)*tileSize, t.h)
		for tx := 0; tx < t.cols; tx++ {
			x0, x1 := tx*tileSize*4, min((tx+1)*tileSize, t.w)*4
			for y := ty * tileSize; y < y1; y++ {
				src := f.Pix[y*f.Stride+x0 : y*f.Stride+x1]
				if bytes.Equal(src, t.pix[y*t.w*4+x0:y*t.w*4+x1]) {
					continue
				}
				for ; y < y1; y++ {
					copy(t.pix[y*t.w*4+x0:y*t.w*4+x1], f.Pix[y*f.Stride+x0:y*f.Stride+x1])
				}
				t.sent[ty*t.cols+tx] = unsent
				res[ty] = true
			}
		}
	})
	for _, r := range res {
		changed = changed || r
	}
	return changed
}

// below returns up to limit tiles the viewer has at less than the given level,
// worst first. limit <= 0 means all.
func (t *tiler) below(level, limit int) []int {
	var out []int
	for have := unsent; have < level; have++ {
		for i, s := range t.sent {
			if int(s) == have {
				if out = append(out, i); limit > 0 && len(out) >= limit {
					return out
				}
			}
		}
	}
	return out
}

// rects joins tiles into rectangles of at most 8x4 tiles.
func (t *tiler) rects(tiles []int) []image.Rectangle {
	set := make([]bool, len(t.sent))
	for _, i := range tiles {
		set[i] = true
	}
	var out []image.Rectangle // in tiles
	for ty := 0; ty < t.rows; ty++ {
		for tx := 0; tx < t.cols; tx++ {
			if !set[ty*t.cols+tx] {
				continue
			}
			x1 := tx
			for x1 < t.cols && x1-tx < 8 && set[ty*t.cols+x1] {
				x1++
			}
			y1 := ty
		grow:
			for y1 < t.rows && y1-ty < 4 {
				for x := tx; x < x1; x++ {
					if !set[y1*t.cols+x] {
						break grow
					}
				}
				for x := tx; x < x1; x++ {
					set[y1*t.cols+x] = false
				}
				y1++
			}
			out = append(out, image.Rect(tx, ty, x1, y1))
		}
	}
	for i, r := range out {
		out[i] = image.Rect(r.Min.X*tileSize, r.Min.Y*tileSize, min(r.Max.X*tileSize, t.w), min(r.Max.Y*tileSize, t.h))
	}
	return out
}

// flat reports whether a tile looks like text, lines and plain areas instead of
// a photo or video. Those are both sharper and smaller without loss.
func (t *tiler) flat(i int) bool {
	x0, y0 := (i%t.cols)*tileSize, (i/t.cols)*tileSize
	x1, y1 := min(x0+tileSize, t.w), min(y0+tileSize, t.h)
	same, all := 0, 0
	for y := y0; y < y1; y += 2 {
		row := t.pix[(y*t.w+x0)*4 : (y*t.w+x1)*4]
		for p := 4; p+3 < len(row); p += 4 {
			if row[p] == row[p-4] && row[p+1] == row[p-3] && row[p+2] == row[p-2] {
				same++
			}
			all++
		}
	}
	return same*10 >= all*6
}

// flatLimit is the most a flat tile may take without loss, in bytes.
const flatLimit = 3000

// encode compresses the tiles and marks them as sent at that level, or as
// lossless where that is the better choice. Result: uint16 count, then per
// rectangle x, y, w, h (uint16), uint32 size, data (PNG or JPEG).
func (t *tiler) encode(tiles []int, level int) ([]byte, error) {
	var flat, rest []int
	for _, i := range tiles {
		if level < lossless && t.flat(i) {
			flat = append(flat, i)
		} else {
			rest = append(rest, i)
		}
	}
	rs := t.rects(flat)
	nFlat := len(rs)
	rs = append(rs, t.rects(rest)...)
	parts, got, errs := make([][]byte, len(rs)), make([]int, len(rs)), make([]error, len(rs))
	parallel(len(rs), func(i int) {
		got[i] = level
		if i < nFlat {
			n := ((rs[i].Dx() + tileSize - 1) / tileSize) * ((rs[i].Dy() + tileSize - 1) / tileSize)
			if parts[i], errs[i] = t.encodeRect(rs[i], lossless); errs[i] == nil && len(parts[i]) <= n*flatLimit {
				got[i] = lossless
				return
			}
		}
		parts[i], errs[i] = t.encodeRect(rs[i], level)
	})
	out := binary.BigEndian.AppendUint16(nil, uint16(len(rs)))
	for i, r := range rs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		for _, v := range []int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()} {
			out = binary.BigEndian.AppendUint16(out, uint16(v))
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(parts[i])))
		out = append(out, parts[i]...)
		for ty := r.Min.Y / tileSize; ty*tileSize < r.Max.Y; ty++ {
			for tx := r.Min.X / tileSize; tx*tileSize < r.Max.X; tx++ {
				t.sent[ty*t.cols+tx] = int8(got[i])
			}
		}
	}
	return out, nil
}

// complete reports whether the viewer has the whole picture without loss.
func (t *tiler) complete() bool {
	for _, s := range t.sent {
		if s != lossless {
			return false
		}
	}
	return true
}

var pngEnc = png.Encoder{CompressionLevel: png.BestSpeed}

func (t *tiler) encodeRect(r image.Rectangle, level int) ([]byte, error) {
	w, h := r.Dx(), r.Dy()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		src := t.pix[((r.Min.Y+y)*t.w+r.Min.X)*4:]
		dst := img.Pix[y*img.Stride : y*img.Stride+w*4]
		src = src[:len(dst)]
		for i := 0; i+3 < len(dst); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
		}
	}
	var buf bytes.Buffer
	if level >= lossless {
		err := pngEnc.Encode(&buf, img)
		return buf.Bytes(), err
	}
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: levels[level]})
	return buf.Bytes(), err
}

// parallel runs f(0..n-1) on most of the CPU cores.
func parallel(n int, f func(int)) {
	workers := min(max(runtime.GOMAXPROCS(0)-1, 1), n)
	if workers <= 1 {
		for i := 0; i < n; i++ {
			f(i)
		}
		return
	}
	next := make(chan int, n)
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	var wg sync.WaitGroup
	for ; workers > 0; workers-- {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				f(i)
			}
		}()
	}
	wg.Wait()
}
