package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// Report describes what was removed from one file.
type Report struct {
	items       []item
	GPS         bool // EXIF contained a non-empty GPS block
	Orientation int  // EXIF orientation value (1 = normal, 2-8 = rotated/mirrored); 0 = none
	Trailing    int  // bytes of data after the end of the image that were dropped
}

type item struct {
	label string
	n     int
}

func (r *Report) add(label string, n int) {
	for i := range r.items {
		if r.items[i].label == label {
			r.items[i].n += n
			return
		}
	}
	r.items = append(r.items, item{label, n})
}

// Removed reports whether anything at all was stripped.
func (r *Report) Removed() bool { return len(r.items) > 0 || r.Trailing > 0 }

func (r *Report) Summary() string {
	var parts []string
	for _, it := range r.items {
		s := fmt.Sprintf("%s (%s)", it.label, humanSize(it.n))
		if it.label == "EXIF" && r.GPS {
			s = fmt.Sprintf("EXIF (%s, incl. GPS location)", humanSize(it.n))
		}
		parts = append(parts, s)
	}
	if r.Trailing > 0 {
		parts = append(parts, fmt.Sprintf("trailing data (%s)", humanSize(r.Trailing)))
	}
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ", "
		}
		out += p
	}
	return out
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Strip detects the image format from its content and removes metadata
// without re-encoding, so pixels are bit-for-bit identical.
func Strip(in []byte) (out []byte, kind string, rep *Report, err error) {
	switch {
	case len(in) >= 3 && in[0] == 0xFF && in[1] == 0xD8 && in[2] == 0xFF:
		out, rep, err = stripJPEG(in)
		return out, "JPEG", rep, err
	case bytes.HasPrefix(in, pngSig):
		out, rep, err = stripPNG(in)
		return out, "PNG", rep, err
	case len(in) >= 12 && string(in[:4]) == "RIFF" && string(in[8:12]) == "WEBP":
		out, rep, err = stripWebP(in)
		return out, "WebP", rep, err
	case len(in) >= 12 && string(in[4:8]) == "ftyp":
		return nil, "", nil, errors.New("HEIC/HEIF/AVIF files are not supported yet")
	case len(in) >= 4 && (string(in[:4]) == "II*\x00" || string(in[:4]) == "MM\x00*"):
		return nil, "", nil, errors.New("TIFF files are not supported yet")
	}
	return nil, "", nil, errors.New("not a JPEG, PNG or WebP file")
}

// ---------- JPEG ----------

func stripJPEG(in []byte) ([]byte, *Report, error) {
	rep := &Report{}
	out := make([]byte, 0, len(in))
	out = append(out, 0xFF, 0xD8)
	i := 2
	for i < len(in) {
		if in[i] != 0xFF {
			return nil, nil, fmt.Errorf("corrupt JPEG: expected a marker at offset %d", i)
		}
		for i < len(in) && in[i] == 0xFF { // fill bytes
			i++
		}
		if i >= len(in) {
			return nil, nil, errors.New("corrupt JPEG: truncated marker")
		}
		m := in[i]
		i++

		switch {
		case m == 0xD9: // EOI: everything after is not part of the image
			out = append(out, 0xFF, 0xD9)
			rep.Trailing = len(in) - i
			return out, rep, nil
		case m == 0x01 || (m >= 0xD0 && m <= 0xD7): // standalone markers
			out = append(out, 0xFF, m)
			continue
		}

		if i+2 > len(in) {
			return nil, nil, errors.New("corrupt JPEG: truncated segment")
		}
		l := int(in[i])<<8 | int(in[i+1])
		if l < 2 || i+l > len(in) {
			return nil, nil, errors.New("corrupt JPEG: bad segment length")
		}
		seg := in[i : i+l] // includes the 2 length bytes
		payload := seg[2:]
		i += l

		if keepJPEGSegment(m, payload, rep, l) {
			out = append(out, 0xFF, m)
			out = append(out, seg...)
		}

		if m == 0xDA { // SOS: copy entropy-coded data up to the next real marker
			j := i
			for j < len(in) {
				if in[j] != 0xFF {
					j++
					continue
				}
				if j+1 >= len(in) {
					j++
					break
				}
				n := in[j+1]
				if n == 0x00 || (n >= 0xD0 && n <= 0xD7) {
					j += 2
					continue
				}
				if n == 0xFF {
					j++
					continue
				}
				break
			}
			out = append(out, in[i:j]...)
			i = j
		}
	}
	return out, rep, nil // no EOI found: keep what we have
}

