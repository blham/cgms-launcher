package main

// 2.1.3 게임 성능 세 단계 (똥컴 · 일반 · 최상급): 누르면 메모리 · 무거운 모드 · 셰이더 · 게임 그래픽 설정을 한 번에 맞춤.
// 그래픽 설정(options.txt)은 다음에 게임을 켤 때 한 번만 써 넣고, 그 뒤 게임 안에서 바꾼 건 그대로 둠.

import (
	"os"
	"path/filepath"
	"strings"
)

type perfLevel struct {
	MemoryMB int
	Mods     map[string]bool   // 편의성 모드 · 셰이더 켬/끔 (모드 id)
	Options  map[string]string // options.txt 줄
	Shaders  bool
}

var perfLevels = map[string]perfLevel{
	"low": {3072,
		map[string]bool{"iris": false, "complementary-reimagined": false, "lambdynlights": false, "skinlayers3d": false, "continuity": false},
		map[string]string{"graphicsPreset": `"fast"`, "renderDistance": "6", "simulationDistance": "5", "renderClouds": `"false"`,
			"particles": "2", "entityDistanceScaling": "0.75", "biomeBlendRadius": "0", "mipmapLevels": "2", "cutoutLeaves": "false",
			"weatherRadius": "5", "improvedTransparency": "false", "ao": "false"}, false},
	"mid": {4096,
		map[string]bool{"iris": false, "complementary-reimagined": false, "lambdynlights": true, "skinlayers3d": true, "continuity": true},
		map[string]string{"graphicsPreset": `"fancy"`, "renderDistance": "10", "simulationDistance": "8", "renderClouds": `"fast"`,
			"particles": "1", "entityDistanceScaling": "1.0", "biomeBlendRadius": "2", "mipmapLevels": "4", "cutoutLeaves": "true",
			"weatherRadius": "10", "improvedTransparency": "false", "ao": "true"}, false},
	"high": {6144,
		map[string]bool{"iris": true, "complementary-reimagined": true, "lambdynlights": true, "skinlayers3d": true, "continuity": true},
		map[string]string{"graphicsPreset": `"fancy"`, "renderDistance": "16", "simulationDistance": "12", "renderClouds": `"true"`,
			"particles": "0", "entityDistanceScaling": "1.25", "biomeBlendRadius": "3", "mipmapLevels": "4", "cutoutLeaves": "true",
			"weatherRadius": "10", "improvedTransparency": "false", "ao": "true"}, true},
}

// 버튼을 눌렀을 때: 메모리 · 모드는 바로, 그래픽은 다음에 켤 때
func setPerf(level string) bool {
	l, ok := perfLevels[level]
	if !ok {
		return false
	}
	cfgMu.Lock()
	cfg.Perf, cfg.PerfPending, cfg.MemoryMB, cfg.PerfAuto = level, true, l.MemoryMB, false
	if cfg.Mods == nil {
		cfg.Mods = map[string]bool{}
	}
	for id, on := range l.Mods {
		cfg.Mods[id] = on
	}
	cfgMu.Unlock()
	saveConfig()
	logger.Printf("게임 성능: %s", level)
	return true
}

// 게임을 켜기 직전: 고른 단계의 그래픽 설정을 options.txt 에 한 번 써 넣음
func applyPerfOptions(gd string) {
	c := getCfg()
	l, ok := perfLevels[c.Perf]
	if !ok || !c.PerfPending {
		return
	}
	p := filepath.Join(gd, "options.txt")
	var lines []string
	if b, err := os.ReadFile(p); err == nil {
		lines = strings.Split(strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), "\n")
	}
	done := map[string]bool{}
	for i, s := range lines {
		k, _, found := strings.Cut(s, ":")
		if v, ok := l.Options[k]; found && ok {
			lines[i] = k + ":" + v
			done[k] = true
		}
	}
	for k, v := range l.Options {
		if !done[k] {
			lines = append(lines, k+":"+v)
		}
	}
	if os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644) != nil {
		return
	}
	if !l.Shaders {
		irisSet(map[string]string{"enableShaders": "false"})
	} else if irisGet("shaderPack") != "" {
		irisSet(map[string]string{"enableShaders": "true"})
	}
	cfgMu.Lock()
	cfg.PerfPending = false
	cfgMu.Unlock()
	saveConfig()
	logger.Printf("게임 성능 %s 그래픽 설정을 넣었어요", c.Perf)
}

// 2.1.5 처음 켤 때 성능 단계를 아직 안 골랐으면 램을 보고 골라 둠 (8GB 이하 똥컴, 그 위는 일반. 최상급(셰이더)은 사람이 고를 때만)
func autoPerf() {
	cfgMu.Lock()
	set := cfg.Perf != ""
	cfgMu.Unlock()
	if set {
		return
	}
	ram := totalRAMMB()
	if ram <= 0 {
		return
	}
	level := "mid"
	if ram <= 8*1024+512 {
		level = "low"
	}
	if setPerf(level) {
		cfgMu.Lock()
		cfg.PerfAuto = true
		cfgMu.Unlock()
		saveConfig()
		logger.Printf("게임 성능을 램 %dMB 에 맞춰 %s 로 골라 둠", ram, level)
	}
}
