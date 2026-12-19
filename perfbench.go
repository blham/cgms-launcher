package main

// 2.1.5 「게임 성능」 을 램만 보지 않고 작은 시험을 돌려 고름 (사용자 "램만 보고 판단하지 말고 시뮬레이션").
// 그래픽: 런처 화면(WebGL2)에서 상자 수만 개를 두 단계로 그려 초당 화면 수를 잼 → 런처로 보냄.
// 처리 장치: 여기서 0.4초 동안 계산을 돌려 1ms 에 몇 번 하는지 잼 (마인크래프트는 한 코어 속도가 중요).
// 셋(그래픽 · 처리 장치 · 램) 중 가장 낮은 단계로.

import (
	"fmt"
	"math"
	"strings"
	"time"
)

func cpuBench() float64 {
	best := 0.0
	for r := 0; r < 2; r++ { // 두 번 재서 빠른 쪽 (처음엔 코어가 덜 깨어 있음)
		end := time.Now().Add(400 * time.Millisecond)
		n, acc := 0, 0.0
		x := uint64(88172645463325252)
		for time.Now().Before(end) {
			for i := 0; i < 2000; i++ {
				x ^= x << 13
				x ^= x >> 7
				x ^= x << 17
				f := float64(x&0xffff) / 65536
				acc += math.Sin(f*6.28)*math.Cos(f*3.1) + math.Sqrt(f+1)
			}
			n += 2000
		}
		_ = acc
		best = math.Max(best, float64(n)/400)
	}
	return best
}

type benchIn struct {
	Fps1     float64 `json:"fps1"` // 상자 6만 개
	Fps2     float64 `json:"fps2"` // 상자 30만 개
	Renderer string  `json:"renderer"`
}

var tierName = map[string]string{"vlow": "똥똥컴", "low": "똥컴", "mid": "일반", "high": "최상급"}
var tierRank = map[string]int{"vlow": -1, "low": 0, "mid": 1, "high": 2}

func lowest(a, b string) string {
	if tierRank[b] < tierRank[a] {
		return b
	}
	return a
}

// 단계와 까닭 (사람이 읽는 한 줄)
func decideTier(g benchIn, ramMB int, cpu float64) (string, string) {
	gpu := "mid"
	r := strings.ToLower(g.Renderer)
	switch {
	case strings.Contains(r, "swiftshader") || strings.Contains(r, "basic render") || strings.Contains(r, "llvmpipe") || strings.Contains(r, "software"):
		gpu = "low"
	case g.Fps1 > 0 && g.Fps1 < 15: // 2.1.8 아주 느림
		gpu = "vlow"
	case g.Fps1 < 40:
		gpu = "low"
	case g.Fps2 >= 50:
		gpu = "high"
	}
	cpuT := "mid"
	if cpu > 0 && cpu < 20000 {
		cpuT = "low"
	} else if cpu >= 45000 {
		cpuT = "high"
	}
	ramT := "mid"
	if ramMB > 0 && ramMB <= 8*1024+512 {
		ramT = "low"
	} else if ramMB >= 15*1024 {
		ramT = "high"
	} else if ramMB == 0 {
		ramT = "mid"
	}
	t := lowest(lowest(gpu, cpuT), ramT)
	why := fmt.Sprintf("그래픽 %s (상자 시험 %.0f · %.0f 화면/초) · 처리 장치 %s · 램 %s",
		tierName[gpu], g.Fps1, g.Fps2, tierName[cpuT], ramText(ramMB, ramT))
	return t, why
}

func ramText(mb int, t string) string {
	if mb <= 0 {
		return "모름"
	}
	return fmt.Sprintf("%dGB(%s)", (mb+512)/1024, tierName[t])
}

// /api/perf/bench
func runBench(g benchIn) (string, string) {
	cpu := cpuBench()
	ram := totalRAMMB()
	level, why := decideTier(g, ram, cpu)
	logger.Printf("성능 시험: %s → %s (cpu %.0f, gpu %q)", why, level, cpu, g.Renderer)
	if setPerf(level) {
		cfgMu.Lock()
		cfg.PerfAuto, cfg.PerfWhy = true, why
		cfgMu.Unlock()
		saveConfig()
	}
	return level, why
}