func keepJPEGSegment(m byte, p []byte, rep *Report, segLen int) bool {
	total := segLen + 2 // marker bytes + segment
	switch {
	case m == 0xE0: // JFIF is needed; JFXX carries a thumbnail
		if bytes.HasPrefix(p, []byte("JFXX\x00")) {
			rep.add("thumbnail", total)
			return false
		}
		return true
	case m == 0xE1:
		switch {
		case bytes.HasPrefix(p, []byte("Exif\x00\x00")):
			rep.add("EXIF", total)
			analyzeTIFF(p[6:], rep)
		case bytes.HasPrefix(p, []byte("http://ns.adobe.com/")):
			rep.add("XMP", total)
		default:
			rep.add("APP1 metadata", total)
		}
		return false
	case m == 0xE2: // keep ICC colour profile, drop MPF/FlashPix etc.
		if bytes.HasPrefix(p, []byte("ICC_PROFILE\x00")) {
			return true
		}
		rep.add("APP2 metadata", total)
		return false
	case m == 0xED:
		rep.add("IPTC/Photoshop", total)
		return false
	case m == 0xEE: // Adobe colour transform: needed to decode correctly
		return true
	case m == 0xFE:
		rep.add("comment", total)
		return false
	case m >= 0xE3 && m <= 0xEF:
		rep.add(fmt.Sprintf("APP%d metadata", m-0xE0), total)
		return false
	}
	return true
}

// ---------- TIFF/EXIF inspection (only used to warn the user) ----------

func analyzeTIFF(t []byte, rep *Report) {
	if len(t) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	if bo.Uint16(t[2:]) != 42 {
		return
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off < 0 || off+2 > len(t) {
		return
	}
	n := int(bo.Uint16(t[off:]))
	for k := 0; k < n; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return
		}
		switch bo.Uint16(t[e:]) {
		case 0x0112:
			rep.Orientation = int(bo.Uint16(t[e+8:]))
		case 0x8825:
			ptr := int(bo.Uint32(t[e+8:]))
			if ptr >= 8 && ptr+2 <= len(t) && bo.Uint16(t[ptr:]) > 0 {
				rep.GPS = true
			}
		}
	}
}

// ---------- PNG ----------

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

var pngKeep = map[string]bool{
	"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "iCCP": true,
	"sBIT": true, "bKGD": true, "hIST": true, "pHYs": true, "sPLT": true,
	"acTL": true, "fcTL": true, "fdAT": true, "cICP": true, "mDCV": true, "cLLI": true,
}

func stripPNG(in []byte) ([]byte, *Report, error) {
	rep := &Report{}
	out := make([]byte, 0, len(in))
	out = append(out, pngSig...)
	i := len(pngSig)
	for {
		if i+12 > len(in) {
			return nil, nil, errors.New("corrupt PNG: truncated, no IEND chunk")
		}
		l := int(binary.BigEndian.Uint32(in[i:]))
		if l < 0 || l > len(in) || i+12+l > len(in) {
			return nil, nil, errors.New("corrupt PNG: bad chunk length")
		}
		typ := string(in[i+4 : i+8])
		chunk := in[i : i+12+l]
		critical := typ[0]&0x20 == 0
		if critical || pngKeep[typ] {
			out = append(out, chunk...)
		} else {
			switch typ {
			case "eXIf":
				rep.add("EXIF", len(chunk))
				analyzeTIFF(chunk[8:8+l], rep)
			case "tEXt", "zTXt", "iTXt":
				rep.add("text/XMP", len(chunk))
			case "tIME":
				rep.add("timestamp", len(chunk))
			default:
				rep.add("chunk "+typ, len(chunk))
			}
		}
		i += 12 + l
		if typ == "IEND" {
			rep.Trailing = len(in) - i
			return out, rep, nil
		}
	}
}

// ---------- WebP ----------

func stripWebP(in []byte) ([]byte, *Report, error) {
	rep := &Report{}
	size := int(binary.LittleEndian.Uint32(in[4:]))
	end := 8 + size
	if end > len(in) || end < 12 {
		end = len(in)
	}
	rep.Trailing = len(in) - end
	out := make([]byte, 0, end)
	out = append(out, in[:12]...)
	i := 12
	for i+8 <= end {
		fourcc := string(in[i : i+4])
		l := int(binary.LittleEndian.Uint32(in[i+4:]))
		total := 8 + l + (l & 1)
		if l < 0 || i+8+l > end {
			return nil, nil, errors.New("corrupt WebP: bad chunk length")
		}
		if i+total > end { // missing final pad byte
			total = end - i
		}
		chunk := in[i : i+total]
		switch fourcc {
		case "EXIF":
			rep.add("EXIF", total)
			d := in[i+8 : i+8+l]
			d = bytes.TrimPrefix(d, []byte("Exif\x00\x00"))
			analyzeTIFF(d, rep)
		case "XMP ":
			rep.add("XMP", total)
		case "VP8X":
			c := append([]byte(nil), chunk...)
			if l >= 1 {
				c[8] &^= 0x08 | 0x04 // clear EXIF and XMP flags
			}
			out = append(out, c...)
		default:
			out = append(out, chunk...)
		}
		i += total
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, rep, nil
}
