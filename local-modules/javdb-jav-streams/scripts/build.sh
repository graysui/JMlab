#!/usr/bin/env bash
# 构建 linux/amd64 的本地 ZIP 模块包并生成 SHA256。
# 用法：在模块根目录运行 bash scripts/build.sh（需要 go 在 PATH 中）。
set -euo pipefail

cd "$(dirname "$0")/.."
version=$(grep -m1 '"version"' manifest.json | sed -E 's/.*"version": *"([^"]+)".*/\1/')
out="dist"
stage="$out/stage"

rm -rf "$out"
mkdir -p "$stage/bin"

# 静态二进制：不依赖 libc，Alpine 与 glibc 容器都能运行。
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$stage/bin/provider" ./cmd/provider

# 发行包里的清单必须无 transport.url、无 runtime.release、无 entrypoint，且不含任何秘密。
cp manifest.json "$stage/manifest.json"

zip_name="javdb-jav-streams-${version}-linux-amd64.zip"
(cd "$stage" && go run ../../scripts/zipdir "../$zip_name" manifest.json bin/provider)

(cd "$out" && sha256sum "$zip_name" > "$zip_name.sha256")
rm -rf "$stage"

echo "已生成："
ls -l "$out"
cat "$out/$zip_name.sha256"
