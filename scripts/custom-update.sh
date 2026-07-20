#!/usr/bin/env bash

set -Eeuo pipefail

XUI_DIR="/usr/local/x-ui"
DB_DIR="/etc/x-ui"
BACKUP_ROOT="/var/backups/3x-ui-custom"
CUSTOM_XUI_REPO="${CUSTOM_XUI_REPO:-Night-Zed/3x-ui-custom}"
VERSION="${1:-${VERSION:-}}"
GITHUB_TOKEN="${GITHUB_TOKEN:-}"

log() { printf '[3x-ui custom] %s\n' "$*"; }
fail() { printf '[3x-ui custom] ERROR: %s\n' "$*" >&2; exit 1; }

[[ ${EUID} -eq 0 ]] || fail "请使用 root 权限运行"
[[ ${CUSTOM_XUI_REPO} =~ ^[^/]+/[^/]+$ ]] || fail "请设置 CUSTOM_XUI_REPO=所有者/仓库"
[[ -n ${VERSION} ]] || fail "请传入版本，例如 custom-v3.0.2-r1"
[[ ${VERSION} =~ ^custom-v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$ ]] || fail "版本格式应为 custom-v3.0.2-r1"
command -v curl >/dev/null || fail "缺少 curl"
command -v tar >/dev/null || fail "缺少 tar"
command -v sha256sum >/dev/null || fail "缺少 sha256sum"
command -v pgrep >/dev/null || fail "缺少 pgrep"
[[ -x ${XUI_DIR}/x-ui ]] || fail "未发现已安装的 3x-ui，请先运行 custom-install.sh"

case "$(uname -m)" in
    x86_64 | x64 | amd64) ARCH="amd64" ;;
    arm64 | aarch64 | armv8*) ARCH="arm64" ;;
    *) fail "当前仅支持 amd64 和 arm64" ;;
esac

WORK_DIR="$(mktemp -d)"
PACKAGE="x-ui-linux-${ARCH}.tar.gz"
CHECKSUM="${PACKAGE}.sha256"
BACKUP_DIR="${BACKUP_ROOT}/$(date +%Y%m%d-%H%M%S)-${VERSION}"
ROLLBACK_READY=false

cleanup() { rm -rf "${WORK_DIR}"; }

service_stop() {
    if command -v systemctl >/dev/null; then
        systemctl stop x-ui
    else
        rc-service x-ui stop
    fi
}

service_start() {
    if command -v systemctl >/dev/null; then
        systemctl start x-ui
    else
        rc-service x-ui start
    fi
}

service_active() {
    if command -v systemctl >/dev/null; then
        systemctl is-active --quiet x-ui
    else
        rc-service x-ui status >/dev/null 2>&1
    fi
}

rollback() {
    trap - ERR
    set +e
    log "健康检查失败，正在回滚"
    service_stop >/dev/null 2>&1
    [[ -d ${BACKUP_DIR}/x-ui ]] && rm -rf "${XUI_DIR}" && cp -a "${BACKUP_DIR}/x-ui" "${XUI_DIR}"
    if [[ -d ${BACKUP_DIR}/etc-x-ui ]]; then
        rm -rf "${DB_DIR}"
        cp -a "${BACKUP_DIR}/etc-x-ui" "${DB_DIR}"
    fi
    service_start >/dev/null 2>&1
    log "已回滚到升级前版本，备份位于 ${BACKUP_DIR}"
}

on_error() {
    status=$?
    if [[ ${ROLLBACK_READY} == true ]]; then
        rollback
    fi
    exit "${status}"
}

trap cleanup EXIT
trap on_error ERR

download_public_asset() {
    name="$1"
    curl -fL --retry 3 --connect-timeout 15 \
        -o "${WORK_DIR}/${name}" \
        "https://github.com/${CUSTOM_XUI_REPO}/releases/download/${VERSION}/${name}"
}

download_private_assets() {
    release_json="${WORK_DIR}/release.json"
    curl -fsSL --retry 3 \
        -H "Authorization: Bearer ${GITHUB_TOKEN}" \
        -H "Accept: application/vnd.github+json" \
        -o "${release_json}" \
        "https://api.github.com/repos/${CUSTOM_XUI_REPO}/releases/tags/${VERSION}"
    for name in "${PACKAGE}" "${CHECKSUM}"; do
        asset_url="$(awk -v wanted="${name}" '
            /"url": "https:\/\/api.github.com\/repos\/.*\/releases\/assets\// {
                url=$2; gsub(/[",]/, "", url)
            }
            /"name":/ {
                name=$2; gsub(/[",]/, "", name)
                if (name == wanted) { print url; exit }
            }
        ' "${release_json}")"
        [[ -n ${asset_url} ]] || fail "发布中缺少 ${name}"
        curl -fL --retry 3 \
            -H "Authorization: Bearer ${GITHUB_TOKEN}" \
            -H "Accept: application/octet-stream" \
            -o "${WORK_DIR}/${name}" "${asset_url}"
    done
}

health_check() {
    for _ in $(seq 1 30); do
        if service_active && pgrep -f 'xray.*bin/config.json' >/dev/null 2>&1; then
            settings="$(${XUI_DIR}/x-ui setting -show true 2>/dev/null || true)"
            port="$(printf '%s\n' "${settings}" | awk '/^port: / {print $2; exit}')"
            listen_ip="$(printf '%s\n' "${settings}" | awk '/^listenIP: / {print $2; exit}')"
            case "${listen_ip}" in
                "" | "0.0.0.0" | "::") host="127.0.0.1" ;;
                *:*) host="[${listen_ip}]" ;;
                *) host="${listen_ip}" ;;
            esac
            if [[ ${port} =~ ^[0-9]+$ ]]; then
                curl -ksS -o /dev/null --max-time 3 "https://${host}:${port}/" && return 0
                curl -sS -o /dev/null --max-time 3 "http://${host}:${port}/" && return 0
            fi
        fi
        sleep 1
    done
    return 1
}

log "下载 ${VERSION} (${ARCH})"
if [[ -n ${GITHUB_TOKEN} ]]; then
    download_private_assets
else
    download_public_asset "${PACKAGE}"
    download_public_asset "${CHECKSUM}"
fi

(
    cd "${WORK_DIR}"
    sha256sum -c "${CHECKSUM}"
    tar -xzf "${PACKAGE}"
)
[[ -x ${WORK_DIR}/x-ui/x-ui ]] || fail "发布包缺少 x-ui 可执行文件"

log "停止服务并备份"
service_stop
mkdir -p "${BACKUP_DIR}"
cp -a "${XUI_DIR}" "${BACKUP_DIR}/x-ui"
[[ -d ${DB_DIR} ]] && cp -a "${DB_DIR}" "${BACKUP_DIR}/etc-x-ui"
ROLLBACK_READY=true

log "安装 ${VERSION}"
cp -a "${WORK_DIR}/x-ui/." "${XUI_DIR}/"
chmod 0755 "${XUI_DIR}/x-ui" "${XUI_DIR}/x-ui.sh"
install -m 0755 "${XUI_DIR}/x-ui.sh" /usr/bin/x-ui
printf '%s\n' "${VERSION}" > "${XUI_DIR}/.custom-version"
chown -R root:root "${XUI_DIR}"
service_start

health_check
ROLLBACK_READY=false
trap - ERR
log "升级完成：${VERSION}"
log "备份位置：${BACKUP_DIR}"
