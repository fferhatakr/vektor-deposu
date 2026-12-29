package koordinator

import (
	"context" // Context, WithTimeout
	"errors"  // New
	"sync"    // Mutex
	"time"    // Second

	"vektordeposu/kumepb" // KaydetIstek
	"vektordeposu/vektor" // Sonuc
)

// Yerlesim, kayıtların hangi düğümlerde saklanacağına karar veren ve kayıtları
// o düğümlerden geri toplayan katmandır. İstemci sunucusu (sunucu.go) yalnızca
// bu arayüzü kullanmaktadır; kume.conf'taki YERLESIM değeriyle seçilmektedir:
//
//	YERLESIM=basit   BasitYerlesim (basit_yerlesim.go): hazır, geçici
//	YERLESIM=shard   ShardYerlesim (aşağıda): ★ sizin yazacağınız
type Yerlesim interface {
	// Ekle, kaydı R düğüme yazmaktadır. nil döndüyse kayıt R düğümde fsync ile
	// yazılmış ve katalog da diske fsync ile yazılmıştır ("OK bir sözdür").
	// Hatalar: ErrVar, ErrYetersizKopya.
	Ekle(ctx context.Context, id uint64, metin string, v []byte) error

	// Getir, kaydın metnini kopyaların bulunduğu düğümlerden okumaktadır.
	// Hatalar: ErrBulunamadi (katalogda yok), ErrErisilemez (bütün kopyalar ölü).
	Getir(ctx context.Context, id uint64) (string, error)

	// Sor, soru vektörüne en yakın k kaydı bulmaktadır. cevapVeren/sorgulanan,
	// istemciye "RESULTS n 4/5" biçiminde bildirilmektedir.
	Sor(ctx context.Context, v []byte, k int) (sonuclar []vektor.Sonuc, cevapVeren, sorgulanan int, err error)

	// Toplam, katalogdaki kayıt sayısıdır (STATS çıktısının TOPLAM satırı).
	Toplam() int
}

var (
	ErrVar           = errors.New("VAR")
	ErrYetersizKopya = errors.New("YETERSIZ_KOPYA")
	ErrBulunamadi    = errors.New("NOT_FOUND")
	ErrErisilemez    = errors.New("ERISILEMEZ")
	ErrYapilmadi     = errors.New("henüz yazılmadı")
)

// ★★★ BURADAN SONRASI SİZİN YAZACAĞINIZ KISIMDIR (Görev B: shard koordinasyonu) ★★★
//
// ShardYerlesim, kayıtları shard'lara bölmekte ve her shard'ı R düğümde
// saklamaktadır. Ayrıntılar ödev dokümanının "Görev B" bölümündedir. Özet:
//
//   - Shard haritası: hangi shard hangi düğümlerde? Shard sayısını, id → shard
//     eşlemesini ve yeni katılan düğümlerin nasıl kullanılacağını kurgulayınız.
//     Yük dengesi ölçütü: 10.000 ADD sonrasında her düğümdeki kayıt sayısı
//     ortalamanın ±%20'si içinde olmalıdır.
//   - Ekle: id katalogda varsa ErrVar. Aynı id için eşzamanlı iki Ekle'den yalnızca
//     biri başarılı olmalıdır. R düğüme Kaydet isteklerini PARALEL gönderiniz
//     (zaman aşımı 3 sn); başarısız olanların yerine başka canlı düğüm deneyiniz.
//     R onay toplanamazsa ErrYetersizKopya. R onay geldiyse katalog.log'a ekleyiniz
//     → fsync → nil.
//   - Katalog: katalog.log yalnızca sona ekleme ile yazılmaktadır, biçimi sizin
//     tasarımınızdır. Koordinatör kill -9 ile öldürülüp yeniden başlatıldığında
//     katalog diskten yüklenmelidir. Katalogda olmayan bir id, bir düğümde bulunsa
//     bile hiçbir cevapta görünmemelidir.
//   - Getir: kopyaları sırayla deneyiniz (canlılar önce, her biri 1 sn zaman aşımı).
//     Hiçbiri cevap vermezse ErrErisilemez.
//   - Sor: bütün canlı düğümlere PARALEL sorunuz (zaman aşımı 2 sn), sonuçları
//     birleştiriniz, aynı id'yi bir kez sayınız, katalogda olmayanları atınız,
//     en iyi k taneyi döndürünüz (vektor.EnIyiK hazırdır).
//
// Düğümlerin listesi ve onlara gRPC istemcisi kume.go'dadır:
// kume.CanliUyeler(), kume.Uye(id), kume.Istemci(id).

