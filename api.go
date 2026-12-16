package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type ServerInfo struct {
	Online  bool     `json:"online"`
	Players int      `json:"players"`
	Max     int      `json:"max"`
	Motd    string   `json:"motd"`
	Names   []string `json:"names"`
	Version string   `json:"version"`
	Ping    int64    `json:"ping"`
}

var (
	srvInfo   ServerInfo
	srvInfoMu sync.Mutex
)

// 1.5.2 창이 둘 이상 붙어 있으면 (업데이트 뒤 새 창이 하나 더 뜬 경우 등) 가장 나중에 연 창만 남기고 나머지는 스스로 닫게 함
var (
	winSeen   = map[string][2]time.Time{} // 창 id → {처음 본 때, 마지막으로 본 때}
	winSeenMu sync.Mutex
)

func noteWindow(id string) string {
	if len(id) < 8 || len(id) > 40 {
		return ""
	}
	winSeenMu.Lock()
	defer winSeenMu.Unlock()
	now := time.Now()
	v, ok := winSeen[id]
	if !ok {
		v[0] = now
	}
	v[1] = now
	winSeen[id] = v
	best, bestAt := "", time.Time{}
	for k, t := range winSeen {
		if now.Sub(t[1]) > 90*time.Second { // 오래 소식 없는 창은 잊음 (내려 둔 창은 1분에 한 번쯤 물어봄)
			delete(winSeen, k)
			continue
		}
		if t[0].After(bestAt) {
			best, bestAt = k, t[0]
		}
	}
	return best
}

