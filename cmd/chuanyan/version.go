package main

// version 由 CI 注入：-ldflags "-X main.version=v1.2.3"；本地 go build 时为 "dev"。
//
// 必须被真正引用（见 main 的 version 子命令与启动日志），否则链接器会把它当
// 未使用符号优化掉，-X 静默失效、--version 永远打印 dev。
var version = "dev"
