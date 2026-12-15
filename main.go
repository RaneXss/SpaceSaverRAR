// SpaceSaverRAR: büyük bir RAR arşivini, okunan kısmını diskten boşaltarak çıkarır.
// Böylece arşiv + çıkarılan dosyalar için aynı anda iki kat yer gerekmez.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/term"
)

const version = "1.0"

var stdin = bufio.NewReader(os.Stdin)

func interactive() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func readLine(prompt string) string {
	fmt.Print(prompt)
	s, _ := stdin.ReadString('\n')
	return strings.TrimSpace(s)
}

func readPassword(prompt string) string {
	if interactive() {
		fmt.Print(prompt)
		b, _ := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		return string(b)
	}
	return readLine(prompt)
}

func yes(prompt string, def bool) bool {
	for {
		a := strings.ToLower(readLine(prompt))
		switch a {
		case "":
			return def
		case "e", "evet", "y", "yes":
			return true
		case "h", "hayır", "hayir", "n", "no":
			return false
		}
	}
}

func human(n int64) string {
	f := float64(n)
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f GB", f/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", f/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", f/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func main() {
	fmt.Printf("SpaceSaverRAR %s - büyük RAR'ları az disk alanıyla çıkarır\n\n", version)
	err := run()
	if err != nil {
		fmt.Println()
		fmt.Println("HATA:", err)
	}
	if interactive() {
		readLine("\nKapatmak için Enter'a basın...")
	}
	if err != nil {
		os.Exit(1)
	}
}

type archiveInfo struct {
	volumes   []string
	size      int64 // tüm parçaların toplam boyutu
	largest   int64 // en büyük parça
	files     int
	dirs      int
	links     int
	unpacked  int64
	unknown   bool
	solid     bool
	encrypted bool
}

// scan yalnızca başlıkları okur (veriyi atlar); hızlıdır ve hiçbir şeyi değiştirmez.
func scan(path string, opts []rardecode.Option) (*archiveInfo, error) {
	rc, err := rardecode.OpenReader(path, opts...)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	info := &archiveInfo{}
	for {
		h, err := rc.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch {
		case h.IsDir:
			info.dirs++
		case h.LinkType != 0:
			info.links++
		default:
			info.files++
			if h.UnKnownSize {
				info.unknown = true
			} else {
				info.unpacked += h.UnPackedSize
			}
		}
		info.solid = info.solid || h.Solid
		info.encrypted = info.encrypted || h.Encrypted
	}
	dir := filepath.Dir(path)
	for _, v := range rc.Volumes() {
		full := filepath.Join(dir, v)
		st, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		info.volumes = append(info.volumes, full)
		info.size += st.Size()
		info.largest = max(info.largest, st.Size())
	}
	return info, nil
}

func defaultOutDir(archive string) string {
	base := filepath.Base(archive)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	base = regexp.MustCompile(`(?i)\.part0*\d+$`).ReplaceAllString(base, "")
	return filepath.Join(filepath.Dir(archive), base)
}

