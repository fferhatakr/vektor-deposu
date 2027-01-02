#!/usr/bin/env bash
# ★ BU SCRIPT SİZİN YAZACAĞINIZ KISIMDIR.
#
# Ödev dokümanındaki T2 ve T3 senaryolarını otomatik çalıştırmalı ve her biri
# için sonucu GECTI ya da KALDI olarak basmalıdır. Örnek çıktı:
#
#   T2 (1 düğüm kill -9, 10.000 GET + 20 ASK):  GECTI
#   T3 (yük altında kill -9 ve yeniden başlatma): KALDI  (OK almış 3 id okunamadı: 4411 4412 4415)
#
# İpuçları:
#   - Kümeyi sahte-embedder ile başlatınız (EMBEDDER=sahte-embedder).
#   - Düğüm öldürmek:   docker kill -s KILL vektor-deposu-dugum-3
#     başlatmak:        docker start vektor-deposu-dugum-3
#   - Komut göndermek:  scripts/yukle.sh, scripts/sor.sh ya da doğrudan nc
#   - OK almış id'lerin listesini bir dosyada tutunuz; sonra hepsini GET ile doğrulayınız.
set -euo pipefail

T2_SAYI="${T2_SAYI:-10000}"
T2_ILK="${T2_ILK:-1}"
T3_SAYI="${T3_SAYI:-2000}"
T3_ILK="${T3_ILK:-100001}"

# Geçici dosyalar betik bitince (hata olsa bile) otomatik silinir.
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# Koordinatöre tek seferde komut gönderir (-T: script içinde TTY açılmasını kapatır).
kume_komut() {
    docker compose exec -T koordinator nc -N 127.0.0.1 7000
}

# STATS çıktısında CANLI görünen düğüm sayısını döndürür.
canli_dugum_sayisi() {
    printf 'STATS\nQUIT\n' | kume_komut | awk '/^DUGUM / && $4=="CANLI" { n++ } END { print n+0 }'
}

# id<TAB>metin dosyasındaki her kaydın GET cevabını beklenen metinle birebir karşılaştırır.
get_dogrula() {
    local veri_dosyasi="$1"
    local sonuc_dosyasi="$TMP/get_cevap.txt"
    local beklenen_dosyasi="$TMP/get_beklenen.txt"

    awk -F'\t' '{ printf "GET %s\n", $1 } END { print "QUIT" }' "$veri_dosyasi" |
        kume_komut | awk '{ sub(/\r$/, ""); if ($0 != "BYE") print }' > "$sonuc_dosyasi"

    awk -F'\t' '{ printf "TEXT %s\n", $2 }' "$veri_dosyasi" > "$beklenen_dosyasi"

    diff -q "$beklenen_dosyasi" "$sonuc_dosyasi" >/dev/null
}

# 20 sabit ASK 10 sorgusunun yalnızca id sırasını alır (5/5 -> 4/5 değişimini yoksayar).
ask20_al() {
    local cikti="$1"
    {
        for i in $(seq 0 19); do
            id=$((T2_ILK + i))
            printf 'ASK 10 kayit %d ornek cumle konu %d veri\n' "$id" "$((id % 20))"
        done
        echo "QUIT"
    } | kume_komut | awk '
        { sub(/\r$/, "") }
        /^BYE$/     { next }
        /^RESULTS / { q++; print "SORGU_" q "_SAYI " $2; next }
        /^ERROR /   { print "SORGU_" q "_HATA " $0; next }
        { print "SORGU_" q " " $1 }
    ' > "$cikti"
}

# Çalışan düğümlerin konteyner ID listesini al.
mapfile -t DUGUMLER < <(docker compose ps --status running -q dugum | sort)
if [ "${#DUGUMLER[@]}" -lt 2 ]; then
    echo "Hata: En az 2 çalışan düğüm gerekiyor. Önce 'docker compose up --build -d' çalıştırın."
    exit 1
fi

HEDEF_T2="${DUGUMLER[0]}"
HEDEF_T3="${DUGUMLER[$((RANDOM % ${#DUGUMLER[@]}))]}"

# ==================== T2 ====================
echo "=== T2 başlıyor ($T2_SAYI kayıt + 1 düğüm kill -9) ==="
T2_SONUC="GECTI"
T2_NEDEN=""

# 1) Her seferinde aynı test kayıtlarını üret.
awk -v ilk="$T2_ILK" -v n="$T2_SAYI" 'BEGIN {
    for (i = ilk; i < ilk + n; i++) {
        printf "%d\tkayit %d ornek cumle konu %d veri\n", i, i, (i % 20)
    }
}' > "$TMP/t2_veri.tsv"

# 2) Kayıtları ekle ve kaç tanesi OK döndü say.
awk -F'\t' '{ printf "ADD %s %s\n", $1, $2 } END { print "QUIT" }' "$TMP/t2_veri.tsv" |
    kume_komut | awk '{ sub(/\r$/, ""); if ($0 != "BYE") print }' > "$TMP/t2_add_cevap.txt"

t2_ok="$(awk '$0=="OK" { n++ } END { print n+0 }' "$TMP/t2_add_cevap.txt")"
if [ "$t2_ok" -ne "$T2_SAYI" ]; then
    T2_SONUC="KALDI"
    T2_NEDEN="ADD sonrası OK sayısı $t2_ok / $T2_SAYI"
fi

