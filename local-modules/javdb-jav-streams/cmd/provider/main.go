// Command provider 是 javdb-jav-streams 模块的入口。
//
// 宿主以前台进程运行它，并通过环境变量传入监听地址、连接令牌和数据目录。
// 业务配置不走环境变量，而是在每个请求的 X-JMlab-Module-Config 头里。
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"javdbjav/internal/server"
)

func main() {
	addr := os.Getenv("JMLAB_MODULE_LISTEN_ADDR")
	token := os.Getenv("JMLAB_MODULE_TOKEN")
	if addr == "" || token == "" {
		log.Fatal("缺少 JMLAB_MODULE_LISTEN_ADDR 或 JMLAB_MODULE_TOKEN，该程序应由 JMlab 宿主启动")
	}
	// 宿主分配的是 127.0.0.1:端口；拒绝绑定到其他网卡，避免把模块暴露出去。
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		log.Fatalf("监听地址无效：%v", err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		log.Fatalf("监听地址必须是回环地址，收到 %q", host)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           server.NewWithDataDir(token, os.Getenv("JMLAB_MODULE_DATA_DIR")).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("服务异常退出：%v", err)
	}
}
