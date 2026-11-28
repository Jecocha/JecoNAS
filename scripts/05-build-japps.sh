#!/bin/bash
# [5] Empaquetado offline de aplicaciones modulares JecoNAS (.japp) para volumen de datos
set -euo pipefail
. "$(dirname "$0")/../config.env"

APPS_OUT="/mnt/j/Google Antigravity/JecoNAS OS/apps"
mkdir -p "$BUILD/cache" "$APPS_OUT"

# 1. RustDesk Server 1.1.16 (hbbs + hbbr estáticos ARMv7)
RD_ZIP="$BUILD/cache/rustdesk-server-linux-armv7.zip"
RD_SHA="2e832e901680bc4eb8d5d17df867e2bc9731c0bdf064b27c35084494fc279be2"
if [ ! -f "$RD_ZIP" ]; then
    echo "[japp] Descargando RustDesk Server 1.1.16 armv7..."
    curl -fsSL "https://github.com/rustdesk/rustdesk-server/releases/download/1.1.16/rustdesk-server-linux-armv7.zip" -o "${RD_ZIP}.part"
    mv -f "${RD_ZIP}.part" "$RD_ZIP"
fi
echo "${RD_SHA}  ${RD_ZIP}" | sha256sum -c -

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

mkdir -p "$WORK/rd/payload"
python3 - "$RD_ZIP" "$WORK/rd/payload" <<'PYEOF'
import sys, zipfile, shutil, os
with zipfile.ZipFile(sys.argv[1]) as zf:
    for name in ("hbbs", "hbbr"):
        with zf.open("armv7/" + name) as src, open(os.path.join(sys.argv[2], name), "wb") as dst:
            shutil.copyfileobj(src, dst)
PYEOF
chmod 755 "$WORK/rd/payload/hbbs" "$WORK/rd/payload/hbbr"
HBBS_SHA=$(sha256sum "$WORK/rd/payload/hbbs" | awk '{print $1}')
HBBR_SHA=$(sha256sum "$WORK/rd/payload/hbbr" | awk '{print $1}')
cat > "$WORK/rd/manifest.json" <<EOF
{
  "id": "rustdesk",
  "name": "RustDesk Server",
  "version": "1.1.16",
  "arch": "armhf",
  "description": "Servidor propio ID (hbbs) y Relay (hbbr) con cifrado Ed25519.",
  "binaries": [
    {"path": "hbbs", "sha256": "${HBBS_SHA}"},
    {"path": "hbbr", "sha256": "${HBBR_SHA}"}
  ]
}
EOF
RD_JAPP="$APPS_OUT/rustdesk-server-1.1.16-armhf.japp"
tar --owner=0 --group=0 -czf "$RD_JAPP" -C "$WORK/rd" manifest.json payload

# 2. AirDC++ Web Client 2.14.0 (armhf VFPv3-D16 sin NEON + web-resources)
ADC_TAR="$BUILD/cache/airdcpp_2.14.0_webui-2.14.0_armhf_portable.tar.gz"
ADC_SHA="7ed56200762c23dc5a86881dfd4972706018ff268561873cf002adcefe333176"
if [ ! -f "$ADC_TAR" ]; then
    echo "[japp] Descargando AirDC++ 2.14.0 armhf..."
    curl -fsSL "https://web-builds.airdcpp.net/stable/airdcpp_2.14.0_webui-2.14.0_armhf_portable.tar.gz" -o "${ADC_TAR}.part"
    mv -f "${ADC_TAR}.part" "$ADC_TAR"
fi
echo "${ADC_SHA}  ${ADC_TAR}" | sha256sum -c -

mkdir -p "$WORK/adc/payload"
tar -xzf "$ADC_TAR" --strip-components=1 -C "$WORK/adc/payload"
chmod 755 "$WORK/adc/payload/airdcppd"
[ -x "$WORK/adc/payload/airdcppd" ] && [ -d "$WORK/adc/payload/web-resources" ] || { echo "ERROR: AirDC++ incompleto"; exit 1; }
ADC_BIN_SHA=$(sha256sum "$WORK/adc/payload/airdcppd" | awk '{print $1}')
cat > "$WORK/adc/manifest.json" <<EOF
{
  "id": "airdcpp",
  "name": "AirDC++ Web Client",
  "version": "2.14.0",
  "arch": "armhf",
  "description": "Cliente web Direct Connect ARMv7 (compatible Armada 370 sin NEON).",
  "binaries": [
    {"path": "airdcppd", "sha256": "${ADC_BIN_SHA}"}
  ]
}
EOF
ADC_JAPP="$APPS_OUT/airdcpp-2.14.0-armhf.japp"
tar --owner=0 --group=0 -czf "$ADC_JAPP" -C "$WORK/adc" manifest.json payload

