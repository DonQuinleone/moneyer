package photo

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func picture(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	for y := range h / 2 {
		for x := range w / 2 {
			m.Set(x, y, color.NRGBA{200, 0, 0, 255})
		}
	}
	return m
}

func TestSave(t *testing.T) {
	d := Open(t.TempDir())
	var b bytes.Buffer
	jpeg.Encode(&b, picture(60, 40), nil)
	// Turned a quarter to the right (6), with a place name that must not survive.
	tiff := append([]byte("MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"), "SECRET PLACE"...)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	raw := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(seg) + 2)}, seg...)
	raw = append(raw, b.Bytes()[2:]...)
	f, err := d.Save(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Width != 40 || f.Height != 60 {
		t.Errorf("a turned picture is %d by %d", f.Width, f.Height)
	}
	got, _ := d.Read(f.Hash)
	if bytes.Contains(got, []byte("SECRET")) {
		t.Error("the place survived")
	}
	img, _, _ := decode(got)
	if r, _, _, _ := img.At(30, 5).RGBA(); r>>8 < 150 {
		t.Error("the picture is damaged")
	}
	if _, g, _, _ := img.At(30, 5).RGBA(); g>>8 > 90 {
		t.Error("the red corner is not at the top right")
	}
	small, mime, err := d.Smaller(f.Hash, 240)
	if err != nil || mime != "image/jpeg" || len(small) == 0 {
		t.Errorf("smaller copy: %v %s", err, mime)
	}
	if _, _, err := d.Smaller("../../etc/passwd", 240); err == nil {
		t.Error("a path is taken for a hash")
	}

	clear := picture(300, 300)
	clear.Set(0, 0, color.NRGBA{})
	b.Reset()
	png.Encode(&b, clear)
	if f, err = d.Save(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, mime, _ := d.Smaller(f.Hash, 240); mime != "image/png" {
		t.Errorf("a cut-out became %s", mime)
	}
	for _, bad := range []string{"", "<svg xmlns='http://www.w3.org/2000/svg'/>", "GIF89a"} {
		if _, err := d.Save([]byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
