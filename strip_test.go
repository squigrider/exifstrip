package main

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func testImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 10), 90, 255})
		}
	}
	return img
}

func fakeExif() []byte {
	le := binary.LittleEndian
	b := []byte("Exif\x00\x00II")
	b = le.AppendUint16(b, 42)
	b = le.AppendUint32(b, 8)
	b = le.AppendUint16(b, 2) // two IFD0 entries
	// orientation = 6
	b = le.AppendUint16(b, 0x0112)
	b = le.AppendUint16(b, 3)
	b = le.AppendUint32(b, 1)
	b = le.AppendUint32(b, 6)
	// GPS pointer -> offset 38
	b = le.AppendUint16(b, 0x8825)
	b = le.AppendUint16(b, 4)
	b = le.AppendUint32(b, 1)
	b = le.AppendUint32(b, 38)
	b = le.AppendUint32(b, 0) // next IFD
	// GPS IFD with one entry
	b = le.AppendUint16(b, 1)
	b = append(b, 1, 0, 2, 0, 2, 0, 0, 0, 'N', 0, 0, 0)
	b = le.AppendUint32(b, 0)
	return b
}

func app(m byte, payload []byte) []byte {
	l := len(payload) + 2
	return append([]byte{0xFF, m, byte(l >> 8), byte(l)}, payload...)
}

func TestJPEG(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	base := buf.Bytes()
	var in []byte
	in = append(in, base[:2]...)
	in = append(in, app(0xE1, fakeExif())...)
	in = append(in, app(0xE1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), "<x/>"...))...)
	in = append(in, app(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), make([]byte, 20)...))...)
	in = append(in, app(0xED, []byte("Photoshop 3.0\x00junk"))...)
	in = append(in, app(0xFE, []byte("secret comment"))...)
	in = append(in, base[2:]...)
	in = append(in, []byte("TRAILING-HIDDEN-DATA")...)

	out, kind, rep, err := Strip(in)
	if err != nil || kind != "JPEG" {
		t.Fatal(kind, err)
	}
	for _, bad := range []string{"Exif", "adobe.com", "Photoshop", "secret comment", "TRAILING"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("output still contains %q", bad)
		}
	}
	if !bytes.Contains(out, []byte("ICC_PROFILE")) {
		t.Error("ICC profile was dropped")
	}
	if !rep.GPS || rep.Orientation != 6 || rep.Trailing != 20 {
		t.Errorf("report wrong: gps=%v orient=%d trailing=%d", rep.GPS, rep.Orientation, rep.Trailing)
	}
	a, err1 := jpeg.Decode(bytes.NewReader(base))
	b, err2 := jpeg.Decode(bytes.NewReader(out))
	if err1 != nil || err2 != nil {
		t.Fatal("decode failed", err1, err2)
	}
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			if a.At(x, y) != b.At(x, y) {
				t.Fatalf("pixel mismatch at %d,%d", x, y)
			}
		}
	}
	// idempotent
	out2, _, rep2, _ := Strip(out)
	if !bytes.Equal(out, out2) || rep2.Removed() {
		t.Error("second pass changed the file")
	}
}

func chunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, typ...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(append([]byte(typ), data...)))
}

func TestPNG(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, testImage())
	base := buf.Bytes()
	ihdrEnd := 8 + 12 + 13
	var in []byte
	in = append(in, base[:ihdrEnd]...)
	in = append(in, chunk("tEXt", []byte("Author\x00Jane Doe"))...)
	in = append(in, chunk("tIME", make([]byte, 7))...)
	in = append(in, chunk("eXIf", fakeExif()[6:])...)
	in = append(in, chunk("pHYs", make([]byte, 9))...)
	in = append(in, base[ihdrEnd:]...)
	in = append(in, "TRAILING"...)

	out, kind, rep, err := Strip(in)
	if err != nil || kind != "PNG" {
		t.Fatal(kind, err)
	}
	for _, bad := range []string{"Jane Doe", "tIME", "eXIf", "TRAILING"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("output still contains %q", bad)
		}
	}
	if !bytes.Contains(out, []byte("pHYs")) {
		t.Error("pHYs should be kept")
	}
	if !rep.GPS || rep.Orientation != 6 {
		t.Errorf("report wrong: %+v", rep)
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatal(err)
	}
}

func TestWebP(t *testing.T) {
	le := binary.LittleEndian
	ck := func(fc string, d []byte) []byte {
		b := append([]byte(fc), le.AppendUint32(nil, uint32(len(d)))...)
		b = append(b, d...)
		if len(d)&1 == 1 {
			b = append(b, 0)
		}
		return b
	}
	vp8x := make([]byte, 10)
	vp8x[0] = 0x08 | 0x04 | 0x20 // EXIF + XMP + ICC
	body := []byte("WEBP")
	body = append(body, ck("VP8X", vp8x)...)
	body = append(body, ck("ICCP", []byte("icc"))...)
	body = append(body, ck("VP8 ", []byte("pixeldata!"))...)
	body = append(body, ck("EXIF", fakeExif())...)
	body = append(body, ck("XMP ", []byte("<xmp/>"))...)
	in := append([]byte("RIFF"), le.AppendUint32(nil, uint32(len(body)))...)
	in = append(in, body...)

	out, kind, rep, err := Strip(in)
	if err != nil || kind != "WebP" {
		t.Fatal(kind, err)
	}
	if bytes.Contains(out, []byte("Exif")) || bytes.Contains(out, []byte("<xmp/>")) {
		t.Error("metadata remains")
	}
	if !bytes.Contains(out, []byte("pixeldata!")) || !bytes.Contains(out, []byte("icc")) {
		t.Error("image or ICC data lost")
	}
	if int(le.Uint32(out[4:])) != len(out)-8 {
		t.Error("RIFF size not updated")
	}
	if out[12+8]&0x0C != 0 || out[12+8]&0x20 == 0 {
		t.Errorf("VP8X flags wrong: %02x", out[20])
	}
	if !rep.GPS || rep.Orientation != 6 {
		t.Errorf("report wrong: %+v", rep)
	}
}

func TestRejects(t *testing.T) {
	for _, in := range [][]byte{[]byte("hello world, not an image"), {}, {0xFF, 0xD8, 0xFF}} {
		if _, _, _, err := Strip(in); err == nil {
			t.Errorf("expected error for %q", in)
		}
	}
}
