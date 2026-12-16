//go:build !windows

package main

import (
	"os"
	"strconv"
	"strings"
)

// 2.1.5 이 컴퓨터의 램 (MB, 모르면 0). 리눅스는 /proc/meminfo, 맥은 모름(0)
func totalRAMMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.Atoi(f[1])
			return kb / 1024
		}
	}
	return 0
}
