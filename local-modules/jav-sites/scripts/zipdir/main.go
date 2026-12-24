// Command zipdir 把指定文件打包为跨平台一致的 ZIP（正斜杠路径、bin/* 带 0755 执行位、固定时间戳）。
package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "用法：zipdir <输出.zip> <文件...>")
		os.Exit(2)
	}
	out, files := os.Args[1], os.Args[2:]
	f, err := os.Create(out)
	if err != nil {
		fatal(err)
	}
	defer f.Close()

	w := zip.NewWriter(f)
	fixed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for _, name := range files {
		src, err := os.Open(name)
		if err != nil {
			fatal(err)
		}
		info, err := src.Stat()
		if err != nil || !info.Mode().IsRegular() {
			src.Close()
			fatal(fmt.Errorf("%s 不是普通文件", name))
		}
		entry := filepath.ToSlash(name)
		if strings.HasPrefix(entry, "/") || strings.Contains(entry, "..") || strings.Contains(entry, `\`) {
			src.Close()
			fatal(fmt.Errorf("不安全的路径 %q", entry))
		}
		lower := strings.ToLower(entry)
		if seen[lower] {
			src.Close()
			fatal(fmt.Errorf("大小写重复路径 %q", entry))
		}
		seen[lower] = true

		header := &zip.FileHeader{Name: entry, Method: zip.Deflate, Modified: fixed}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(entry, "bin/") {
			mode = 0o755
		}
		header.SetMode(mode)
		dst, err := w.CreateHeader(header)
		if err != nil {
			src.Close()
			fatal(err)
		}
		if _, err := io.Copy(dst, src); err != nil {
			src.Close()
			fatal(err)
		}
		src.Close()
	}
	if err := w.Close(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "打包失败：", err)
	os.Exit(1)
}
