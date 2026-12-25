// Command provider 是 olevod 欧乐影院模块的运行入口。
package main

import (
	"javsites/modules/olevod/internal/service"
	"javsites/pkg/jmlab"
)

func main() {
	jmlab.RunFromEnv(service.Factory)
}
