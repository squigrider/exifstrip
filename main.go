package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var version = "dev" // set at build time with -ldflags "-X main.version=..."

type options struct {
	outDir  string
	inplace bool
	used    map[string]bool
}

func usage() {
	fmt.Printf(`exifstrip %s - remove EXIF/GPS and other metadata from photos

USAGE
  exifstrip [options] <file|folder|pattern> ...

  Easiest way: drag one or more photos (or a folder) onto exifstrip.exe.

OPTIONS
  -o <folder>   write cleaned copies into this folder
  -r            go into sub-folders when given a folder
  -inplace      overwrite the originals instead of making *_clean copies
  -version      print the version

By default the original is untouched and a copy named <name>_clean.<ext>
is saved next to it. Supports JPEG, PNG and WebP. Pixels are not
re-encoded, so there is no quality loss. Options must come before file names.

EXAMPLES
  exifstrip holiday.jpg
  exifstrip -o cleaned C:\Photos\*.jpg
  exifstrip -r -inplace C:\Photos
`, version)
}

func main() {
	code := run()
	pauseIfOwnConsole()
	os.Exit(code)
}

func run() int {
	flags := flag.NewFlagSet("exifstrip", flag.ContinueOnError)
	flags.SetOutput(os.Stdout)
	flags.Usage = usage
	outDir := flags.String("o", "", "")
	inplace := flags.Bool("inplace", false, "")
	recursive := flags.Bool("r", false, "")
	showVersion := flags.Bool("version", false, "")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Println("exifstrip", version)
		return 0
	}
	if flags.NArg() == 0 {
		usage()
		return 2
	}
	if *inplace && *outDir != "" {
		fmt.Println("Error: -inplace and -o cannot be used together.")
		return 2
	}
	if *outDir != "" {
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			fmt.Println("Error:", err)
			return 1
		}
	}

	files, bad := collect(flags.Args(), *recursive)
	if len(files) == 0 && bad == 0 {
		fmt.Println("No image files found.")
		return 1
	}

	opt := &options{outDir: *outDir, inplace: *inplace, used: map[string]bool{}}
	cleaned, unchanged, failed := 0, 0, bad
	for _, f := range files {
		switch processFile(f, opt) {
		case resCleaned:
			cleaned++
		case resUnchanged:
			unchanged++
		default:
			failed++
		}
	}
	fmt.Printf("\nDone: %d cleaned, %d had no metadata, %d failed.\n", cleaned, unchanged, failed)
	if failed > 0 {
		return 1
	}
	return 0
}

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".jpe": true, ".jfif": true, ".png": true, ".webp": true,
}

func collect(args []string, recursive bool) (files []string, bad int) {
	var add func(p string, explicit bool)
	add = func(p string, explicit bool) {
		st, err := os.Stat(p)
		if err != nil {
			fmt.Printf("SKIP  %s: %v\n", p, err)
			bad++
			return
		}
		if !st.IsDir() {
			files = append(files, p)
			return
		}
		if recursive {
			filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() && wantInDir(path) {
					files = append(files, path)
				}
				return nil
			})
			return
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			fmt.Printf("SKIP  %s: %v\n", p, err)
			bad++
			return
		}
		for _, e := range entries {
			if !e.IsDir() && wantInDir(e.Name()) {
				files = append(files, filepath.Join(p, e.Name()))
			}
		}
	}
	for _, a := range args {
		if strings.ContainsAny(a, "*?[") {
			matches, _ := filepath.Glob(a)
			if len(matches) == 0 {
				fmt.Printf("SKIP  %s: no files match\n", a)
				bad++
			}
			for _, m := range matches {
				add(m, true)
			}
			continue
		}
		add(a, true)
	}
	return files, bad
}

// wantInDir filters files found by scanning a folder: image extensions only,
// and never our own previous output.
func wantInDir(path string) bool {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	if !imageExts[strings.ToLower(ext)] {
		return false
	}
	return !strings.HasSuffix(strings.TrimSuffix(base, ext), "_clean")
}

type result int

const (
	resFailed result = iota
	resCleaned
	resUnchanged
)

func outputPath(in string, opt *options) string {
	dir, base := filepath.Split(in)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if opt.outDir != "" {
		dir = opt.outDir
	}
	p := filepath.Join(dir, stem+"_clean"+ext)
	for n := 2; opt.used[strings.ToLower(p)]; n++ { // avoid collisions with -o and -r
		p = filepath.Join(dir, fmt.Sprintf("%s_clean_%d%s", stem, n, ext))
	}
	opt.used[strings.ToLower(p)] = true
	return p
}

func processFile(path string, opt *options) result {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Printf("FAIL  %s: %v\n", path, err)
		return resFailed
	}
	out, _, rep, err := Strip(data)
	if err != nil {
		fmt.Printf("FAIL  %s: %v\n", path, err)
		return resFailed
	}

	var dest string
	if opt.inplace {
		if !rep.Removed() {
			fmt.Printf("OK    %s: no metadata found\n", path)
			return resUnchanged
		}
		dest = path
		if err := writeReplace(path, out); err != nil {
			fmt.Printf("FAIL  %s: %v\n", path, err)
			return resFailed
		}
	} else {
		dest = outputPath(path, opt)
		if err := os.WriteFile(dest, out, 0o644); err != nil {
			fmt.Printf("FAIL  %s: %v\n", path, err)
			return resFailed
		}
	}

	res := resCleaned
	if !rep.Removed() {
		fmt.Printf("OK    %s: no metadata found (copy saved as %s)\n", path, dest)
		res = resUnchanged
	} else if opt.inplace {
		fmt.Printf("OK    %s: removed %s\n", path, rep.Summary())
	} else {
		fmt.Printf("OK    %s -> %s\n      removed %s\n", path, dest, rep.Summary())
	}
	if rep.Orientation > 1 {
		fmt.Printf("      NOTE: this photo relied on an EXIF rotation tag (orientation %d); some viewers may now show it sideways.\n", rep.Orientation)
	}
	return res
}

// writeReplace overwrites path via a temp file so a failure never leaves a half-written photo.
func writeReplace(path string, data []byte) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".exifstrip-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		if werr != nil {
			return werr
		}
		return cerr
	}
	os.Chmod(name, st.Mode().Perm())
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