# 3) Çökme öncesi 20 sabit ASK 10 sonucunu kaydet.
if [ "$T2_SONUC" = "GECTI" ]; then
    ask20_al "$TMP/t2_ask_once.txt"
    if ! [ -s "$TMP/t2_ask_once.txt" ] || grep -q '_HATA' "$TMP/t2_ask_once.txt"; then
        T2_SONUC="KALDI"
        T2_NEDEN="Çökme öncesi ASK 10 sorgularında hata oluştu"
    fi
fi

# 4) Düğümü öldür, 6 sn kalp atışı zaman aşımının dolmasını bekle, sonra kontrol et.
if [ "$T2_SONUC" = "GECTI" ]; then
    echo "T2 hedef düğüm öldürülüyor: ${HEDEF_T2:0:12}"
    docker kill -s KILL "$HEDEF_T2" >/dev/null
    sleep 7

    if ! get_dogrula "$TMP/t2_veri.tsv"; then
        T2_SONUC="KALDI"
        T2_NEDEN="Düğüm öldükten sonra GET yanıtları beklenenle eşleşmedi"
    fi

    if [ "$T2_SONUC" = "GECTI" ]; then
        ask20_al "$TMP/t2_ask_sonra.txt"
        if ! diff -q "$TMP/t2_ask_once.txt" "$TMP/t2_ask_sonra.txt" >/dev/null; then
            T2_SONUC="KALDI"
            T2_NEDEN="Düğüm öldükten sonra ASK 10 sonuçları değişti"
        fi
    fi

    # T3'e tüm düğümler canlıyken geçmek için öldürülen düğümü geri aç.
    docker start "$HEDEF_T2" >/dev/null
    sleep 5
fi

if [ "$T2_SONUC" = "GECTI" ]; then
    echo "T2 (1 düğüm kill -9, $T2_SAYI GET + 20 ASK): GECTI"
else
    echo "T2 (1 düğüm kill -9, $T2_SAYI GET + 20 ASK): KALDI ($T2_NEDEN)"
fi

# ==================== T3 ====================
echo "=== T3 başlıyor ($T3_SAYI kayıt yüklenirken rastgele düğüm kill -9) ==="
T3_SONUC="GECTI"
T3_NEDEN=""

onceki_canli="$(canli_dugum_sayisi)"

awk -v ilk="$T3_ILK" -v n="$T3_SAYI" 'BEGIN {
    for (i = ilk; i < ilk + n; i++) {
        printf "%d\tkayit %d t3 cokme denemesi konu %d veri\n", i, i, (i % 20)
    }
}' > "$TMP/t3_veri.tsv"

# Yüklemeyi arka planda başlat (&).
awk -F'\t' '{ printf "ADD %s %s\n", $1, $2 } END { print "QUIT" }' "$TMP/t3_veri.tsv" |
    kume_komut > "$TMP/t3_add_cevap_ham.txt" &
yuk_pid=$!

# Yazma başladıktan hemen sonra öldürmek için ilk cevabı bekle.
for _ in $(seq 1 40); do
    if [ -s "$TMP/t3_add_cevap_ham.txt" ]; then
        break
    fi
    sleep 0.05
done

echo "T3 hedef düğüm öldürülüyor: ${HEDEF_T3:0:12}"
docker kill -s KILL "$HEDEF_T3" >/dev/null
wait "$yuk_pid" || true

# Yalnızca OK almış id'leri istek dosyasıyla sırasına göre eşleştir.
awk -F'\t' '
    NR==FNR { id[NR]=$1; metin[NR]=$2; next }
    { sub(/\r$/, "") }
    $0=="BYE" { next }
    {
        satir++
        if ($0=="OK" && satir in id) print id[satir] "\t" metin[satir]
    }
' "$TMP/t3_veri.tsv" "$TMP/t3_add_cevap_ham.txt" > "$TMP/t3_ok.tsv"

t3_ok_sayisi="$(wc -l < "$TMP/t3_ok.tsv" | tr -d ' ')"
echo "T3: OK alan kayıt sayısı = $t3_ok_sayisi"

# Öldürülen düğümü yeniden başlat, kurtarma ve kalp atışı için bekle.
docker start "$HEDEF_T3" >/dev/null
sleep 7

calisiyor_mu="$(docker inspect -f '{{.State.Running}}' "$HEDEF_T3" 2>/dev/null || echo false)"
sonraki_canli="$(canli_dugum_sayisi)"

if [ "$t3_ok_sayisi" -eq 0 ]; then
    T3_SONUC="KALDI"
    T3_NEDEN="Hiçbir ADD isteği OK almadı"
elif [ "$calisiyor_mu" != "true" ]; then
    T3_SONUC="KALDI"
    T3_NEDEN="Yeniden başlatılan düğüm açık kalamadı"
elif [ "$sonraki_canli" -lt "$onceki_canli" ]; then
    T3_SONUC="KALDI"
    T3_NEDEN="Yeniden başlatılan düğüm kümeye CANLI dönemedi ($sonraki_canli / $onceki_canli)"
elif ! get_dogrula "$TMP/t3_ok.tsv"; then
    T3_SONUC="KALDI"
    T3_NEDEN="OK almış bazı kayıtlar GET ile okunamadı veya bozuldu"
fi

if [ "$T3_SONUC" = "GECTI" ]; then
    echo "T3 (yük altında kill -9 ve yeniden başlatma): GECTI"
else
    echo "T3 (yük altında kill -9 ve yeniden başlatma): KALDI ($T3_NEDEN)"
fi

if [ "$T2_SONUC" = "GECTI" ] && [ "$T3_SONUC" = "GECTI" ]; then
    exit 0
fi
exit 1

