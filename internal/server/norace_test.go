//go:build !race

package server

// raceEnabled 表示当前测试二进制启用了数据竞争检测；此时耗时断言不再代表真实性能。
const raceEnabled = false