func registerAPI(mux *http.ServeMux) {
	guard := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.Header.Get("X-KW-Token") != apiToken {
				http.Error(w, "forbidden", 403)
				return
			}
			h(w, r)
		}
	}
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		pollMu.Lock()
		lastPoll = time.Now()
		pollMu.Unlock()
		primary := noteWindow(r.URL.Query().Get("w"))
		srvInfoMu.Lock()
		si := srvInfo
		srvInfoMu.Unlock()
		c := getCfg()
		m := cachedManifest()
		newer := ""
		if m != nil && m.Launcher != "" && verLess(LauncherVersion, m.Launcher) {
			newer = m.Launcher
		}
		// 1.1.2 화면에 서버 IP 가 안 보이게 (설정·오류 글에서 가림)
		st := getStatus()
		st.Text, st.Error, st.LogTail = hideHost(st.Text), hideHost(st.Error), hideHost(st.LogTail)
		c.Host = ""
		a := currentAccount()
		var acc any
		if a != nil {
			acc = map[string]string{"name": a.Name, "uuid": a.UUID}
		}
		writeJSON(w, map[string]any{
			"status": st, "server": si, "mcDir": mcDir(),
			"direct": directMode(), "account": acc, "authError": hideHost(authError),
			"config": c, "alerts": alertMode(), "traySupported": traySupported(), "address": "", "version": LauncherVersion, "newerLauncher": newer,
			"update":  pendingVersion(), // 1.8.8 받을 수 있는 새 런처 (화면에 업데이트 버튼)
			"running": gameRunning(), "primary": primary, "termsVersion": TermsVersion,
			// 1.7.5 약관 동의는 설치할 때 한 번: 윈도우는 설치 창에서, 설치 창이 없는 맥·리눅스만 처음 켤 때 한 번 물음
			// 1.9.3 스토어판도 설치 창이 없으므로 처음 켤 때 한 번 물음
			"askTerms": (runtime.GOOS != "windows" || packaged()) && c.Terms == "",
			"store":    packaged(), // 1.9.3 스토어판: 새 런처는 스토어에서 받음
		})
	})
	mux.HandleFunc("/api/login", guard(func(w http.ResponseWriter, r *http.Request) {
		u, err := beginLogin()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		authError = ""
		// 1.5.9 런처 창 안에서 바로 마이크로소프트 로그인 (끝나면 /auth 가 런처 화면으로 되돌림). 주소는 늘 login.microsoftonline.com
		if r.URL.Query().Get("browser") == "1" {
			openBrowser(u) // 원하면 기본 브라우저에서
			writeJSON(w, map[string]any{"opened": true})
			return
		}
		writeJSON(w, map[string]any{"url": u})
	}))
	mux.HandleFunc("/api/logout", guard(func(w http.ResponseWriter, r *http.Request) {
		logout()
		writeJSON(w, map[string]bool{"ok": true})
	}))
	// 1.4.8 디스코드 연결: 표를 만들고(없으면) 브라우저로 서버의 디스코드 승인 페이지를 엶
	mux.HandleFunc("/api/discord", guard(func(w http.ResponseWriter, r *http.Request) {
		cfgMu.Lock()
		if cfg.DiscordS == "" {
			cfg.DiscordS = randString(24)
		}
		s := cfg.DiscordS
		cfgMu.Unlock()
		saveConfig()
		writeRealName()
		if currentAccount() != nil { // 2.0.1 런처로 로그인했으면 게임에 들어가지 않아도 계정 확인 (실패하면 예전처럼 게임 접속 때 묶임)
			if err := claimDiscordByLogin(s); err != nil {
				fmt.Println("디스코드 연결: 로그인으로 계정 확인 못 함 —", scrubLog(err.Error()))
			}
		}
		openBrowser(filesBase() + "/discord/link?s=" + s)
		discordNeedReset()
		writeJSON(w, map[string]bool{"opened": true})
	}))
	mux.HandleFunc("/api/skin", handleSkin) // 2.0.3 내 모습 (스킨)
	mux.HandleFunc("/api/acc", handleAcc)   // 2.0.3 장신구
	mux.HandleFunc("/api/discord/status", func(w http.ResponseWriter, r *http.Request) {
		s := getCfg().DiscordS
		var out map[string]any
		if err := getJSON(filesBase()+"/discord/status?s="+s, &out); err != nil {
			writeJSON(w, map[string]string{"state": "error"})
			return
		}
		if out["state"] == "linked" { // 1.4.9 연결이 끝난 표는 버리고 새로 (다시 쓰이지 않게)
			cfgMu.Lock()
			if cfg.DiscordS == s {
				cfg.DiscordS = randString(24)
			}
			if n, ok := out["name"].(string); ok && n != "" {
				cfg.DiscordN = n
			}
			cfgMu.Unlock()
			discordNeedReset()
			saveConfig()
			writeRealName()
		}
		// 2.1.4 서버를 새로 열면 예전 연결은 사라짐: 서버에 "이 계정이 여기서 인증이 필요한가" 물어보고, 필요하면 기억한 이름을 지움
		if need, ok := discordNeed(); ok && out["state"] != "linked" {
			if need {
				cfgMu.Lock()
				cfg.DiscordN = ""
				cfgMu.Unlock()
				saveConfig()
				out["need"] = true
			} else {
				out["verified"] = true
			}
		}
		if n := getCfg().DiscordN; n != "" { // 1.8.7 예전에 연결한 이름
			out["linkedName"] = n
		}
		writeJSON(w, out)
	})
	mux.HandleFunc("/api/terms", guard(func(w http.ResponseWriter, r *http.Request) { // 1.7.4 이용약관·개인정보 동의
		acceptTerms()
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/update", guard(func(w http.ResponseWriter, r *http.Request) { // 1.8.8 업데이트 버튼
		if pendingVersion() == "" {
			go checkUpdate()
			writeJSON(w, map[string]string{"error": "받을 새 런처가 없어요"})
			return
		}
		errc := make(chan error, 1)
		go func() { errc <- applyUpdate() }()
		select {
		case err := <-errc:
			if err != nil {
				writeJSON(w, map[string]string{"error": err.Error()})
				return
			}
		case <-time.After(1500 * time.Millisecond): // 받는 중 (끝나면 런처가 다시 켜짐)
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/prefetch", guard(func(w http.ResponseWriter, r *http.Request) { // 2.0.7 미리 받기
		if _, err := fetchManifest(); err == nil {
			go prefetch()
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/repair", guard(func(w http.ResponseWriter, r *http.Request) { // 2.1.5 게임 파일 고치기
		if _, err := fetchManifest(); err != nil {
			writeJSON(w, map[string]string{"error": "서버 목록을 못 받았어요: " + err.Error()})
			return
		}
		if e := repairFiles(); e != "" {
			writeJSON(w, map[string]string{"error": e})
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/crash/fix", guard(func(w http.ResponseWriter, r *http.Request) { // 2.1.5 튕김 고치기 버튼
		var in struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in)
		msg, err := applyCrashFix(in.Action)
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, map[string]string{"ok": msg})
	}))
	mux.HandleFunc("/api/crash/send", guard(func(w http.ResponseWriter, r *http.Request) { // 2.1.5 서버장에게 보내기
		if err := sendCrash(); err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, map[string]string{"ok": "서버장에게 보냈어요. 고마워요!"})
	}))
	mux.HandleFunc("/api/perf/bench", guard(func(w http.ResponseWriter, r *http.Request) { // 2.1.5 성능 시험 결과로 단계 고르기
		var in benchIn
		_ = json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&in)
		if len(in.Renderer) > 200 {
			in.Renderer = in.Renderer[:200]
		}
		level, why := runBench(in)
		writeJSON(w, map[string]string{"level": level, "why": why})
	}))
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) { // 2.1.5 홈 「내 전적」 (서버 /launcher/me.json)
		a := currentAccount()
		if a == nil || a.UUID == "" {
			writeJSON(w, map[string]string{"error": "로그인 전"})
			return
		}
		b, err := myCard(a.UUID)
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/shots", func(w http.ResponseWriter, r *http.Request) { // 2.1.5 스크린샷 모아 보기 (최근 120장)
		writeJSON(w, listShots(120))
	})
	mux.HandleFunc("/api/shot", func(w http.ResponseWriter, r *http.Request) {
		n := r.URL.Query().Get("n")
		if !shotName.MatchString(n) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=86400")
		http.ServeFile(w, r, filepath.Join(gameDir(), "screenshots", n))
	})
	mux.HandleFunc("/api/play", guard(func(w http.ResponseWriter, r *http.Request) {
		go play()
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/perf", guard(func(w http.ResponseWriter, r *http.Request) { // 2.1.3 게임 성능 세 단계
		var in struct {
			Level string `json:"level"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in)
		writeJSON(w, map[string]bool{"ok": setPerf(in.Level)})
	}))
	mux.HandleFunc("/api/config", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			MemoryMB *int    `json:"memoryMB"`
			Host     *string `json:"host"`
			AutoJoin *bool   `json:"autoJoin"`
			RealName *string `json:"realName"`
			Alerts   *string `json:"alerts"` // 2.1.5 전쟁 알림: on | quiet | off
			Presence *bool   `json:"presence"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
		cfgMu.Lock()
		if in.MemoryMB != nil && *in.MemoryMB >= 1024 && *in.MemoryMB <= 32768 {
			cfg.MemoryMB = *in.MemoryMB
		}
		if in.Host != nil {
			h := strings.TrimSpace(*in.Host)
			if regexp.MustCompile(`^[A-Za-z0-9.\-]+$`).MatchString(h) {
				cfg.Host = h
				manifestMu.Lock()
				manifest = nil
				manifestMu.Unlock()
				_ = os.Remove(dirs("manifest.json"))
			}
		}
		if in.AutoJoin != nil {
			cfg.AutoJoin = *in.AutoJoin
		}
		if in.Presence != nil {
			cfg.NoPresence = !*in.Presence
		}
		if in.Alerts != nil {
			on := *in.Alerts != "off"
			cfg.Tray, cfg.NoAlerts = &on, *in.Alerts == "quiet"
		}
		if in.RealName != nil {
			n := strings.TrimSpace(*in.RealName)
			if n == "" { // 2.0.2 이름은 이제 안 받음 (빈 값이면 그냥 넘어감)
			} else if !realNameRe.MatchString(n) {
				cfgMu.Unlock()
				writeJSON(w, map[string]string{"error": "이름은 한글 2~10글자로 적어 주세요 (띄어쓰기·영문·숫자·기호 없이)."})
				return
			}
			if badName(n) {
				cfgMu.Unlock()
				writeJSON(w, map[string]string{"error": "욕설이나 나쁜 말이 들어간 이름은 쓸 수 없어요. 본명을 적어 주세요."})
				return
			}
			cfg.RealName = n
		}
		cfgMu.Unlock()
		saveConfig()
		go pingServer()
		writeJSON(w, map[string]bool{"ok": true})
	}))
	// 편의성 모드 목록 (서버에서 새로 받아 봄, 못 받으면 마지막 것)
	mux.HandleFunc("/api/mods", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-KW-Token") != apiToken { // 1.2.7 읽기(서버에서 새로 받음)도 토큰 있어야
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method == "POST" {
			var in struct {
				ID string `json:"id"`
				On bool   `json:"on"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
			if in.ID != "" && len(in.ID) < 128 {
				cfgMu.Lock()
				if cfg.Mods == nil {
					cfg.Mods = map[string]bool{}
				}
				cfg.Mods[in.ID] = in.On
				cfgMu.Unlock()
				saveConfig()
			}
		}
		m := cachedManifest()
		if r.Method == "GET" {
			if f, err := fetchManifest(); err == nil {
				m = f
			}
		}
		type row struct {
			OptMod
			Enabled  bool     `json:"enabled"`
			Active   bool     `json:"active"`
			NeededBy []string `json:"neededBy"`
		}
		out := []row{}
		var req []string
		if m != nil {
			act, nb := optActive(m)
			for _, o := range m.Optional {
				out = append(out, row{o, optEnabled(o), act[o.ID], nb[o.ID]})
			}
			for _, f := range m.Mods {
				req = append(req, f.File)
			}
		}
		// 직접 넣은 모드 = mods 폴더에서 런처가 넣지 않은 .jar
		managed := map[string]bool{}
		var ml []string
		if b, err := os.ReadFile(dirs("managed-mods.json")); err == nil {
			_ = json.Unmarshal(b, &ml)
		}
		for _, f := range ml {
			managed[f] = true
		}
		manual := []string{}
		if es, err := os.ReadDir(filepath.Join(gameDir(), "mods")); err == nil {
			for _, e := range es {
				n := e.Name()
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(n), ".jar") && !managed[n] {
					if m != nil {
						id := strings.ToLower(jarModID(filepath.Join(gameDir(), "mods", n)))
						for _, b := range m.BlockedMods {
							if strings.ToLower(b) == id {
								n += " (막힌 모드: 게임 켤 때 빠져요)"
							}
						}
					}
					manual = append(manual, n)
				}
			}
		}
		mc, fl := "26.3", ""
		if m != nil {
			if m.Minecraft != "" {
				mc = m.Minecraft
			}
			fl = m.FabricLoader
		}
		writeJSON(w, map[string]any{"optional": out, "required": req, "manual": manual, "minecraft": mc, "fabricLoader": fl, "running": gameRunning(), "modVer": currentModVer(m), "exported": getCfg().Exported})
	})
	// 제거할 때 켜져 있는 런처를 끝냄 (게임 중이면 그대로)
	mux.HandleFunc("/api/quit-uninstall", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("X-KW-Token") != apiToken || gameRunning() { // 1.2.6 토큰 있어야
			http.Error(w, "forbidden", 403)
			return
		}
		logger.Printf("창 닫힘 알림")
		writeJSON(w, map[string]bool{"ok": true})
		go func() { time.Sleep(200 * time.Millisecond); quitLauncher(0) }()
	})
	mux.HandleFunc("/api/show", guard(func(w http.ResponseWriter, r *http.Request) { // 1.2.7 토큰 있어야 (아무 사이트나 창을 띄우지 못하게)
		openWindow(fmt.Sprintf("http://localhost:%d/", uiPort))
		go checkUpdate() // 1.5.1 아이콘을 다시 눌렀을 때도 새 런처 확인
		writeJSON(w, map[string]bool{"ok": true})
	}))
	// 1.5.1 창을 닫으면 화면이 알려 줌 → 잠깐 기다려서 다시 안 붙으면(새로고침이 아니면) 런처도 끝냄 (게임·받기·로그인 중이면 그대로)
	mux.HandleFunc("/api/bye", func(w http.ResponseWriter, r *http.Request) {
		// 닫히는 화면은 머리글을 못 붙이는 sendBeacon 으로 보내서, 토큰을 본문으로도 받음
		b, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		if r.Method != "POST" || (r.Header.Get("X-KW-Token") != apiToken && strings.TrimSpace(string(b)) != apiToken) {
			http.Error(w, "forbidden", 403)
			return
		}
		logger.Printf("창 닫힘 알림")
		writeJSON(w, map[string]bool{"ok": true})
		go func() {
			time.Sleep(5 * time.Second)
			pollMu.Lock()
			gone := time.Since(lastPoll) > 4*time.Second
			pollMu.Unlock()
			if gone && justSpawned() {
				logger.Printf("창 닫힘 알림: 창을 막 새로 띄운 참이라 그대로 둠")
				return
			}
			if gone && !gameRunning() && !busy() && !loginPending() {
				if stayInTray() { // 2.1.5
					logger.Printf("창을 닫음: 알림 칸에 남음")
					return
				}
				logger.Printf("창을 닫아 끝냄")
				quitLauncher(0)
			}
			logger.Printf("창 닫힘 알림: 그대로 둠 (다시 열림 %v, 게임 %v, 받는 중 %v, 로그인 %v)", !gone, gameRunning(), busy(), loginPending())
		}()
	})
	// 1.0.2 서버 화면 정보 (접속자·코어·공지·디스코드), 고화질 지도
	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		b, err := serverInfo()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})
	// 1.7.6 게임 안내 (플러그인 /launcher/guide.json — 게임 속 /가이드 책 + 성마다 특산품)
	mux.HandleFunc("/api/guide", func(w http.ResponseWriter, r *http.Request) {
		b, err := serverGuide()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/map.png", func(w http.ResponseWriter, r *http.Request) {
		p, err := mapImage(r.URL.Query().Get("v"))
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		w.Header().Set("Cache-Control", "max-age=86400")
		http.ServeFile(w, r, p)
	})
	mux.HandleFunc("/api/bg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if p := serverBackground(); p != "" {
			http.ServeFile(w, r, p)
			return
		}
		b, _ := webFS.ReadFile("web/bg.jpg")
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(b)
	})
	mux.HandleFunc("/api/open", guard(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL string `json:"url"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in)
		if allowedLink(in.URL) {
			openBrowser(in.URL)
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/folder", guard(func(w http.ResponseWriter, r *http.Request) { // 2.0.0 런처 · 게임 · 스크린샷 폴더 열기 (정해진 세 곳만)
		var in struct {
			Which string `json:"which"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&in)
		var dir string
		switch in.Which {
		case "launcher":
			dir = dataDir
		case "game":
			dir = gameDir()
		case "screenshots":
			dir = filepath.Join(gameDir(), "screenshots")
		default:
			writeJSON(w, map[string]string{"error": "알 수 없는 폴더예요"})
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			writeJSON(w, map[string]string{"error": "폴더를 만들지 못했어요"})
			return
		}
		if err := openFolder(dir); err != nil {
			logger.Printf("폴더를 열지 못함: %v (%s)", err, dir)
			writeJSON(w, map[string]string{"error": "폴더를 열지 못했어요"})
			return
		}
		writeJSON(w, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("/api/log", guard(func(w http.ResponseWriter, r *http.Request) { // 1.9.5 문제 신고용 기록 (복사 · 저장)
		var q struct {
			Save bool `json:"save"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&q)
		if !q.Save {
			writeJSON(w, map[string]string{"text": collectLog()})
			return
		}
		out, err := saveLog()
		if err != nil {
			writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		logger.Printf("기록을 저장함: %s", out)
		writeJSON(w, map[string]string{"path": out})
	}))
	mux.HandleFunc("/api/quit", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]bool{"ok": true})
		// 1.6.0 새로 켠 런처가 이어받을 때도 이 길로 옴: 창은 새 런처가 정리하고 다시 띄우니 여기선 창을 건드리지 않음
		// (여기서 창을 끄면 새 런처가 막 띄운 창까지 같이 꺼질 수 있음)
		go func() { time.Sleep(300 * time.Millisecond); os.Exit(0) }()
	}))
}