# 3. Transmission 4.1.4 (armhf sin NEON y amd64) auto-contenido con libs + WebUI oficial
build_transmission_japp() {
    local TARCH="$1"
    local TRIPLET="$2"
    local EXPECTED_BIN_SHA="$3"
    local DEB_CACHE="$BUILD/cache/transmission-${TARCH}"
    mkdir -p "$DEB_CACHE"

    local URL_LIST=""
    if [ "$TARCH" = "armhf" ]; then
        URL_LIST="
https://deb.debian.org/debian/pool/main/t/transmission/transmission-daemon_4.1.4+dfsg-1~bpo13+1_armhf.deb|b9e7c6111b0dc0685bc6a24fc826423e1a6ed1fa4299caa87bea055f6930ba7d
https://deb.debian.org/debian/pool/main/t/transmission/transmission-common_4.1.4+dfsg-1~bpo13+1_armhf.deb|42e8764a2afb2019c6c11b3d19b37bc99804d19ae0a12f09b282108f528bfbb3
https://deb.debian.org/debian/pool/main/libb/libb64/libb64-0d_1.2-5+b3_armhf.deb|83afb875f90ba10789f17ae2831040a66218b050c3c8eeb769e9c2ddcb46d04f
https://deb.debian.org/debian/pool/main/b/brotli/libbrotli1_1.1.0-2+deb13u1_armhf.deb|5fab89ce2678c4d9513694cf63ea9abb73f792090a7da9686916525e759011ed
https://deb.debian.org/debian/pool/main/c/curl/libcurl4t64_8.14.1-2+deb13u7_armhf.deb|f0f653aaa8909959fc32d3cd1237a8057a8f8411963c3ef76af33b5365a112d9
https://deb.debian.org/debian/pool/main/libd/libdeflate/libdeflate0_1.23-2_armhf.deb|8f49553f6210d33d81e79a07befd418e512bef37a687c7428622c6cfcd333baa
https://deb.debian.org/debian/pool/main/libe/libevent/libevent-core-2.1-7t64_2.1.13-stable-1~deb13u1_armhf.deb|0cc3bc7a099ba6199e24a1c9627d22bfc01446e89b2a418b821fe28b24f1b635
https://deb.debian.org/debian/pool/main/libe/libevent/libevent-extra-2.1-7t64_2.1.13-stable-1~deb13u1_armhf.deb|a45d1c17ca328f69e1193fb2ca2d4878c09b5fd19b105667c5379d66a82a5825
https://deb.debian.org/debian/pool/main/m/miniupnpc/libminiupnpc18_2.2.8-2+b2_armhf.deb|93992ebe5fbadd188b08718948441a1b15ba7dc7b9e7c99047632a6825477fed
https://deb.debian.org/debian/pool/main/libn/libnatpmp/libnatpmp1t64_20230423-1.2+b3_armhf.deb|df3a93b1d9c9e8868988855d1e7cbd9d8d23acdba37de4db3aad023a34d4f6eb
https://deb.debian.org/debian/pool/main/n/nghttp2/libnghttp2-14_1.64.0-1.1+deb13u2_armhf.deb|27dbaed244228aafdaaeae58eb52a775d0f670011d37df057073c9a6b500afde
https://deb.debian.org/debian/pool/main/n/nghttp3/libnghttp3-9_1.8.0-1_armhf.deb|3f6f5cfc72d45ec6a7265f177c830b367dce5fcfc2854419b99d3604204e6632
https://deb.debian.org/debian/pool/main/libp/libpsl/libpsl5t64_0.21.2-1.1+b1_armhf.deb|0dc5a9532b154c6ae848a8d90a6012ec9da4ea93d7959224c8a3dd64c8f00b4b
https://deb.debian.org/debian/pool/main/r/rtmpdump/librtmp1_2.4+20151223.gitfa8646d.1-2+b5_armhf.deb|49edacb8d45d35d614c7fcbc2e40de8a4ebd4bed92c5541fb3ee5ef84fe5bf57
"
    else
        URL_LIST="
https://deb.debian.org/debian/pool/main/t/transmission/transmission-daemon_4.1.4+dfsg-1~bpo13+1_amd64.deb|87f030db284cba5f20fa1dffe71faf72e84eabd7f3492c12fafcb0be9933b354
https://deb.debian.org/debian/pool/main/t/transmission/transmission-common_4.1.4+dfsg-1~bpo13+1_amd64.deb|f38e51a569f7e65407c3369c659975aa3ecab040914aed4a94251e4928fa7781
https://deb.debian.org/debian/pool/main/libb/libb64/libb64-0d_1.2-5+b3_amd64.deb|2eef02f6402a649d692181afe0eb26fce7b00b64092348284f7018420f8fbcde
https://deb.debian.org/debian/pool/main/b/brotli/libbrotli1_1.1.0-2+deb13u1_amd64.deb|db46824c60fee46aff3cc0be3e5f736bc606cae669b1fb17516a41e8073251a9
https://deb.debian.org/debian/pool/main/c/curl/libcurl4t64_8.14.1-2+deb13u7_amd64.deb|4f89bd3e7a33bbd8f7422817a8a8e2233c9e194fda9c331e33bf98705f525bfc
https://deb.debian.org/debian/pool/main/libd/libdeflate/libdeflate0_1.23-2_amd64.deb|5fe37fb79d53f5c91da6ba3ac4c1a8453e1f2b1ff0e0ea45189c5338bbfdbf82
https://deb.debian.org/debian/pool/main/libe/libevent/libevent-core-2.1-7t64_2.1.13-stable-1~deb13u1_amd64.deb|faa7d20cc8fa05ac3b0497065fa60bc920eacd3711ff039649d43a7aa34421ce
https://deb.debian.org/debian/pool/main/libe/libevent/libevent-extra-2.1-7t64_2.1.13-stable-1~deb13u1_amd64.deb|57ed9e9c63bd9f77633210d4abca21384439cac103cd1d430356f05ea3ec3278
https://deb.debian.org/debian/pool/main/m/miniupnpc/libminiupnpc18_2.2.8-2+b2_amd64.deb|40a88ddf25f4f0cab717c7cc56d32ba5a7c0f2ba0a465f3949284c6a3fab2450
https://deb.debian.org/debian/pool/main/libn/libnatpmp/libnatpmp1t64_20230423-1.2+b3_amd64.deb|bacf23fa77fc9c1d7481dbc74b065c002bef310f266b5f955994d0a2a91d86f7
https://deb.debian.org/debian/pool/main/n/nghttp2/libnghttp2-14_1.64.0-1.1+deb13u2_amd64.deb|a5c10b427f9dc625754a9f323b07f2a76932a10161888e6e040c8f9448c13f05
https://deb.debian.org/debian/pool/main/n/nghttp3/libnghttp3-9_1.8.0-1_amd64.deb|388e4c33b72829cbf0d098afdc8539fa5ba7458eddb077f5538fdb4d5538716b
https://deb.debian.org/debian/pool/main/libp/libpsl/libpsl5t64_0.21.2-1.1+b1_amd64.deb|59d42bb1f9ebc0d1776fe616efb08a7a8568b05982e00f70b03c63863db768ab
https://deb.debian.org/debian/pool/main/r/rtmpdump/librtmp1_2.4+20151223.gitfa8646d.1-2+b5_amd64.deb|93baa2004cbe6c8721b9e81beed078612540aef120970b4751305c51c6697368
"
    fi

    local EXT="$WORK/tr-${TARCH}-ext"
    local PKG="$WORK/tr-${TARCH}"
    mkdir -p "$EXT" "$PKG/payload/lib" "$PKG/payload/web"

    for entry in $URL_LIST; do
        local URL="${entry%%|*}"
        local SHA="${entry##*|}"
        local FNAME="$DEB_CACHE/$(basename "$URL")"
        if [ ! -f "$FNAME" ]; then
            echo "[japp] Descargando $(basename "$URL")..."
            curl -fsSL "$URL" -o "${FNAME}.part"
            mv -f "${FNAME}.part" "$FNAME"
        fi
        echo "${SHA}  ${FNAME}" | sha256sum -c - >/dev/null
        dpkg-deb -x "$FNAME" "$EXT"
    done

    cp -L "$EXT/usr/bin/transmission-daemon" "$PKG/payload/transmission-daemon"
    chmod 755 "$PKG/payload/transmission-daemon"

    for soname in libb64.so.0d libbrotlidec.so.1 libbrotlicommon.so.1 libcurl.so.4 libdeflate.so.0 \
                  libevent_core-2.1.so.7 libevent_extra-2.1.so.7 libminiupnpc.so.18 libnatpmp.so.1 \
                  libnghttp2.so.14 libnghttp3.so.9 libpsl.so.5 librtmp.so.1; do
        local SRC=""
        if [ -e "$EXT/usr/lib/$TRIPLET/$soname" ]; then
            SRC=$(readlink -f "$EXT/usr/lib/$TRIPLET/$soname")
        elif [ -e "$EXT/lib/$TRIPLET/$soname" ]; then
            SRC=$(readlink -f "$EXT/lib/$TRIPLET/$soname")
        fi
        [ -n "$SRC" ] && [ -f "$SRC" ] || { echo "ERROR: falta $soname ($TARCH)"; exit 1; }
        cp -L "$SRC" "$PKG/payload/lib/$soname"
        chmod 644 "$PKG/payload/lib/$soname"
    done

    cp -r "$EXT/usr/share/transmission/public_html/." "$PKG/payload/web/"
    rm -f "$PKG/payload/web/"*.map
    find "$PKG/payload" -type d -exec chmod 755 {} +
    find "$PKG/payload/web" -type f -exec chmod 644 {} +

    if [ -n "$(find "$PKG/payload" -type l)" ]; then
        echo "ERROR: enlaces simbólicos encontrados en payload Transmission ($TARCH)"
        exit 1
    fi

    local TR_BIN_SHA
    TR_BIN_SHA=$(sha256sum "$PKG/payload/transmission-daemon" | awk '{print $1}')
    if [ "$TR_BIN_SHA" != "$EXPECTED_BIN_SHA" ]; then
        echo "ERROR: SHA-256 inesperado de transmission-daemon ($TARCH): $TR_BIN_SHA != $EXPECTED_BIN_SHA"
        exit 1
    fi

    local ARCH_DESC="x86-64 (amd64)"
    if [ "$TARCH" = "armhf" ]; then
        ARCH_DESC="ARMv7 (compatible Armada 370 sin NEON)"
    fi
    cat > "$PKG/manifest.json" <<EOF
{
  "id": "transmission",
  "name": "Transmission BitTorrent",
  "version": "4.1.4",
  "arch": "${TARCH}",
  "description": "Cliente BitTorrent ligero con interfaz web oficial ${ARCH_DESC}.",
  "binaries": [
    {"path": "transmission-daemon", "sha256": "${TR_BIN_SHA}"}
  ]
}
EOF
    local OUT_JAPP="$APPS_OUT/transmission-4.1.4-${TARCH}.japp"
    tar --owner=0 --group=0 -czf "$OUT_JAPP" -C "$PKG" manifest.json payload
}

build_transmission_japp armhf arm-linux-gnueabihf 863c82c5e38bb969b21e5f105ddb7a979880ad0b1fc43155631ecd8271378290
build_transmission_japp amd64 x86_64-linux-gnu 0020dfb5e48dc1c5d629fd16b1f69d8cba6070525d8feb5a41b105228c4fb5ab

TR_ARM_JAPP="$APPS_OUT/transmission-4.1.4-armhf.japp"
TR_AMD_JAPP="$APPS_OUT/transmission-4.1.4-amd64.japp"

echo "=== Paquetes .japp generados ==="
ls -lh "$RD_JAPP" "$ADC_JAPP" "$TR_ARM_JAPP" "$TR_AMD_JAPP"
sha256sum "$RD_JAPP" "$ADC_JAPP" "$TR_ARM_JAPP" "$TR_AMD_JAPP"
