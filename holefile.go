package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
)

const (
	punchStep   = 64 << 20 // okunan veriyi en az 64 MB biriktikçe boşalt
	punchMargin = 16 << 20 // okuma konumunun gerisinde 16 MB güvenlik payı bırak
	punchAlign  = 1 << 20  // boşaltılan aralıkları 1 MB sınırına hizala
)

// holeFile, arşiv dosyasını sırayla okur ve okunup geride kalan kısmı
// diskten boşaltır (Windows/NTFS: seyrek dosya + FSCTL_SET_ZERO_DATA,
// Linux: fallocate PUNCH_HOLE). Seek desteklemez; böylece çözücü dosyayı
// yalnızca baştan sona okur.
type holeFile struct {
	f       *os.File
	path    string
	size    int64
	pos     int64
	punched int64
	sparse  bool
	eof     bool
	fsys    *destructiveFS
}

func (h *holeFile) Read(p []byte) (int, error) {
	n, err := h.f.Read(p)
	if n > 0 {
		h.pos += int64(n)
		atomic.AddInt64(&h.fsys.consumed, int64(n))
	}
	if errors.Is(err, io.EOF) {
		h.eof = true
	}
	if h.sparse && h.pos-h.punched >= punchStep+punchMargin {
		end := (h.pos - punchMargin) / punchAlign * punchAlign
		if end > h.punched {
			if perr := punchHole(h.f, h.punched, end-h.punched); perr != nil {
				return n, perr
			}
			atomic.AddInt64(&h.fsys.freed, end-h.punched)
			h.punched = end
		}
	}
	return n, err
}

func (h *holeFile) Stat() (fs.FileInfo, error) { return h.f.Stat() }

func (h *holeFile) Close() error {
	h.fsys.mu.Lock()
	h.fsys.closed = append(h.fsys.closed, h)
	h.fsys.mu.Unlock()
	return h.f.Close()
}

// destructiveFS, rardecode'a arşiv parçalarını (volume) açarken kullanılır.
// Yeni bir parça başarıyla açıldığında, daha önce kapanmış ve sonuna kadar
// okunmuş parçalar silinir. Böylece çok parçalı arşivlerde (part1, part2...)
// NTFS olmasa bile biten parçaların yeri geri kazanılır.
type destructiveFS struct {
	sparseOK bool
	readOnly bool // test ve normal çıkarma için: hiçbir şeyi silme

	mu       sync.Mutex
	opened   []*holeFile
	closed   []*holeFile
	deleted  map[string]bool
	consumed int64 // okunan toplam arşiv baytı
	freed    int64 // boşaltılan/silinen toplam bayt
}

func newDestructiveFS(sparseOK bool) *destructiveFS {
	return &destructiveFS{sparseOK: sparseOK, deleted: map[string]bool{}}
}

func (d *destructiveFS) Open(name string) (fs.File, error) {
	var f *os.File
	var err error
	if d.readOnly {
		f, err = os.Open(name)
	} else {
		f, err = openArchiveRW(name)
	}
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	h := &holeFile{f: f, path: name, size: st.Size(), fsys: d}
	if d.sparseOK && !d.readOnly {
		if err := setSparse(f); err != nil {
			f.Close()
			return nil, err
		}
		h.sparse = true
	}
	d.mu.Lock()
	if d.readOnly {
		d.opened = append(d.opened, h)
		d.mu.Unlock()
		return h, nil
	}
	// Yeni parça açıldı: önceki, kapanmış ve tamamen okunmuş parçaları sil.
	var keep []*holeFile
	for _, c := range d.closed {
		if c.path != name && (c.eof || c.pos >= c.size-1024) && !d.deleted[c.path] {
			if rerr := os.Remove(c.path); rerr == nil {
				d.deleted[c.path] = true
				atomic.AddInt64(&d.freed, c.size-c.punched)
				continue
			}
		}
		keep = append(keep, c)
	}
	d.closed = keep
	d.opened = append(d.opened, h)
	d.mu.Unlock()
	return h, nil
}

// removeAll, başarılı bitişten sonra kalan (artık boşaltılmış) parçaları siler.
func (d *destructiveFS) removeAll() {
	if d.readOnly {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range d.opened {
		if !d.deleted[h.path] {
			if os.Remove(h.path) == nil {
				d.deleted[h.path] = true
			}
		}
	}
}
