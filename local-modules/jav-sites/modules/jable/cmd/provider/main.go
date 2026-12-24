// Command provider 是 jav-jable 模块的前台运行入口。
package main

import (
	"javsites/modules/jable/internal/service"
	"javsites/pkg/jmlab"
)

func main() {
	jmlab.RunFromEnv(service.Factory)
}
