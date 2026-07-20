#!/usr/bin/env bash

set -Eeuo pipefail

CUSTOM_XUI_REPO="${CUSTOM_XUI_REPO:-Night-Zed/3x-ui-custom}"
VERSION="${1:-${VERSION:-}}"
SOURCE_REF="${CUSTOM_SOURCE_REF:-${VERSION}}"
GITHUB_TOKEN="${GITHUB_TOKEN:-}"
BASE_VERSION="${CUSTOM_BASE_VERSION:-v3.0.2}"

fail() { printf '[3x-ui custom] ERROR: %s\n' "$*" >&2; exit 1; }
[[ ${EUID} -eq 0 ]] || fail "请使用 root 权限运行"
[[ ${CUSTOM_XUI_REPO} =~ ^[^/]+/[^/]+$ ]] || fail "请设置 CUSTOM_XUI_REPO=所有者/仓库"
[[ -n ${VERSION} ]] || fail "请传入版本，例如 custom-v3.0.2-r1"
[[ ${VERSION} =~ ^custom-v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$ ]] || fail "版本格式应为 custom-v3.0.2-r1"

if [[ ! -x /usr/local/x-ui/x-ui ]]; then
    printf '[3x-ui custom] 首次安装官方基础版 %s\n' "${BASE_VERSION}"
    bash <(curl -fsSL "https://raw.githubusercontent.com/mhsanaei/3x-ui/${BASE_VERSION}/install.sh") "${BASE_VERSION}"
fi

work_dir="$(mktemp -d)"
trap 'rm -rf "${work_dir}"' EXIT
update_script="${work_dir}/custom-update.sh"

if [[ -n ${GITHUB_TOKEN} ]]; then
    curl -fsSL --retry 3 \
        -H "Authorization: Bearer ${GITHUB_TOKEN}" \
        -H "Accept: application/vnd.github.raw+json" \
        -o "${update_script}" \
        "https://api.github.com/repos/${CUSTOM_XUI_REPO}/contents/scripts/custom-update.sh?ref=${SOURCE_REF}"
else
    curl -fsSL --retry 3 \
        -o "${update_script}" \
        "https://raw.githubusercontent.com/${CUSTOM_XUI_REPO}/${SOURCE_REF}/scripts/custom-update.sh"
fi

chmod 0700 "${update_script}"
CUSTOM_XUI_REPO="${CUSTOM_XUI_REPO}" GITHUB_TOKEN="${GITHUB_TOKEN}" \
    bash "${update_script}" "${VERSION}"
