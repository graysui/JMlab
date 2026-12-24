#!/usr/bin/env bash
# 构建指定模块的 linux/amd64 本地 ZIP 模块包并生成 SHA256（保留 dist 下其他平台交付物）。
# 用法：bash scripts/build.sh missav
set -euo pipefail

module="${1:-missav}"
cd "$(dirname "$0")/.."
mod_dir="modules/${module}"
manifest="${mod_dir}/manifest.json"
if [[ ! -f "$manifest" ]]; then
  echo "未找到模块清单：$manifest" >&2
  exit 1
fi

id=$(grep -m1 '"id"' "$manifest" | sed -E 's/.*"id": *"([^"]+)".*/\1/')
version=$(grep -m1 '"version"' "$manifest" | sed -E 's/.*"version": *"([^"]+)".*/\1/')
out="dist"
stage="${out}/stage-${id}-linux-amd64"

rm -rf "$stage"
mkdir -p "$stage/bin"

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags="-s -w" -o "$stage/bin/provider" "./${mod_dir}/cmd/provider"
cp "$manifest" "$stage/manifest.json"

zip_name="${id}-${version}-linux-amd64.zip"
(cd "$stage" && go run -buildvcs=false ../../scripts/zipdir "../$zip_name" manifest.json bin/provider)
rm -rf "$stage"

(cd "$out" && sha256sum "$zip_name" > "${zip_name}.sha256")
cat "${out}/${zip_name}.sha256"
