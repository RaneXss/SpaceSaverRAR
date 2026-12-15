//go:build linux

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// Linux sürümü yalnızca test içindir: aynı mantık fallocate(PUNCH_HOLE) ile çalışır.

func openArchiveRW(name string) (*os.File, error) { return os.OpenFile(name, os.O_RDWR, 0) }

func setSparse(f *os.File) error { return nil }

func punchHole(f *os.File, off, n int64) error {
	err := unix.Fallocate(int(f.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE, off, n)
	if err != nil {
		return &os.PathError{Op: "fallocate", Path: f.Name(), Err: err}
	}
	return nil
}

func sparseSupported(path string) (bool, string) { return true, "linux" }

func freeSpace(dir string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func sameVolume(a, b string) bool {
	var sa, sb unix.Stat_t
	if unix.Stat(a, &sa) != nil || unix.Stat(b, &sb) != nil {
		return false
	}
	return sa.Dev == sb.Dev
}

func keepAwake() {}