func run() error {
	// 1) Arşivi seç
	path := ""
	if len(os.Args) > 1 {
		path = os.Args[1]
	} else {
		fmt.Println("RAR dosyasını bu pencereye sürükleyip bırakın (veya yolunu yazın), sonra Enter'a basın.")
		fmt.Println("Çok parçalı arşivde (part1, part2...) ilk parçayı seçin.")
		path = readLine("> ")
	}
	path = strings.Trim(strings.TrimSpace(path), `"'`)
	if path == "" {
		return errors.New("dosya seçilmedi")
	}
	path, _ = filepath.Abs(path)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("dosya bulunamadı: %s", path)
	}

	// 2) Başlıkları oku (şifre gerekiyorsa sor)
	var opts []rardecode.Option
	fmt.Println("\nArşiv inceleniyor...")
	info, err := scan(path, opts)
	if errors.Is(err, rardecode.ErrArchiveEncrypted) {
		pw := readPassword("Arşiv şifreli. Şifre: ")
		opts = append(opts, rardecode.Password(pw))
		info, err = scan(path, opts)
	}
	if err != nil {
		return fmt.Errorf("arşiv okunamadı (bozuk, eksik parça veya yanlış şifre olabilir): %w", err)
	}
	if info.encrypted && len(opts) == 0 {
		pw := readPassword("Arşivdeki dosyalar şifreli. Şifre: ")
		opts = append(opts, rardecode.Password(pw))
	}

	fmt.Printf("  Parça sayısı     : %d\n", len(info.volumes))
	fmt.Printf("  Arşiv boyutu     : %s\n", human(info.size))
	fmt.Printf("  Dosya / klasör   : %d / %d\n", info.files, info.dirs)
	if info.unknown {
		fmt.Printf("  Açılmış boyut    : en az %s (bazı dosyaların boyutu bilinmiyor)\n", human(info.unpacked))
	} else {
		fmt.Printf("  Açılmış boyut    : %s\n", human(info.unpacked))
	}
	if info.solid {
		fmt.Println("  Tür              : katı (solid) arşiv")
	}
	if info.links > 0 {
		fmt.Printf("  Not: %d kısayol/bağlantı kaydı atlanacak.\n", info.links)
	}

	// 3) Hedef klasör
	def := defaultOutDir(path)
	out := strings.Trim(readLine(fmt.Sprintf("\nÇıkarılacak klasör (Enter = %s):\n> ", def)), `"'`)
	if out == "" {
		out = def
	}
	out, _ = filepath.Abs(out)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("klasör oluşturulamadı: %w", err)
	}
	notEmpty := false
	if ents, _ := os.ReadDir(out); len(ents) > 0 {
		notEmpty = true
	}

	// 4) Yer hesabı
	free, err := freeSpace(out)
	if err != nil {
		return fmt.Errorf("boş alan okunamadı: %w", err)
	}
	margin := max(int64(512<<20), info.unpacked/100)
	need := info.unpacked + margin
	same := sameVolume(path, out)
	sparseOK, fsName := sparseSupported(path)

	fmt.Printf("\n  Boş alan         : %s\n", human(free))
	fmt.Printf("  Gereken (pay dahil): %s\n", human(need))
	if info.unknown {
		fmt.Println("  UYARI: Bazı dosyaların boyutu bilinmediği için yer hesabı kesin değil.")
	}

	destructive := true
	if free >= need {
		fmt.Println("\nNormal çıkarma için yeterli yer var; arşivi silmeye gerek yok.")
		if yes("Arşive dokunmadan normal çıkarayım mı? [E/h] ", true) {
			destructive = false
		}
	} else {
		if !same {
			return fmt.Errorf("hedef klasör arşivden farklı bir sürücüde ve orada yer yetmiyor (gereken %s, boş %s); "+
				"arşivi silmek o sürücüde yer açmaz. Hedefi arşivle aynı sürücüde seçin", human(need), human(free))
		}
		usable := free + info.size
		if !sparseOK {
			if len(info.volumes) < 2 {
				return fmt.Errorf("bu sürücü (%s) okunan kısmı boşaltmayı desteklemiyor. Yer açarak çıkarma NTFS sürücülerde çalışır", fsName)
			}
			fmt.Printf("\nNot: Bu sürücü (%s) parça içinden yer boşaltmayı desteklemiyor; yalnızca biten parçalar silinecek.\n", fsName)
			usable = free + info.size - info.largest
		}
		if usable < need {
			return fmt.Errorf("arşiv silinerek bile yer yetmiyor: gereken %s, kullanılabilecek en fazla %s. "+
				"%s daha boş alan açın", human(need), human(usable), human(need-usable))
		}
		fmt.Println("\nNormal çıkarma için yer yetmiyor, ama arşivin okunan kısmı silinerek çıkarılabilir.")
	}

	// 5) Test (önerilir)
	fmt.Println("\nÖnce arşivi test etmenizi öneririm: hiçbir şey yazmaz, tüm dosyaların sağlamlığını")
	fmt.Println("(CRC) ve şifreyi kontrol eder. Çıkarma kadar sürebilir.")
	if yes("Test edilsin mi? [E/h] ", true) {
		fmt.Println("Test ediliyor...")
		if err := extract(path, "", info, opts, false, true, 0); err != nil {
			return fmt.Errorf("test başarısız, hiçbir şey silinmedi: %w", err)
		}
		fmt.Println("Test başarılı: arşiv sağlam.")
	} else if destructive {
		fmt.Println("Test atlandı. Bozuk veri veya yanlış şifre çıkarma sırasında ortaya çıkarsa arşivin kalanı kaybolur.")
	}

	// 6) Onay
	if destructive {
		fmt.Println()
		fmt.Println("================================ DİKKAT ================================")
		fmt.Println(" Bu işlem arşivi çıkarırken SİLER. İşlem bittiğinde arşiv tamamen gider.")
		fmt.Println(" Yarıda kalırsa (elektrik kesintisi, bozuk veri, disk dolması, pencereyi")
		fmt.Println(" kapatma) çıkarılmamış kısım KURTARILAMAZ; yeniden indirmeniz gerekir.")
		fmt.Println(" İşlem sürerken pencereyi kapatmayın, bilgisayarı kapatmayın.")
		if notEmpty {
			fmt.Println(" Hedef klasör boş değil: aynı adlı dosyaların üzerine yazılır.")
		}
		fmt.Println("========================================================================")
		if readLine("Devam etmek için EVET yazıp Enter'a basın: ") != "EVET" {
			return errors.New("iptal edildi, hiçbir şey silinmedi")
		}
	} else if notEmpty {
		if !yes("Hedef klasör boş değil; aynı adlı dosyaların üzerine yazılsın mı? [e/H] ", false) {
			return errors.New("iptal edildi")
		}
	}

	// 7) Çıkar
	keepAwake()
	fmt.Println("\nÇıkarılıyor...")
	start := time.Now()
	if err := extract(path, out, info, opts, destructive, false, free); err != nil {
		if destructive {
			return fmt.Errorf("%w\nÇıkarılan dosyalar %s içinde duruyor (son dosya eksik veya bozuk olabilir). "+
				"Arşivin işlenmiş kısmı silindi; kalan kısım büyük ihtimalle kullanılamaz", err, out)
		}
		return err
	}
	fmt.Printf("\nBitti (%s). Dosyalar: %s\n", time.Since(start).Round(time.Second), out)
	if destructive {
		fmt.Println("Arşiv dosyaları silindi.")
	}
	return nil
}

