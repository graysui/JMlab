package server

import (
	"strconv"
	"time"

	"javdbjav/internal/cache"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// newClockedCache 创建使用可控时钟的缓存，用来验证 TTL 而不必真实等待。
func newClockedCache(now *time.Time) *cache.TTL[siteResult] {
	c := cache.New[siteResult](2048)
	c.SetClock(func() time.Time { return *now })
	return c
}
