//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fsctlSetSparse     = 0x000900c4
	fsctlSetZeroData   = 0x000980c8
	fileSupportsSparse = 0x00000040
)

func longPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		p = a
	}
	if len(p) >= 240 && !strings.HasPrefix(p, `\\`) {
		return `\\?\` + p
	}
	return p
}

func openArchiveRW(name string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(longPath(name))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	h, err := windows.CreateFile(p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(h), name), nil
}

func setSparse(f *os.File) error {
	var ret uint32
	err := windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &ret, nil)
	if err != nil {
		return &os.PathError{Op: "FSCTL_SET_SPARSE", Path: f.Name(), Err: err}
	}
	return nil
}

type fileZeroDataInformation struct {
	FileOffset      int64
	BeyondFinalZero int64
}

func punchHole(f *os.File, off, n int64) error {
	z := fileZeroDataInformation{FileOffset: off, BeyondFinalZero: off + n}
	var ret uint32
	err := windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetZeroData,
		(*byte)(unsafe.Pointer(&z)), uint32(unsafe.Sizeof(z)), nil, 0, &ret, nil)
	if err != nil {
		return &os.PathError{Op: "FSCTL_SET_ZERO_DATA", Path: f.Name(), Err: err}
	}
	return nil
}

func volumeRoot(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}

// sparseSupported, yolun bulunduğu sürücünün seyrek dosya destekleyip
// desteklemediğini ve dosya sistemi adını döndürür (NTFS, exFAT, FAT32...).
func sparseSupported(path string) (bool, string) {
	root, err := volumeRoot(path)
	if err != nil {
		return false, "?"
	}
	rp, _ := windows.UTF16PtrFromString(root)
	var flags uint32
	fsName := make([]uint16, 64)
	if err := windows.GetVolumeInformation(rp, nil, 0, nil, nil, &flags, &fsName[0], uint32(len(fsName))); err != nil {
		return false, "?"
	}
	return flags&fileSupportsSparse != 0, windows.UTF16ToString(fsName)
}

func freeSpace(dir string) (int64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var avail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &totalFree); err != nil {
		return 0, err
	}
	return int64(avail), nil
}

func sameVolume(a, b string) bool {
	ra, err1 := volumeRoot(a)
	rb, err2 := volumeRoot(b)
	return err1 == nil && err2 == nil && strings.EqualFold(ra, rb)
}

var procSetThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// keepAwake, işlem sürerken bilgisayarın uyku moduna geçmesini engeller.
func keepAwake() {
	const esContinuous, esSystemRequired = 0x80000000, 0x00000001
	procSetThreadExecutionState.Call(uintptr(esContinuous | esSystemRequired))
}

// Ana goroutine'i aynı işletim sistemi iş parçacığında tut ki
// SetThreadExecutionState ayarı işlem boyunca geçerli kalsın.
func init() { runtime.LockOSThread() }
