// Package photo keeps photographs on disk, named by their contents, and makes smaller copies.
package photo

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"moneyer/internal/settings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

var (
	ErrFormat = errors.New("use a JPEG, PNG or WebP picture")
	ErrBig    = errors.New("that picture is too large")
)

const maxPixels = 64_000_000

// decoding limits how many pictures are open at once, since a large one takes 250 MB.
var decoding = make(chan struct{}, 2)

func wait() func() {
	decoding <- struct{}{}
	return func() { <-decoding }
}

type Dir struct{ root string }

type File struct {
	Hash, Mime    string
	Width, Height int
}

func Open(data string) Dir { return Dir{data} }

func (d Dir) path(hash string) string { return filepath.Join(d.root, "photos", hash[:2], hash) }

// Check says whether a picture can be used, without opening all of it.
func Check(b []byte) error {
	c, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") {
		return ErrFormat
	}
	most := maxPixels
	switch c.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		most /= 2
	}
	if c.Width < 1 || c.Height < 1 || c.Width > most/c.Height {
		return ErrBig
	}
	return nil
}

func decode(b []byte) (image.Image, string, error) {
	if err := Check(b); err != nil {
		return nil, "", err
	}
	img, format, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", ErrFormat
	}
	return img, format, nil
}

// Save stores a picture without the details cameras add, such as where it was taken.
func (d Dir) Save(b []byte) (File, error) {
	defer wait()()
	img, format, err := decode(b)
	if err != nil {
		return File{}, err
	}
	turn := 1
	switch format {
	case "jpeg":
		turn = orientation(b)
		b = stripJPEG(b)
	case "png":
		b = stripPNG(b)
	case "webp":
		b = stripWebP(b)
	}
	if turn > 1 {
		img = rotate(img, turn)
		var out bytes.Buffer
		if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 93}); err != nil {
			return File{}, err
		}
		b = out.Bytes()
	}
	sum := sha256.Sum256(b)
	f := File{Hash: hex.EncodeToString(sum[:]), Mime: "image/" + format, Width: img.Bounds().Dx(), Height: img.Bounds().Dy()}
	if _, err := os.Stat(d.path(f.Hash)); err == nil {
		return f, nil
	}
	return f, settings.WriteFile(d.path(f.Hash), b)
}

var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (d Dir) Read(hash string) ([]byte, error) {
	if !hashPattern.MatchString(hash) {
		return nil, fs.ErrNotExist
	}
	return os.ReadFile(d.path(hash))
}

// Sizes are the widths smaller copies come in.
var Sizes = []int{240, 640, 1600}

// Smaller returns a copy no larger than the size, making it the first time.
func (d Dir) Smaller(hash string, size int) (b []byte, mime string, err error) {
	if !hashPattern.MatchString(hash) || !slices.Contains(Sizes, size) {
		return nil, "", fs.ErrNotExist
	}
	path := filepath.Join(d.root, "cache", hash[:2], hash+"-"+strconv.Itoa(size))
	if b, err := os.ReadFile(path); err == nil {
		return b, mimeOf(b), nil
	}
	raw, err := d.Read(hash)
	if err != nil {
		return nil, "", err
	}
	b, err = Shrink(raw, size)
	if err != nil {
		return nil, "", err
	}
	return b, mimeOf(b), settings.WriteFile(path, b)
}

func mimeOf(b []byte) string {
	if bytes.HasPrefix(b, []byte("\x89PNG")) {
		return "image/png"
	}
	return "image/jpeg"
}

