package main

// 2.1.5 전쟁 알림: 창을 닫아도 런처가 알림 칸에 남아, 탈취 10분 전 · 탈취 시작 · 월드 보스 · 광맥을 윈도우 알림으로 알려 줌.
// 게임을 하고 있으면 안 띄움 (이미 게임 안에서 보니까). 설정의 「전쟁 알림」 으로 끄면 창을 닫을 때 예전처럼 런처도 끝남.

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

func trayEnabled() bool {
	if !traySupported() {
		return false
	}
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg.Tray == nil || *cfg.Tray
}

// 설정 화면용: on (알림 칸 + 알림) · quiet (알림 칸만) · off (창을 닫으면 끝남)
func alertMode() string {
	if !trayEnabled() {
		return "off"
	}
	if alertsMuted() {
		return "quiet"
	}
	return "on"
}

func alertsMuted() bool {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg.NoAlerts
}

func showLauncherWindow() { openWindow(fmt.Sprintf("http://localhost:%d/", uiPort)) }

var alertOnce sync.Once

func startAlerts() {
	if !trayEnabled() {
		return
	}
	alertOnce.Do(func() {
		startTray()
		go alertLoop()
	})
}

// 창을 닫았을 때 알림 칸에 남는지 (처음 한 번은 알려 줌)
func stayInTray() bool {
	if !trayEnabled() {
		return false
	}
	startAlerts()
	cfgMu.Lock()
	first := !cfg.TrayHinted
	cfg.TrayHinted = true
	cfgMu.Unlock()
	if first {
		saveConfig()
		trayNotify("CGMS Launcher", "런처가 알림 칸(시계 옆)에 남아서 전쟁 시간을 알려 줘요. 끄려면 아이콘을 오른쪽 클릭하세요.", "open")
	}
	return true
}

type alertInfo struct {
	War *struct {
		Active bool  `json:"active"`
		Until  int64 `json:"until"`
	} `json:"war"`
	Events []struct {
		T    int64  `json:"t"`
		Kind string `json:"kind"`
		Text string `json:"text"`
	} `json:"events"`
	Offline bool `json:"offline"`
}

func alertLoop() {
	since := time.Now().UnixMilli()
	told := map[string]bool{}
	wasActive := false
	first := true
	for {
		time.Sleep(30 * time.Second)
		b, err := serverInfo()
		if err != nil {
			continue
		}
		var in alertInfo
		if json.Unmarshal(b, &in) != nil || in.Offline {
			continue
		}
		quiet := alertsMuted() || gameRunning()
		if w := in.War; w != nil {
			if !w.Active && w.Until > 0 && w.Until <= 10*60+30 {
				key := "war-" + time.Now().Add(time.Duration(w.Until)*time.Second).Truncate(5*time.Minute).Format("0102-1504")
				if !told[key] {
					told[key] = true
					if !quiet {
						trayNotify("⚔ 곧 성 탈취 시간!", fmt.Sprintf("%d분 뒤 시작해요. 눌러서 바로 출정하세요.", (w.Until+59)/60), "play")
					}
				}
			}
			if w.Active && !wasActive && !first && !quiet {
				trayNotify("⚔ 성 탈취 시간이 시작됐어요", "지금 성을 칠 수 있어요. 눌러서 출정하세요.", "play")
			}
			wasActive = w.Active
		}
		for _, e := range in.Events {
			if e.T <= since || (e.Kind != "boss" && e.Kind != "vein") {
				continue
			}
			since = max(since, e.T)
			if quiet {
				continue
			}
			title := "👹 월드 보스"
			if e.Kind == "vein" {
				title = "⛏ 광맥"
			}
			trayNotify(title, e.Text, "play")
		}
		first = false
	}
}
