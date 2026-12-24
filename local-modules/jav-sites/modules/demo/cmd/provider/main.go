// Command provider 是 demo-catalog 学习模块的运行入口。
package main

import (
	"javsites/modules/demo/internal/service"
	"javsites/pkg/jmlab"
)

func main() {
	jmlab.RunFromEnv(service.Factory)
}