// Shrink makes a copy no larger than size either way: a PNG if any of it is clear, else a JPEG.
func Shrink(raw []byte, size int) ([]byte, error) {
	defer wait()()
	img, _, err := decode(raw)
	if err != nil {
		return nil, err
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if big := max(w, h); big > size {
		w, h = max(1, w*size/big), max(1, h*size/big)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	if dst.Opaque() {
		err = jpeg.Encode(&out, dst, &jpeg.Options{Quality: 84})
	} else {
		err = png.Encode(&out, dst)
	}
	return out.Bytes(), err
}

// Clean deletes files that no photograph uses and that are more than a day old.
func (d Dir) Clean(used map[string]bool) error {
	for _, dir := range []string{"photos", "cache"} {
		err := filepath.WalkDir(filepath.Join(d.root, dir), func(p string, e fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || e.IsDir() {
				return err
			}
			name := e.Name()
			info, err := e.Info()
			if err != nil || len(name) < 64 || used[name[:64]] || time.Since(info.ModTime()) < 24*time.Hour {
				return err
			}
			return os.Remove(p)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// segments walks a JPEG's headers. It calls fn with each marker and its bytes.
func segments(b []byte, fn func(marker byte, seg []byte)) (rest []byte) {
	i := 2
	for i+4 <= len(b) && b[i] == 0xff {
		if b[i+1] == 0xff {
			i++
			continue
		}
		if b[i+1] == 0xda {
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:])) + 2
		if i+n > len(b) {
			break
		}
		fn(b[i+1], b[i:i+n])
		i += n
	}
	return b[i:]
}

func stripJPEG(b []byte) []byte {
	out := append([]byte{}, b[:2]...)
	rest := segments(b, func(m byte, seg []byte) {
		// Exif and XMP, Photoshop, and comments. The colour profile (APP2) stays.
		if m != 0xe1 && m != 0xed && m != 0xfe {
			out = append(out, seg...)
		}
	})
	return append(out, rest...)
}

func stripPNG(b []byte) []byte {
	out := append([]byte{}, b[:8]...)
	for i := 8; i+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i:])) + 12
		if n < 12 || i+n > len(b) {
			break
		}
		switch string(b[i+4 : i+8]) {
		case "eXIf", "tEXt", "iTXt", "zTXt", "tIME":
		default:
			out = append(out, b[i:i+n]...)
		}
		i += n
	}
	return out
}

func stripWebP(b []byte) []byte {
	out := append([]byte{}, b[:12]...)
	for i := 12; i+8 <= len(b); {
		n := int(binary.LittleEndian.Uint32(b[i+4:]))
		n += 8 + n&1
		if n < 8 || i+n > len(b) {
			n = len(b) - i
		}
		if id := string(b[i : i+4]); id != "EXIF" && id != "XMP " {
			at := len(out)
			out = append(out, b[i:i+n]...)
			if id == "VP8X" {
				out[at+8] &^= 0x0c
			}
		}
		i += n
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

// orientation reads which way up a camera held a JPEG, from 1 (as it is) to 8.
func orientation(b []byte) int {
	turn := 1
	segments(b, func(m byte, seg []byte) {
		if m != 0xe1 || len(seg) < 18 || string(seg[4:10]) != "Exif\x00\x00" {
			return
		}
		t := seg[10:]
		var o binary.ByteOrder = binary.LittleEndian
		if t[0] == 'M' {
			o = binary.BigEndian
		}
		at := int(o.Uint32(t[4:]))
		if at < 8 || at+2 > len(t) {
			return
		}
		for i, n := at+2, int(o.Uint16(t[at:])); n > 0 && i+12 <= len(t); i, n = i+12, n-1 {
			if v := int(o.Uint16(t[i+8:])); o.Uint16(t[i:]) == 0x112 && v >= 1 && v <= 8 {
				turn = v
			}
		}
	})
	return turn
}

func rotate(src image.Image, turn int) image.Image {
	r := src.Bounds()
	w, h := r.Dx(), r.Dy()
	in := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Copy(in, image.Point{}, src, r, draw.Src, nil)
	dw, dh := w, h
	if turn > 4 {
		dw, dh = h, w
	}
	out := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := x, y
			switch turn {
			case 2:
				sx = w - 1 - x
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sy = h - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			copy(out.Pix[out.PixOffset(x, y):][:4], in.Pix[in.PixOffset(sx, sy):][:4])
		}
	}
	return out
}

// ReadAll reads an upload up to a limit.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, fmt.Errorf("%w: the limit is %d MB", ErrBig, limit>>20)
	}
	return b, err
}
