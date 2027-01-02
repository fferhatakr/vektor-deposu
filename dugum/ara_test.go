package dugum

import (
	"encoding/binary"
	"os"
	"sync"
	"testing"

	"vektordeposu/vektor"
)

func TestArama(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "vektor")
	if err != nil {
		t.Fatal(err)
	}
	a := &aramaIndeksi{dosya: f}
	defer a.Kapat()

	sorgu := make([]float32, vektor.Boyut)
	sorgu[0] = 1
	if len(a.enYakinlar(sorgu, 3)) != 0 {
		t.Fatal("boş depo sonuç vermemeli")
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // yazma sürerken arama
		defer wg.Done()
		for i := 0; i < 200; i++ {
			a.enYakinlar(sorgu, 3)
		}
	}()
	for i := 0; i < 5000; i++ {
		v := make([]float32, vektor.Boyut)
		v[0] = float32(i) / 5000
		kayit := binary.LittleEndian.AppendUint64(nil, uint64(i))
		if _, err := f.Write(append(kayit, vektor.Kodla(v)...)); err != nil {
			t.Fatal(err)
		}
		if err := a.Guncelle(i + 1); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()

	s := a.enYakinlar(sorgu, 3)
	if len(s) != 3 || s[0].ID != 4999 || s[2].ID != 4997 {
		t.Fatalf("yanlış sonuç: %v", s)
	}
}
