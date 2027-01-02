package koordinator

import (
	"bufio"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Katalog, hangi kaydın (id) hangi düğümlerde tutulduğunu bellekte ve
// diskteki katalog.log dosyasında saklar. Cümle ve vektör tutmaz.
type Katalog struct {
	mu       sync.RWMutex
	yol      string
	dosya    *os.File
	boyut    int64
	kayitlar map[uint64][]uint32 // fsync ile kesinleşmiş kayıtlar
	islemde  map[uint64]bool     // o anda ADD işlemi süren id'ler
}

// AcKatalog, katalog.log dosyasını açar (yoksa oluşturur), önceki kayıtları
// belleğe yükler ve çökmeden kalmış yarım/bozuk son satırı keser.
func AcKatalog(veriKlasoru string) (*Katalog, error) {
	if err := os.MkdirAll(veriKlasoru, 0o755); err != nil {
		return nil, fmt.Errorf("katalog klasörü oluşturulamadı: %w", err)
	}

	yol := filepath.Join(veriKlasoru, "katalog.log")
	f, err := os.OpenFile(yol, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("katalog.log açılamadı: %w", err)
	}

	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("katalog.log bilgisi alınamadı: %w", err)
	}

	kayitlar := make(map[uint64][]uint32)
	okuyucu := bufio.NewReader(f)
	var gecerliOfset int64

	//for döngüsü sağlam kayıtları RAM'e geri yükler ve kesme noktasını belirler.
	for {
		ham, okumaErr := okuyucu.ReadBytes('\n')
		if okumaErr != nil && okumaErr != io.EOF {
			f.Close()
			return nil, fmt.Errorf("katalog.log okunurken hata: %w", okumaErr)
		}
		if len(ham) > 0 {
			// Satır '\n' ile bitmiyorsa yazma sırasında çökme olmuştur; kesilecek.
			if okumaErr == io.EOF {
				log.Printf("katalog: sonda yarım satır bulundu, %d. bayttan kesiliyor", gecerliOfset)
				break
			}
			satir := strings.TrimRight(string(ham), "\r\n")
			id, dugumler, gecerli := katalogSatirCoz(satir)
			if !gecerli {
				log.Printf("katalog: bozuk satır bulundu, %d. bayttan kesiliyor", gecerliOfset)
				break
			}
			kayitlar[id] = dugumler
			gecerliOfset += int64(len(ham))
		}
		if okumaErr == io.EOF {
			break
		}
	}

	// Sondaki yarım veya bozuk kısmı ftruncate ile kes ve diske işle.
	if gecerliOfset < stat.Size() {
		if err := f.Truncate(gecerliOfset); err != nil {
			f.Close()
			return nil, fmt.Errorf("katalog.log kesilemedi: %w", err)
		}
		if err := f.Sync(); err != nil {
			f.Close()
			return nil, fmt.Errorf("katalog.log sync edilemedi: %w", err)
		}
	}

	if _, err := f.Seek(gecerliOfset, io.SeekStart); err != nil {
		f.Close()
		return nil, fmt.Errorf("katalog.log konumlanamadı: %w", err)
	}

	return &Katalog{
		yol:      yol,
		dosya:    f,
		boyut:    gecerliOfset,
		kayitlar: kayitlar,
		islemde:  make(map[uint64]bool),
	}, nil
}

// RezerveEt, ADD başlamadan önce çağrılır.
// Aynı id zaten katalogdaysa veya başka bir ADD şu an işliyorsa false döner (ErrVar).
func (k *Katalog) RezerveEt(id uint64) bool {
	k.mu.Lock()
	defer k.mu.Unlock()

	if _, varMi := k.kayitlar[id]; varMi {
		return false
	}
	if k.islemde[id] {
		return false
	}
	k.islemde[id] = true
	return true
}

// RezerviBirak, düğümlerden R onay toplanamazsa rezervasyonu iptal eder.
func (k *Katalog) RezerviBirak(id uint64) {
	k.mu.Lock()
	defer k.mu.Unlock()

	delete(k.islemde, id)
}