// safeJoin, arşivdeki yolu hedef klasörün dışına çıkamayacak şekilde birleştirir.
func safeJoin(root, name string) (string, error) {
	name = strings.ReplaceAll(name, `\`, "/")
	var parts []string
	for _, p := range strings.Split(name, "/") {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", fmt.Errorf("güvensiz yol atlandı: %s", name)
		}
		if runtime.GOOS == "windows" {
			p = windowsSafeName(p)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("boş dosya adı")
	}
	return filepath.Join(append([]string{root}, parts...)...), nil
}

var reservedNames = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

func windowsSafeName(p string) string {
	p = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, p)
	p = strings.TrimRight(p, ". ")
	if p == "" {
		p = "_"
	}
	if reservedNames.MatchString(p) {
		p = "_" + p
	}
	return p
}

// extract arşivi baştan sona okur. test=true ise hiçbir şey yazmaz.
// destructive=true ise okunan kısım diskten boşaltılır, biten parçalar silinir.
func extract(path, out string, info *archiveInfo, opts []rardecode.Option, destructive, test bool, startFree int64) error {
	sparseOK, _ := sparseSupported(path)
	dfs := newDestructiveFS(sparseOK && destructive)
	dfs.readOnly = !destructive
	ropts := append(append([]rardecode.Option{}, opts...), rardecode.FileSystem(dfs), rardecode.BufferSize(4<<20))

	rc, err := rardecode.OpenReader(path, ropts...)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			rc.Close()
		}
	}()

	var written int64
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		begin := time.Now()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			c := atomic.LoadInt64(&dfs.consumed)
			pct := 100 * float64(c) / float64(max(info.size, 1))
			speed := float64(c) / max(time.Since(begin).Seconds(), 1)
			line := fmt.Sprintf("\r  %%%5.1f  okunan %s / %s  %s/sn", pct, human(c), human(info.size), human(int64(speed)))
			if !test {
				line += "  yazılan " + human(atomic.LoadInt64(&written))
			}
			if destructive {
				line += "  boşaltılan " + human(atomic.LoadInt64(&dfs.freed))
				if out != "" {
					if f, err := freeSpace(out); err == nil {
						line += "  boş " + human(f)
					}
				}
			}
			fmt.Printf("%-110s", line)
		}
	}()
	finish := func() {
		close(stop)
		<-done
		fmt.Println()
	}

	buf := bufio.NewWriterSize(io.Discard, 4<<20)
	var current string
	for {
		h, err := rc.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			finish()
			return err
		}
		current = h.Name
		if test {
			if _, err := io.Copy(io.Discard, rc); err != nil {
				finish()
				return fmt.Errorf("%s: %w", current, err)
			}
			continue
		}
		target, jerr := safeJoin(out, h.Name)
		if h.IsDir {
			if jerr == nil {
				err = os.MkdirAll(target, 0o755)
			}
		} else if h.LinkType != 0 || jerr != nil {
			// Atlanan kayıtların verisi yine de okunmalı (katı arşivde sonraki dosyalar buna bağlı).
			_, err = io.Copy(io.Discard, rc)
		} else {
			err = writeFile(target, rc, buf, &written, h)
		}
		if err != nil {
			finish()
			return fmt.Errorf("%s: %w", current, err)
		}
	}
	finish()
	closed = true
	rc.Close()
	if destructive {
		dfs.removeAll()
	}
	return nil
}

type countWriter struct {
	w io.Writer
	n *int64
}

func (c countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	atomic.AddInt64(c.n, int64(n))
	return n, err
}

func writeFile(target string, r io.Reader, buf *bufio.Writer, written *int64, h *rardecode.FileHeader) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	buf.Reset(countWriter{f, written})
	_, err = io.Copy(buf, r)
	if err == nil {
		err = buf.Flush()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if !h.ModificationTime.IsZero() {
		os.Chtimes(target, h.ModificationTime, h.ModificationTime)
	}
	return nil
}
