# exifstrip

A tiny, dependency-free tool that removes EXIF/GPS and other metadata from photos.

- **Lossless:** it deletes metadata segments directly; pixels are never re-encoded.
- **Formats:** JPEG, PNG, WebP (detected by content, not file extension).
- **Removes:** EXIF (camera, date, GPS), XMP, IPTC/Photoshop, comments, embedded thumbnails, and any data hidden after the end of the image (e.g. motion-photo video). Colour profiles are kept.
- **Safe by default:** originals are untouched; a copy named `<name>_clean.<ext>` is written.
- Single static binary, standard library only.

## Use

```
exifstrip [options] <file|folder|pattern> ...

  -o <folder>   write cleaned copies into this folder
  -r            go into sub-folders when given a folder
  -inplace      overwrite originals instead of making *_clean copies
  -version      print version
```

Options must come before file names.

```
exifstrip holiday.jpg
exifstrip -o cleaned C:\Photos\*.jpg
exifstrip -r -inplace ~/Pictures
```

On Windows you can also drag photos or a folder onto `exifstrip.exe`; the window stays open until you press Enter.

### Known limitations
- HEIC/HEIF/AVIF and TIFF are not supported (the tool reports this and skips the file).
- If a photo relied on the EXIF orientation tag, some viewers will show it rotated after stripping. exifstrip prints a note when this applies.

## Build

Requires [Go](https://go.dev/dl/) 1.21 or newer. No other dependencies.

```
go build -trimpath -ldflags "-s -w" -o exifstrip .      # this machine
```

- Windows: run `build.bat`
- Every platform at once: `./build.sh v1.0.0` writes binaries and `SHA256SUMS` to `dist/`
  (Windows amd64/arm64/386, Linux amd64/arm64/arm, macOS amd64/arm64, FreeBSD amd64).
- Cross-compile one target by hand: `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o exifstrip .`

Run the tests with `go test ./...`.

### Releases
Pushing a tag like `v1.0.0` to GitHub runs `.github/workflows/build.yml`, which tests, builds all targets and attaches them to a GitHub Release.

## Layout
- `strip.go` – format parsers (JPEG, PNG, WebP) and the removal logic
- `main.go` – command-line interface
- `pause_windows.go` – keeps the window open after drag-and-drop on Windows
- `strip_test.go` – tests

## License
MIT, see `LICENSE`.
