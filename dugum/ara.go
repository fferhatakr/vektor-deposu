package dugum

import (
	"os"
	"sync"
	"syscall"
	"unsafe"

	"vektordeposu/vektor"
)

const kayitBoyu = 8 + vektor.Bayt // id + vektör = 1544 bayt

// aramaIndeksi, vektor.dat dosyasını mmap ile okuyup arama yapar.
type aramaIndeksi struct {
	kilit  sync.RWMutex
	dosya  *os.File
	harita []byte // belleğe eşlenen bölge (dosyadan büyük olabilir)
	sayi   int    // aranabilecek tam kayıt sayısı
}

// Guncelle, dosyada artık "sayi" tane tam kayıt olduğunu bildirir.
// Kaydet, fsync'ten sonra bunu çağırmalıdır.
func (a *aramaIndeksi) Guncelle(sayi int) error {
	a.kilit.Lock() // yazma kilidi: o anda hiçbir arama çalışmaz
	defer a.kilit.Unlock()

	gerekli := sayi * kayitBoyu
	if gerekli > len(a.harita) {
		// Her seferinde yeniden eşlememek için iki katını ayır.
		yeniBoy := max(2*gerekli, 1024*kayitBoyu)
		yeni, err := syscall.Mmap(int(a.dosya.Fd()), 0, yeniBoy, syscall.PROT_READ, syscall.MAP_SHARED)
		if err != nil {
			return err
		}
		if a.harita != nil {
			if err := syscall.Munmap(a.harita); err != nil {
				syscall.Munmap(yeni)
				return err
			}
		}
		a.harita = yeni
	}
	a.sayi = sayi
	return nil
}

// enYakinlar, sorguya en çok benzeyen k kaydın id ve skorunu döndürür.
func (a *aramaIndeksi) enYakinlar(sorgu []float32, k int) []vektor.Sonuc {
	if k <= 0 || len(sorgu) != vektor.Boyut {
		return nil
	}
	a.kilit.RLock() // okuma kilidi: aramalar birbirini beklemez
	defer a.kilit.RUnlock()

	var s []vektor.Sonuc
	for i := 0; i < a.sayi; i++ {
		bas := i * kayitBoyu
		id := *(*uint64)(unsafe.Pointer(&a.harita[bas]))
		// Kopyalamadan, eşlenen baytlara float32 dizisi olarak bak.
		v := unsafe.Slice((*float32)(unsafe.Pointer(&a.harita[bas+8])), vektor.Boyut)
		s = append(s, vektor.Sonuc{ID: id, Skor: vektor.IcCarpim(sorgu, v)})
		if len(s) >= 2*k+1000 { // liste şişmesin, ara ara buda
			s = vektor.EnIyiK(s, k)
		}
	}
	return vektor.EnIyiK(s, k)
}

func (a *aramaIndeksi) Kapat() error {
	a.kilit.Lock()
	defer a.kilit.Unlock()
	a.sayi = 0
	if a.harita == nil {
		return nil
	}
	err := syscall.Munmap(a.harita)
	a.harita = nil
	return err
}
