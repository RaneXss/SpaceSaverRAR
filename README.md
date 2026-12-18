# SpaceSaverRAR

Extract a huge RAR archive when your disk can't hold both the archive and its contents.

SpaceSaverRAR reads the archive from start to end and, while it extracts, frees the disk space of the part it has already read. A 70 GB archive on a drive with 100 GB total (archive included) can be extracted as long as the unpacked data is smaller than 100 GB. When it finishes, the archive is gone.

> Türkçe kullanım için: [OKUBENI.txt](OKUBENI.txt). The program's own screens are in Turkish.

## How it works

- On NTFS, the archive file is made sparse and each range that has been read is deallocated with `FSCTL_SET_ZERO_DATA`, so free space grows while the output is written.
- In multi-volume archives (`part1.rar`, `part2.rar`, ...), each finished volume is also deleted. This part works on any file system, including exFAT/FAT32.
- Peak disk usage is about the larger of the archive and the unpacked size, plus roughly 80 MB.
- RAR decoding uses [nwaples/rardecode](https://github.com/nwaples/rardecode) (RAR 1.5 to RAR 5, solid, multi-volume and encrypted archives).

## Usage

1. Download [`SpaceSaverRAR.exe`](https://github.com/RaneXss/SpaceSaverRAR/raw/main/SpaceSaverRAR.exe) from this repository (Windows, 64-bit).
2. Drag the RAR file (the first part of a multi-volume set) onto the exe, or start the exe and drop the file into its window.
3. The program shows the archive size, the unpacked size and the free space. If normal extraction already fits, it offers that and leaves the archive alone.
4. Let it test the archive first (default). The test writes nothing and catches bad data or a wrong password before anything is deleted.
5. Type `EVET` ("yes") to confirm and start.

Windows SmartScreen may warn because the exe is not signed: "More info" > "Run anyway".

## Warnings

- **This deliberately destroys the archive as it goes.** If the run is interrupted (power loss, corrupt data, full disk, closing the window), the part that was not extracted yet cannot be recovered.
- Try it on a copy or a small archive first.
- The output folder must be on the same drive as the archive.
- Freeing space inside a single file needs NTFS. On exFAT/FAT32, single-volume archives are refused and multi-volume archives only free each volume when it is finished.
- Links in the archive and unsafe paths (`..`) are skipped.
- With Volume Shadow Copies (System Restore) on, Windows may keep the freed space reserved for a while.

## Building

Requires [Go](https://go.dev/dl/) 1.26 or newer.

```
go build -trimpath -ldflags "-s -w" -o SpaceSaverRAR.exe .
```

Cross-compiling from Linux or macOS:

```
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o SpaceSaverRAR.exe .
```

A Linux build also works (it uses `fallocate` hole punching) and was used for testing.

## Status

Tested on Linux with RAR4/RAR5 samples (solid and multi-volume) and 455 MB archives: output verified, archive shrinks as it is read, finished volumes are deleted, corrupt data is caught by the test step. Not yet tested on real Windows/NTFS.
