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

// Picture quality steps, from "fast on a bad link" to "sharp".
var levels = []struct{ quality, scale int }{
	{35, 2}, {40, 1}, {55, 1}, {70, 1}, {82, 1}, {92, 1},
}

const (
	startLevel = 1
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

// encode compresses the tiles and marks them as sent at that level. Result:
// uint16 count, then per rectangle x, y, w, h (uint16), uint32 size, data.
func (t *tiler) encode(tiles []int, level int) ([]byte, error) {
	rs := t.rects(tiles)
	parts := make([][]byte, len(rs))
	errs := make([]error, len(rs))
	parallel(len(rs), func(i int) { parts[i], errs[i] = t.encodeRect(rs[i], level) })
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
	}
	for _, i := range tiles {
		t.sent[i] = int8(level)
	}
	return out, nil
}

var pngEnc = png.Encoder{CompressionLevel: png.BestSpeed}

func (t *tiler) encodeRect(r image.Rectangle, level int) ([]byte, error) {
	scale := 1
	if level < lossless {
		scale = levels[level].scale
	}
	w, h := (r.Dx()+scale-1)/scale, (r.Dy()+scale-1)/scale
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		src := t.pix[((r.Min.Y+y*scale)*t.w+r.Min.X)*4:]
		dst := img.Pix[y*img.Stride : y*img.Stride+w*4]
		if scale == 1 {
			src = src[:len(dst)]
			for i := 0; i+3 < len(dst); i += 4 {
				dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 255
			}
			continue
		}
		// Half size: average 2x2 pixels, repeating the last row/column.
		down := 0
		if r.Min.Y+y*scale+1 < r.Max.Y {
			down = t.w * 4
		}
		for x := 0; x < w; x++ {
			a, right := x*8, 0
			if r.Min.X+x*2+1 < r.Max.X {
				right = 4
			}
			for c := 0; c < 3; c++ {
				sum := int(src[a+c]) + int(src[a+right+c]) + int(src[a+down+c]) + int(src[a+down+right+c])
				dst[x*4+2-c] = byte(sum / 4)
			}
			dst[x*4+3] = 255
		}
	}
	var buf bytes.Buffer
	if level >= lossless {
		err := pngEnc.Encode(&buf, img)
		return buf.Bytes(), err
	}
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: levels[level].quality})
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
