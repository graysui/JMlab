// Package jdsign 生成 JavDB App API 的 jdsignature 请求头。
//
// 算法与默认常量取自 javdb-cli v0.8.3（MIT），对应 App 1.9.28：
//
//	jdsignature = "{ts}.{clientID}.{md5(ts + salt)}"
//
// 常量可能随 App 版本轮换，因此由配置覆盖，不写死在调用方。
package jdsign

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
)

// 默认常量，仅作为配置缺省值。
const (
	DefaultClientID = "lpw6vgqzsp"
	DefaultSalt     = "71cf27bb3c0bcdf207b64abecddc970098c7421ee7203b9cdae54478478a199e7d5a6e1a57691123c1a931c057842fb73ba3b3c83bcd69c17ccf174081e3d8aa"
)

// Signer 持有一组签名常量，零值不可用。
type Signer struct {
	clientID string
	salt     string
}

// New 用给定常量创建 Signer；空值回落到默认常量。
func New(clientID, salt string) Signer {
	if clientID == "" {
		clientID = DefaultClientID
	}
	if salt == "" {
		salt = DefaultSalt
	}
	return Signer{clientID: clientID, salt: salt}
}

// Sign 返回给定 Unix 秒对应的签名头值。
func (s Signer) Sign(ts int64) string {
	sum := md5.Sum([]byte(strconv.FormatInt(ts, 10) + s.salt))
	return strconv.FormatInt(ts, 10) + "." + s.clientID + "." + hex.EncodeToString(sum[:])
}
