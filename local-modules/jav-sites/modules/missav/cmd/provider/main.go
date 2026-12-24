// Command provider 是 jav-missav 模块的前台运行入口。
package main

import (
	"javsites/modules/missav/internal/service"
	"javsites/pkg/jmlab"
)

func main() {
	jmlab.RunFromEnv(service.Factory)
}
