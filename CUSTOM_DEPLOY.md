# 3x-ui 定制版发布与部署

当前定制基线：官方 `v3.0.2`。定制版本使用 `custom-v3.0.2-rN` 标签，例如首版 `custom-v3.0.2-r1`。

## 分支与版本

- `main`：已验证、可部署版本。
- `codex/*` 或其他功能分支：每次只开发一个功能。
- `custom-v3.0.2-rN`：不可修改的发行标签；每次发布递增 `rN`。
- 服务器配置和数据只保存在 `/etc/x-ui/x-ui.db`，禁止提交数据库、证书、密码和日志。

标签推送后，`custom-release.yml` 会测试前后端，构建 Linux `amd64/arm64` 完整安装包，生成 SHA-256 校验文件并创建 GitHub Release。

## 公开仓库部署

首次安装（会先执行官方 v3.0.2 安装流程，再升级为定制版）：

```bash
bash <(curl -fsSL "https://raw.githubusercontent.com/Night-Zed/3x-ui-custom/custom-v3.0.2-r1/scripts/custom-install.sh") "custom-v3.0.2-r1"
```

升级已有 VPS：

```bash
bash <(curl -fsSL "https://raw.githubusercontent.com/Night-Zed/3x-ui-custom/custom-v3.0.2-r2/scripts/custom-update.sh") "custom-v3.0.2-r2"
```

## 私有仓库部署

为每台 VPS 创建只有该仓库 `Contents: Read-only` 权限的细粒度 GitHub Token，不要使用账号主令牌。先通过 GitHub Contents API 下载脚本：

```bash
export CUSTOM_XUI_REPO="Night-Zed/3x-ui-custom"
export VERSION="custom-v3.0.2-r1"
read -rsp "GitHub read-only token: " GITHUB_TOKEN && echo
export GITHUB_TOKEN
curl -fsSL \
  -H "Authorization: Bearer $GITHUB_TOKEN" \
  -H "Accept: application/vnd.github.raw+json" \
  "https://api.github.com/repos/$CUSTOM_XUI_REPO/contents/scripts/custom-install.sh?ref=$VERSION" \
  -o /tmp/custom-install.sh
bash /tmp/custom-install.sh "$VERSION"
unset GITHUB_TOKEN
rm -f /tmp/custom-install.sh
```

## 安全升级与回滚

`custom-update.sh` 会：

1. 下载对应架构的完整发布包和 SHA-256 文件；
2. 校验发布包后再停止服务；
3. 备份 `/usr/local/x-ui` 和 `/etc/x-ui`；
4. 安装新版本并启动服务；
5. 检查面板监听和 Xray 主进程；
6. 检查失败时自动恢复程序和数据库。

备份保存在 `/var/backups/3x-ui-custom/`，成功升级后不会自动删除。

## 发布新版本

```bash
git switch main
git merge --ff-only your-feature-branch
go test ./...
go vet ./web/service ./web/controller ./web/job
(cd frontend && npm ci && npm run lint && npm run build)
git tag -a custom-v3.0.2-r2 -m "custom-v3.0.2-r2"
git push custom main custom-v3.0.2-r2
```

GitHub Actions 完成并生成 Release 后，再升级 VPS。不要把尚未产生 Release 的标签用于生产服务器。
