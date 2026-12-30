#!/bin/sh
set -eu

# The aports archives contain the upstream recipes and patches for the BusyBox
# security revisions required on the Alpine branches used by the release images.
branch="$(cut -d. -f1,2 /etc/alpine-release)"
case "$branch" in
    3.22)
        floor=1.37.0-r24
        apk_floor=2.14.15-r0
        commit=e5808491252be4fa64843c0390813fd8d33edb40
        checksum=5a98a43bb76a24fb9f6a8ef75eef0a33a5700182ce7b44f998f7192283d0e688
        ;;
    3.24)
        floor=1.37.0-r35
        apk_floor=3.0.15-r0
        commit=6886ccb041fe43c9cf0f1a76ad3d9a1f2a24785c
        checksum=5150e71ef6bf7dc785aee0490b53dc10f5c6d66a420de1f3a42a3a04c42c05e3
        ;;
    3.25)
        floor=1.38.0-r13
        apk_floor=3.0.15-r0
        commit=4d62dac8d4f41291a4424ce7bc29773a53d72336
        checksum=572bb92388ec98d05f7e61a9667bf50a1f5c9ea7fe01e36472a1d9df0a064b26
        ;;
    *)
        printf 'Unsupported Alpine branch for the BusyBox security update: %s\n' "$branch" >&2
        exit 1
        ;;
esac

set -- "busybox>=$floor" "busybox-binsh>=$floor" "ssl_client>=$floor"
apk upgrade --no-cache
apk add --no-cache "apk-tools>=$apk_floor"
if apk add --no-cache "$@"; then
    busybox true
    /bin/sh -c ':'
    exit 0
fi

# Alpine mirrors can publish architecture builds at different times. Build
# the pinned upstream recipe for this branch when signed binaries are missing.
architecture="$(apk --print-arch)"
work="$(mktemp -d)"
cache="/var/cache/meetspace-busybox/$branch/$architecture/$floor/$commit"
mkdir -p "$cache/distfiles"
repository="$cache/signed"
pending=
index_key=
# cleanup удаляет временный ключ индекса, рабочий каталог и остатки незавершённой сборки.
cleanup() {
    if [ -n "$index_key" ]; then
        rm -f -- "$index_key"
    fi
    rm -rf -- "$work"
    if [ -n "$pending" ]; then
        rm -rf -- "$pending"
    fi
}
trap cleanup EXIT

# repository_complete проверяет наличие индекса, трёх пакетов BusyBox и единственного открытого ключа.
#
# @args
#   - $1: путь к локальному репозиторию APK.
repository_complete() {
    test -s "$1/main/$architecture/APKINDEX.tar.gz" || return 1
    for package in busybox busybox-binsh ssl_client; do
        test -s "$1/main/$architecture/$package-$floor.apk" || return 1
    done
    set -- "$1"/keys/*.rsa.pub
    [ "$#" -eq 1 ] && [ -s "$1" ]
}

# install_from_repository устанавливает пакеты по имени с ограничением минимальной версии.
# Ключ сборки действует лишь в рамках этой установки и не мешает официальным обновлениям.
#
# @args
#   - $1: каталог локального репозитория APK.
#   - $@: оставшиеся аргументы с именами и версиями пакетов.
install_from_repository() {
    selected_repository="$1"
    shift
    trusted_keys="$(mktemp -d "$work/keys.XXXXXXXX")" || return 1
    cp -R /etc/apk/keys/. "$trusted_keys/" || return 1
    cp "$selected_repository"/keys/*.rsa.pub "$trusted_keys/" || return 1
    apk --keys-dir "$trusted_keys" --repository "$selected_repository/main" add --no-cache "$@"
}

if repository_complete "$repository" && install_from_repository "$repository" "$@"; then
    busybox true
    /bin/sh -c ':'
    exit 0
fi

printf 'Building Alpine %s BusyBox %s for %s from pinned aports\n' "$branch" "$floor" "$architecture"
apk add --no-cache --virtual .meetspace-busybox-build abuild build-base curl
# abuild's dependency resolver reads the local repository indexes.
apk update
archive="$cache/aports.tar.gz"
# verify_archive сверяет SHA-256 архива aports с закреплённой контрольной суммой.
#
# @args
#   - $1: путь к проверяемому архиву.
verify_archive() {
    printf '%s  %s\n' "$checksum" "$1" | sha256sum -c -
}
if ! [ -f "$archive" ] || ! verify_archive "$archive"; then
    curl --fail --show-error --silent --location --proto '=https' --retry 3 \
        --output "$work/aports.tar.gz" \
        "https://gitlab.alpinelinux.org/api/v4/projects/alpine%2Faports/repository/archive.tar.gz?sha=$commit&path=main%2Fbusybox"
    verify_archive "$work/aports.tar.gz"
    cp "$work/aports.tar.gz" "$archive"
fi
tar -xzf "$archive" --strip-components=1 -C "$work"

export ABUILD_USERDIR="$work/abuild" REPODEST="$work/packages" SRCDEST="$cache/distfiles"
export MAKEFLAGS="${MAKEFLAGS:--j2}"
abuild-keygen -an
# abuild uses the system key directory when it indexes the freshly built APKs.
for public_key in "$ABUILD_USERDIR"/*.rsa.pub; do
    test -s "$public_key"
    candidate="/etc/apk/keys/${public_key##*/}"
    if [ -n "$index_key" ] || [ -e "$candidate" ] || [ -L "$candidate" ]; then
        printf 'Unexpected BusyBox build key: %s\n' "$candidate" >&2
        exit 1
    fi
    index_key="$candidate"
    cp "$public_key" "$index_key"
done
# The upstream package test suite makes external network requests. Keep the
# upstream build recipe and patches while disabling its network-dependent checks.
printf '\noptions="$options !check"\n' >> "$work/main/busybox/APKBUILD"
(cd "$work/main/busybox" && abuild -F -r)
rm -- "$index_key"
index_key=

# Promote a complete signed repository while BuildKit holds the cache lock.
# Store public verification material in the cache and keep the private key in
# the temporary work directory.
pending="$(mktemp -d "$cache/.signed.XXXXXXXX")"
mkdir "$pending/keys"
cp -R "$REPODEST/main" "$pending/"
cp "$ABUILD_USERDIR"/*.rsa.pub "$pending/keys/"
repository_complete "$pending"
install_from_repository "$pending" "$@"
apk --keys-dir "$trusted_keys" --repository "$pending/main" del --no-cache .meetspace-busybox-build
rm -f /var/cache/apk/APKINDEX.* /var/cache/apk/Packages.* /var/cache/apk/*.apk
busybox true
/bin/sh -c ':'
rm -rf -- "$repository"
mv "$pending" "$repository"
pending=
