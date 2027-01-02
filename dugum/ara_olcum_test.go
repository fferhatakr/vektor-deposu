package dugum

// T5 ve M1. Çalıştırmak için:
//   OLCUM=1 go test -v -run Olcum -timeout 20m ./dugum/

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
	"math/rand"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"vektordeposu/vektor"
)

func rastgele(r *rand.Rand) []float32 {
	v := make([]float32, vektor.Boyut)
	var t float64
	for i := range v {
		v[i] = float32(r.NormFloat64())
		t += float64(v[i] * v[i])
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(t))
	}
	return v
}

func faultlar() (int64, int64) {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return int64(u.Minflt), int64(u.Majflt)
}

// readIleAra, karşılaştırma için aynı taramayı read ile yapar.
func readIleAra(f *os.File, sorgu []float32, k int) []vektor.Sonuc {
	f.Seek(0, io.SeekStart)
	tampon := make([]byte, 1024*kayitBoyu)
	var s []vektor.Sonuc
	for {
		n, err := io.ReadFull(f, tampon)
		for bas := 0; bas+kayitBoyu <= n; bas += kayitBoyu {
			v := unsafe.Slice((*float32)(unsafe.Pointer(&tampon[bas+8])), vektor.Boyut)
			s = append(s, vektor.Sonuc{ID: binary.LittleEndian.Uint64(tampon[bas:]), Skor: vektor.IcCarpim(sorgu, v)})
			if len(s) >= 2*k+1000 {
				s = vektor.EnIyiK(s, k)
			}
		}
		if err != nil {
			return vektor.EnIyiK(s, k)
		}
	}
}

func TestOlcum(t *testing.T) {
	if os.Getenv("OLCUM") == "" {
		t.Skip("OLCUM=1 ile çalışır")
	}
	const n = 1_000_000
	r := rand.New(rand.NewSource(1))
	f, err := os.CreateTemp(".", "olcum")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	w := bufio.NewWriterSize(f, 1<<20)
	for i := 0; i < n; i++ {
		w.Write(binary.LittleEndian.AppendUint64(nil, uint64(i)))
		w.Write(vektor.Kodla(rastgele(r)))
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	f.Sync()

	a := &aramaIndeksi{dosya: f}
	defer a.Kapat()
	if err := a.Guncelle(n); err != nil {
		t.Fatal(err)
	}
	sorgu := rastgele(r)

	olc := func(ad string, ara func() []vektor.Sonuc) {
		for tur := 1; tur <= 3; tur++ {
			min0, maj0 := faultlar()
			t0 := time.Now()
			if len(ara()) != 10 {
				t.Fatal("10 sonuç bekleniyordu")
			}
			sure := time.Since(t0)
			min1, maj1 := faultlar()
			t.Logf("%s tur %d: %v, minor=%d major=%d", ad, tur, sure, min1-min0, maj1-maj0)
		}
	}
	olc("read", func() []vektor.Sonuc { return readIleAra(f, sorgu, 10) })
	olc("mmap", func() []vektor.Sonuc { return a.enYakinlar(sorgu, 10) })
}
