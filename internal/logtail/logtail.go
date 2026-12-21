// Package logtail reads the log files Traefik writes under the Panel's data
// directory, for the Logs page, and keeps the access log, which Traefik never
// rotates, under a size cap.
package logtail

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// window is the most bytes a single Read call pulls from the file.
const window = 256 << 10

// Read returns complete lines of the file at path and the offset to pass as
// after on the next call.
//   - after < 0: the tail, the last max lines of the file; next is the file size
//     (minus a trailing partial line).
//   - after >= 0: the lines that start at byte offset after, oldest first, at most max
//     of them; next is the offset just past the last returned line's newline.
//   - A file shorter than after was rotated or truncated: read from offset 0.
//   - A last line without its trailing '\n' is never returned (Traefik may be
//     mid-write); next stops before it.
//   - A missing file returns no lines, next 0 and no error.
//
// Lines are returned without the '\n'.
//
// ponytail: lines longer than the 256 KiB window are not handled (they are never
// returned, and follow stalls on them), and truncation between two polls that
// regrows the file past the old offset is not detected. Upgrade: track inode or
// a checksum of the first line.
func Read(path string, after int64, max int) (lines []string, next int64, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := fi.Size()

	if after < 0 {
		return tail(f, size, max)
	}
	if after > size {
		after = 0
	}
	buf, err := readAt(f, after, min(size-after, window))
	if err != nil {
		return nil, 0, err
	}
	nl := bytes.LastIndexByte(buf, '\n')
	if nl < 0 {
		return nil, after, nil
	}
	pos := 0
	for len(lines) < max {
		i := bytes.IndexByte(buf[pos:nl+1], '\n')
		if i < 0 {
			break
		}
		lines = append(lines, string(buf[pos:pos+i]))
		pos += i + 1
	}
	return lines, after + int64(pos), nil
}

func tail(f *os.File, size int64, max int) ([]string, int64, error) {
	from := size - window
	if from < 0 {
		from = 0
	}
	buf, err := readAt(f, from, size-from)
	if err != nil {
		return nil, 0, err
	}
	nl := bytes.LastIndexByte(buf, '\n')
	next := from + int64(nl+1)
	complete := buf[:nl+1]
	if from > 0 {
		// Started mid-line: the first segment is a fragment of a longer line.
		i := bytes.IndexByte(complete, '\n')
		if i < 0 {
			return nil, next, nil
		}
		complete = complete[i+1:]
	}
	if len(complete) == 0 {
		return nil, next, nil
	}
	all := strings.Split(string(complete[:len(complete)-1]), "\n")
	if len(all) > max {
		all = all[len(all)-max:]
	}
	return all, next, nil
}

// readAt reads up to n bytes at off; a file that shrank meanwhile yields fewer.
func readAt(f *os.File, off, n int64) ([]byte, error) {
	buf := make([]byte, n)
	read, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:read], nil
}

// Cap keeps the file at path under max bytes: when it is larger, its content is
// copied to path+".1" (replacing any earlier copy) and the file is truncated in
// place to zero. Traefik opens the access log with O_APPEND, so it keeps writing
// to the same file at its new end. A missing file is not an error.
//
// ponytail: bytes appended between the copy and the truncate are lost. Upgrade:
// rename the file and have Traefik reopen it, if that matters.
func Cap(path string, max int64) error {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Size() <= max {
		return nil
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path+".1"); err != nil {
		return err
	}
	return os.Truncate(path, 0)
}