func serverWatcher() {
	_, _ = fetchManifest()
	for {
		pingServer()
		time.Sleep(15 * time.Second)
	}
}

func pingServer() {
	si, err := slp(serverAddr())
	if err != nil {
		si = ServerInfo{}
	}
	srvInfoMu.Lock()
	srvInfo = si
	srvInfoMu.Unlock()
	// 1.6.1 런처를 켤 때 서버가 꺼져 있어 서명된 정보(로그인 앱 ID 등)를 못 받았으면, 서버가 켜지는 대로 다시 받음
	if err == nil {
		if m := cachedManifest(); m == nil || m.Launcher == "" {
			if _, e := fetchManifest(); e == nil {
				if m2 := cachedManifest(); m2 != nil && m2.Launcher != "" {
					logger.Printf("서버가 켜져 서버 정보를 다시 받음 (직접 실행 %v)", directMode())
				}
			}
		}
	}
}

// ---------------------------------------------------------------- 서버 목록 핑 (접속자 수·MOTD)
func writeVarInt(b []byte, v int) []byte {
	u := uint32(v)
	for {
		if u&^0x7F == 0 {
			return append(b, byte(u))
		}
		b = append(b, byte(u&0x7F|0x80))
		u >>= 7
	}
}

func readVarInt(r *bufio.Reader) (int, error) {
	var n uint32
	for i := 0; i < 5; i++ {
		c, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		n |= uint32(c&0x7F) << (7 * i)
		if c&0x80 == 0 {
			return int(int32(n)), nil
		}
	}
	return 0, errors.New("varint too long")
}

