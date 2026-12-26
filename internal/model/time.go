package model

import "time"

// nowStamp 生成与旧 Rust 客户端一致的 UTC RFC3339 时间戳（秒精度，带 Z）。
func nowStamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}