// Kaydet, R düğümden onay geldikten sonra çağrılır.
// Önce katalog.log'a yazar ve fsync eder; ancak başarılı olursa belleğe ekler.
func (k *Katalog) Kaydet(id uint64, dugumler []uint32) error {
	if len(dugumler) == 0 {
		k.RezerviBirak(id)
		return errors.New("katalog: boş düğüm listesi")
	}

	satir := katalogSatirYaz(id, dugumler)

	k.mu.Lock()
	defer k.mu.Unlock()

	if _, varMi := k.kayitlar[id]; varMi {
		delete(k.islemde, id)
		return ErrVar
	}

	oncekiBoyut := k.boyut
	n, err := k.dosya.Write(satir)
	if err == nil {
		err = k.dosya.Sync() // OK demeden önce diske kesinleştir (fsync)
	}
	if err != nil {
		_ = k.dosya.Truncate(oncekiBoyut)
		_, _ = k.dosya.Seek(oncekiBoyut, io.SeekStart)
		delete(k.islemde, id)
		return fmt.Errorf("katalog.log yazılamadı: %w", err)
	}

	k.boyut += int64(n)
	kopya := make([]uint32, len(dugumler))
	copy(kopya, dugumler)
	k.kayitlar[id] = kopya
	delete(k.islemde, id)
	return nil
}

// Dugumler, GET sırasında kaydın hangi düğümlerde durduğunu döndürür.
func (k *Katalog) Dugumler(id uint64) ([]uint32, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()

	d, varMi := k.kayitlar[id]
	if !varMi {
		return nil, false
	}
	kopya := make([]uint32, len(d))
	copy(kopya, d)
	return kopya, true
}

// VarMi, ASK sonuçlarında katalogda olmayan yarım kayıtları elemek için kullanılır.
func (k *Katalog) VarMi(id uint64) bool {
	k.mu.RLock()
	defer k.mu.RUnlock()

	_, varMi := k.kayitlar[id]
	return varMi
}

// Sayi, katalogdaki toplam kesinleşmiş kayıt sayısını döndürür (STATS -> TOPLAM).
func (k *Katalog) Sayi() int {
	k.mu.RLock()
	defer k.mu.RUnlock()

	return len(k.kayitlar)
}

// Kapat, katalog.log dosyasını kapatır.
func (k *Katalog) Kapat() error {
	k.mu.Lock()
	defer k.mu.Unlock()

	return k.dosya.Close()
}

// Biçim: "<id> <d1>,<d2> <crc32_hex>\n"
func katalogSatirYaz(id uint64, dugumler []uint32) []byte {
	var b strings.Builder
	b.WriteString(strconv.FormatUint(id, 10))
	b.WriteByte(' ')
	for i, d := range dugumler {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatUint(uint64(d), 10))
	}
	govde := b.String()
	crc := crc32.ChecksumIEEE([]byte(govde))
	return []byte(fmt.Sprintf("%s %08x\n", govde, crc))
}

func katalogSatirCoz(satir string) (uint64, []uint32, bool) {
	parcalar := strings.Fields(satir)
	if len(parcalar) != 3 {
		return 0, nil, false
	}
	govde := parcalar[0] + " " + parcalar[1]
	beklenenCRC := fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(govde)))
	if parcalar[2] != beklenenCRC {
		return 0, nil, false
	}
	id, err := strconv.ParseUint(parcalar[0], 10, 64)
	if err != nil {
		return 0, nil, false
	}
	dugumParcalari := strings.Split(parcalar[1], ",")
	if len(dugumParcalari) == 0 {
		return 0, nil, false
	}
	dugumler := make([]uint32, 0, len(dugumParcalari))
	for _, dp := range dugumParcalari {
		d, err := strconv.ParseUint(dp, 10, 32)
		if err != nil {
			return 0, nil, false
		}
		dugumler = append(dugumler, uint32(d))
	}
	return id, dugumler, true
}