type ShardYerlesim struct {
	kume  *Kume
	kopya int    // R
	veri  string // katalog.log'un klasörü
	// TODO: katalog, shard haritası, kilitler...

	mu sync.Mutex //Koruma
	katalog map[uint64][]uint32 // Kayıt id -> bulunduğu düğümler
}

// YeniShardYerlesim, katalogu diskten yükleyip yerleşimi hazırlamaktadır.
func YeniShardYerlesim(kume *Kume, kopya int, veri string) (*ShardYerlesim, error) {
	// TODO
	return &ShardYerlesim{
		kume: kume,
		kopya:kopya,
		veri: veri,
		katalog: map[uint64][]uint32{},
	},nil
}


//Örnek 5 düğüm var ve kayıt numarası 23
//Hangi iki düğüme yazılır?
//4. düğüm ölüyse hangi ikisine yazılır?
const shardSayisi = 100
func (y *ShardYerlesim) ekleAdaylari(id uint64) []uint32{
	uyeler := y.kume.Uyeler() //Bütün düğümlerin listesi
	shard := int(id % shardSayisi) // Kaydın kutu numarası 

	var sonuc []uint32
	for i := range uyeler  {
		u := uyeler [(shard+i)%len(uyeler)] // Bakılan düğüm
		if u.Canli {
			sonuc = append(sonuc, u.ID)
		}
	}
	return sonuc
}


func (y *ShardYerlesim) gonder(ctx context.Context,dugumID uint32,id uint64,metin string, v[]byte) error {
	c, err := y.kume.Istemci(dugumID) // Düğümün id'sini al

	if err != nil {//Alınmadıysa hatayı bildir çık.
		return err
	}
	ctx,iptal := context.WithTimeout(ctx,3*time.Second) // En fazla 3 sn bekle
	defer iptal()//iş Bitince iptal et sayacı kapat

	_, err = c.Kaydet(ctx,&kumepb.KaydetIstek{Id:id,Metin:metin,Vektor:v}) // kaydet ve cevabı bekle
	return err
}

func (y *ShardYerlesim) oku(ctx context.Context, dugumID uint32,id uint64)(string,error){
	c, err := y.kume.Istemci(dugumID) // Hattı al
	if err != nil {
		return "",err
	}
	ctx , iptal := context.WithTimeout(ctx,time.Second) // 1 sn bekle
	defer iptal()
	cevap, err := c.Getir(ctx, &kumepb.GetirIstek{Id:id})

	if err != nil {
		return "",err

	}
	if !cevap.Bulundu {
		return "", ErrBulunamadi
	}

	return cevap.Metin, nil
}



func (y *ShardYerlesim) Ekle(ctx context.Context, id uint64, metin string, v []byte) error {

	// NUmara daha önceden eklendi mi? Kontrol sağlar
	y.mu.Lock()
	_, kayitli := y.katalog[id]
	y.mu.Unlock()
	if kayitli {
		return ErrVar
	}


	var yazilan []uint32
	for _ , dugumID := range y.ekleAdaylari(id){
		if len(yazilan) == y.kopya{
			break
		}
		if err := y.gonder(ctx, dugumID,id,metin,v); err == nil {
			yazilan = append(yazilan,dugumID)
		}
	}
	if len(yazilan) < y.kopya {
		return ErrYetersizKopya
	}

	y.mu.Lock()
	y.katalog[id] = yazilan
	y.mu.Unlock()
	return nil
}



func (y *ShardYerlesim) Getir(ctx context.Context, id uint64) (string, error) {
	y.mu.Lock()
	kopyalar , kayitli := y.katalog[id]
	y.mu.Unlock()


	if !kayitli {
		return "", ErrBulunamadi
	}

	for _, dugumID := range kopyalar {
		metin ,err:= y.oku(ctx,dugumID,id)
		if err == nil {
			return metin,nil
		}
	}
	return "", ErrErisilemez
}

func (y *ShardYerlesim) Sor(ctx context.Context, v []byte, k int) ([]vektor.Sonuc, int, int, error) {
	// TODO
	return nil, 0, 0, ErrYapilmadi
}

func (y *ShardYerlesim) Toplam() int {
	// TODO
	y.mu.Lock()
	defer y.mu.Unlock()
	return len(y.katalog)
}