func slp(addr string) (ServerInfo, error) {
	host, port := addr, "25565"
	if h, p, err := net.SplitHostPort(addr); err == nil {
		host, port = h, p
	}
	t0 := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 4*time.Second)
	if err != nil {
		return ServerInfo{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var pkt []byte
	pkt = writeVarInt(pkt, 0)
	pkt = writeVarInt(pkt, -1)
	pkt = writeVarInt(pkt, len(host))
	pkt = append(pkt, host...)
	var pb [2]byte
	var pn int
	fmt.Sscanf(port, "%d", &pn)
	binary.BigEndian.PutUint16(pb[:], uint16(pn))
	pkt = append(pkt, pb[:]...)
	pkt = writeVarInt(pkt, 1)
	out := writeVarInt(nil, len(pkt))
	out = append(out, pkt...)
	out = append(out, 1, 0) // 상태 요청
	if _, err := conn.Write(out); err != nil {
		return ServerInfo{}, err
	}
	r := bufio.NewReader(conn)
	if _, err := readVarInt(r); err != nil {
		return ServerInfo{}, err
	}
	if _, err := readVarInt(r); err != nil {
		return ServerInfo{}, err
	}
	n, err := readVarInt(r)
	if err != nil || n <= 0 || n > 1<<21 {
		return ServerInfo{}, errors.New("bad status")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return ServerInfo{}, err
	}
	var st struct {
		Version struct {
			Name string `json:"name"`
		} `json:"version"`
		Players struct {
			Max    int `json:"max"`
			Online int `json:"online"`
			Sample []struct {
				Name string `json:"name"`
			} `json:"sample"`
		} `json:"players"`
		Description json.RawMessage `json:"description"`
	}
	if err := json.Unmarshal(buf, &st); err != nil {
		return ServerInfo{}, err
	}
	si := ServerInfo{Online: true, Players: st.Players.Online, Max: st.Players.Max, Version: st.Version.Name, Ping: time.Since(t0).Milliseconds()}
	for _, s := range st.Players.Sample {
		si.Names = append(si.Names, s.Name)
	}
	si.Motd = motdText(st.Description)
	return si, nil
}

// 채팅 컴포넌트 -> 글자 (색 코드 뺌)
func motdText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return stripCodes(s)
	}
	var c struct {
		Text  string            `json:"text"`
		Extra []json.RawMessage `json:"extra"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return ""
	}
	out := c.Text
	for _, e := range c.Extra {
		out += motdText(e)
	}
	return stripCodes(out)
}

func stripCodes(s string) string { return regexp.MustCompile(`§.`).ReplaceAllString(s, "") }

// ---------------------------------------------------------------- 서버 화면 정보 (플러그인 /launcher/status.json)
var (
	infoMu    sync.Mutex
	infoCache []byte
	infoAt    time.Time
)

func serverInfo() ([]byte, error) {
	infoMu.Lock()
	defer infoMu.Unlock()
	if infoCache != nil && time.Since(infoAt) < 4*time.Second {
		return infoCache, nil
	}
	if !infoAt.IsZero() && infoCache == nil && time.Since(infoAt) < 15*time.Second {
		return lastInfo() // 1.6.2 서버가 꺼져 있으면 15초에 한 번만 다시 시도 (그동안 마지막 정보)
	}
	c := &http.Client{Timeout: 5 * time.Second, Transport: fallbackRT{http.DefaultTransport}}
	resp, err := c.Get(filesBase() + "/launcher/status.json")
	var b []byte
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			err = fmt.Errorf("서버 정보 없음 (HTTP %d)", resp.StatusCode)
		} else {
			b, err = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		}
	}
	if err != nil {
		infoCache, infoAt = nil, time.Now()
		return lastInfo()
	}
	infoCache, infoAt = b, time.Now()
	_ = os.MkdirAll(dirs("cache"), 0o755)
	_ = os.WriteFile(dirs("cache", "status-last.json"), b, 0o644) // 1.6.2 서버가 꺼졌을 때 보여 줄 마지막 정보
	var mv struct {
		Map string `json:"map"`
	}
	if json.Unmarshal(b, &mv) == nil {
		curMapV = mv.Map
	}
	return b, nil
}

var (
	guideMu    sync.Mutex
	guideCache []byte
	guideAt    time.Time
)

// 1.7.6 게임 안내: 1분 동안은 받아 둔 것, 서버가 꺼져 있으면 마지막으로 받은 것
func serverGuide() ([]byte, error) {
	guideMu.Lock()
	defer guideMu.Unlock()
	if guideCache != nil && time.Since(guideAt) < time.Minute {
		return guideCache, nil
	}
	p := dirs("cache", "guide-last.json")
	c := &http.Client{Timeout: 8 * time.Second, Transport: fallbackRT{http.DefaultTransport}}
	resp, err := c.Get(filesBase() + "/launcher/guide.json")
	var b []byte
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			err = fmt.Errorf("서버 안내 없음 (HTTP %d)", resp.StatusCode)
		} else {
			b, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		}
	}
	if err == nil && json.Valid(b) {
		guideCache, guideAt = b, time.Now()
		_ = os.MkdirAll(dirs("cache"), 0o755)
		_ = os.WriteFile(p, b, 0o644)
		return b, nil
	}
	if old, e := os.ReadFile(p); e == nil && json.Valid(old) {
		return old, nil
	}
	return nil, errors.New("서버에 연결하지 못해서 안내를 불러오지 못했어요")
}

// 1.6.2 서버가 꺼져 있을 때: 마지막으로 받은 정보에 "꺼짐"·받은 시각을 붙여 줌 (접속자는 비움)
func lastInfo() ([]byte, error) {
	p := dirs("cache", "status-last.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, errors.New("서버에 연결하지 못했어요")
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, errors.New("서버에 연결하지 못했어요")
	}
	at := int64(0)
	if t, ok := m["time"].(float64); ok {
		at = int64(t)
	} else if st, err := os.Stat(p); err == nil {
		at = st.ModTime().UnixMilli()
	}
	m["stale"], m["savedAt"] = true, at
	m["online"], m["players"] = 0, []any{}
	if v, ok := m["map"].(string); ok && curMapV == "" {
		curMapV = v
	}
	return json.Marshal(m)
}

var curMapV string // 1.2.7 서버가 알려 준 지금 지도 판 (그 판만 받음)

var mapMu sync.Mutex

// 지도 그림은 서버가 그린 것을 받아 두고 (v = 서버가 알려 준 지도 판), 같은 판이면 받아 둔 것을 씀
func mapImage(v string) (string, error) {
	mapMu.Lock()
	defer mapMu.Unlock()
	safe := regexp.MustCompile(`[^A-Za-z0-9.,@x\-]`).ReplaceAllString(v, "_")
	p := dirs("cache", "map-"+safe+".png")
	if st, err := os.Stat(p); err == nil && st.Size() > 0 && safe != "" {
		return p, nil
	}
	if safe == "" || len(safe) > 80 {
		return "", fmt.Errorf("bad")
	}
	infoMu.Lock()
	cur := curMapV
	infoMu.Unlock()
	if v != cur { // 아무 사이트가 v 를 바꿔 가며 계속 받게 하지 못하게
		return "", fmt.Errorf("not current")
	}
	if err := download(dlTask{URL: filesBase() + "/launcher/map.png", Path: p}); err != nil {
		return "", err
	}
	if old, _ := filepath.Glob(dirs("cache", "map-*.png")); len(old) > 0 { // 1.2.7 지금 것만 남김 (캐시가 끝없이 쌓이지 않게)
		for _, o := range old {
			if o != p {
				_ = os.Remove(o)
			}
		}
	}
	return p, nil
}

// a < b ("1.0.2" < "1.0.10")
func verLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := 0, 0
		if i < len(pa) {
			fmt.Sscanf(pa[i], "%d", &x)
		}
		if i < len(pb) {
			fmt.Sscanf(pb[i], "%d", &y)
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// 서버장이 plugins/AsiaWar/launcher/background.jpg 를 두면 그 그림을 배경으로 (켤 때마다 한 번 받아 봄)
var (
	bgOnce sync.Once
	bgPath string
)

func serverBackground() string {
	bgOnce.Do(func() {
		p := dirs("cache", "background.jpg")
		_ = os.Remove(p)
		if err := download(dlTask{URL: filesBase() + "/launcher/background.jpg", Path: p}); err == nil {
			if st, err := os.Stat(p); err == nil && st.Size() > 1000 {
				bgPath = p
			}
		}
	})
	return bgPath
}

// 글 안의 서버 주소(IP)를 "서버" 로 가림
func hideHost(t string) string {
	h := getCfg().Host
	if h == "" || t == "" {
		return t
	}
	return strings.ReplaceAll(t, h, "서버")
}

// 2.1.5 스크린샷 이름 (마인크래프트가 만드는 이름 모양만: 2026-12-16_21.03.44.png, 같은 초면 _1)
var shotName = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}\.[0-9]{2}\.[0-9]{2}(_[0-9]+)?\.png$`)

func listShots(n int) []map[string]any {
	ents, _ := os.ReadDir(filepath.Join(gameDir(), "screenshots"))
	out := []map[string]any{}
	for i := len(ents) - 1; i >= 0 && len(out) < n; i-- { // 이름이 시각 순이라 뒤에서부터 = 최신
		e := ents[i]
		if e.IsDir() || !shotName.MatchString(e.Name()) {
			continue
		}
		out = append(out, map[string]any{"n": e.Name()})
	}
	return out
}

var (
	meMu  sync.Mutex
	meB   []byte
	meAt  time.Time
	meFor string
)

func myCard(uuid string) ([]byte, error) {
	meMu.Lock()
	defer meMu.Unlock()
	if meFor == uuid && meB != nil && time.Since(meAt) < 30*time.Second {
		return meB, nil
	}
	c := &http.Client{Timeout: 5 * time.Second, Transport: fallbackRT{http.DefaultTransport}}
	resp, err := c.Get(filesBase() + "/launcher/me.json?u=" + uuid)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || !json.Valid(b) {
		return nil, fmt.Errorf("내 전적을 못 읽음")
	}
	meB, meAt, meFor = b, time.Now(), uuid
	return b, nil
}
