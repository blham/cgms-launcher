package main

// 2.1.5 게임이 튕기면 이유를 찾아 쉬운 말로 알려 주고, 고치는 버튼(게임 파일 고치기 · 셰이더 끄기 · 메모리 · 모드 끄기)과
// 「서버장에게 보내기」 를 줌. 크래시 리포트(game/crash-reports) · 자바 오류 파일(hs_err_pid*.log) · 게임 기록 끝부분을 봄.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type CrashInfo struct {
	Title  string `json:"title"`            // 한 줄 이유
	Detail string `json:"detail"`           // 무엇을 하면 되는지
	Action string `json:"action,omitempty"` // repair | shaderOff | perf:low | mem:up | mem:down | mod:<id>
	Label  string `json:"label,omitempty"`  // 버튼 글
	Code   int    `json:"code"`
	Kind   string `json:"kind"`
	Sent   bool   `json:"sent,omitempty"`
}

var (
	crashMu   sync.Mutex
	lastCrash *CrashInfo
	crashText string // 보내기용 (크래시 리포트 + 게임 기록 끝)
)

// 게임이 끝난 뒤: 튕긴 거면 이유를 찾아 돌려줌 (그냥 끈 거면 nil)
func analyzeCrash(gd, logPath string, start time.Time, code int) *CrashInfo {
	var parts []string
	report := newestSince(filepath.Join(gd, "crash-reports"), "crash-", start)
	if report != "" {
		parts = append(parts, "=== 크래시 리포트 "+filepath.Base(report)+" ===\n"+headTail(report, 120, 60))
	}
	hs := newestSince(gd, "hs_err_pid", start)
	if hs == "" {
		hs = newestSince(filepath.Dir(gd), "hs_err_pid", start)
	}
	if hs != "" {
		parts = append(parts, "=== 자바 오류 "+filepath.Base(hs)+" ===\n"+headTail(hs, 60, 0))
	}
	if code == 0 && report == "" && hs == "" {
		return nil // 그냥 끈 것
	}
	parts = append(parts, "=== 게임 기록 끝 ===\n"+tail(logPath, 120))
	text := strings.Join(parts, "\n\n")
	ci := classify(strings.ToLower(text), code)
	ci.Code = code
	crashMu.Lock()
	lastCrash, crashText = ci, redact(text)
	crashMu.Unlock()
	logger.Printf("튕김: %s (%s, 코드 %d)", ci.Title, ci.Kind, code)
	return ci
}

var (
	driverRe = regexp.MustCompile(`(atio6axx|atioglxx|atig6pxx|amdvlk|nvoglv|nvwgf2um|ig\d+icd|igxelpicd|igvk64|opengl32|libgl|mesa|i915|radeonsi)`)
	modRe    = regexp.MustCompile(`(?:from mod|mod id|in mod|provided by|mod) ['"]?([a-z0-9_\-]{2,40})['"]?`)
)

func classify(t string, code int) *CrashInfo {
	has := func(xs ...string) bool {
		for _, x := range xs {
			if strings.Contains(t, x) {
				return true
			}
		}
		return false
	}
	switch {
	case has("could not reserve enough space", "invalid maximum heap size", "could not create the java virtual machine"):
		return &CrashInfo{Kind: "mem-too-big", Title: "컴퓨터 메모리보다 게임 메모리를 크게 잡았어요",
			Detail: "게임에 줄 메모리를 줄이면 켜져요.", Action: "mem:down", Label: "메모리 줄이기"}
	case has("outofmemoryerror", "java heap space", "gc overhead limit exceeded"):
		return &CrashInfo{Kind: "oom", Title: "게임 메모리가 모자랐어요",
			Detail: "게임에 메모리를 1GB 더 주면 나아져요. 컴퓨터 램이 8GB 이하면 「게임 성능」 을 똥컴으로 두세요.", Action: "mem:up", Label: "메모리 1GB 늘리기"}
	case has("pixel format not accelerated", "glfw error 65542", "glfw error 65543", "driver does not appear to support opengl", "no opengl context"):
		return &CrashInfo{Kind: "no-gl", Title: "그래픽 드라이버가 없거나 너무 오래됐어요",
			Detail: "그래픽 카드 회사(엔비디아 · AMD · 인텔) 홈페이지에서 드라이버를 새로 깔고 컴퓨터를 다시 켜 주세요."}
	case has("net.irisshaders", "iris:", "shaderpack", "shader pack", "complementary"):
		return &CrashInfo{Kind: "shader", Title: "셰이더 때문에 게임이 꺼졌어요",
			Detail: "셰이더를 끄면 켜져요. 셰이더를 쓰려면 그래픽 드라이버를 새로 깔아 보세요.", Action: "shaderOff", Label: "셰이더 끄기"}
	case has("zipexception", "zip end header not found", "invalid or corrupt jarfile", "error opening zip", "unexpected end of zlib", "noclassdeffounderror", "classnotfoundexception"):
		return &CrashInfo{Kind: "corrupt", Title: "게임 파일이 깨졌어요",
			Detail: "「게임 파일 고치기」 를 누르면 깨진 파일만 다시 받아요.", Action: "repair", Label: "게임 파일 고치기"}
	case has("mixin apply failed", "mixinapplyerror", "mixintransformererror", "incompatible mod set", "mod resolution failed", "mod resolution encountered"):
		if id := blamedMod(t); id != "" {
			return &CrashInfo{Kind: "mod", Title: "편의성 모드 「" + id + "」 가 맞지 않아요",
				Detail: "이 모드를 끄면 켜져요. 설정 → 편의성 모드에서 다시 켤 수 있어요.", Action: "mod:" + id, Label: "이 모드 끄기"}
		}
		return &CrashInfo{Kind: "mod", Title: "모드끼리 부딪혔어요",
			Detail: "「게임 파일 고치기」 로 서버 모드를 다시 맞춰요. 게임 폴더에 직접 넣은 모드가 있으면 빼 주세요.", Action: "repair", Label: "게임 파일 고치기"}
	case has("exception_access_violation", "sigsegv", "problematic frame") && driverRe.MatchString(t), code == -1073741819 || code == 3221225477:
		ci := &CrashInfo{Kind: "driver", Title: "그래픽 드라이버에서 게임이 꺼졌어요",
			Detail: "그래픽 카드 드라이버를 새로 깔아 주세요. 그 전까지는 「게임 성능」 을 한 단계 낮추면 덜 꺼져요."}
		if cfgModOn("iris") {
			ci.Action, ci.Label, ci.Detail = "shaderOff", "셰이더 끄기", "셰이더를 끄면 덜 꺼져요. 그래픽 카드 드라이버도 새로 깔아 주세요."
		} else {
			ci.Action, ci.Label = "perf:low", "똥컴으로 낮추기"
		}
		return ci
	case has("exception_access_violation", "sigsegv"):
		return &CrashInfo{Kind: "native", Title: "게임이 갑자기 꺼졌어요 (자바 오류)",
			Detail: "「게임 파일 고치기」 를 해 보고, 그래도 꺼지면 서버장에게 보내 주세요.", Action: "repair", Label: "게임 파일 고치기"}
	}
	return &CrashInfo{Kind: "unknown", Title: "게임이 꺼졌어요 (이유를 못 찾았어요)",
		Detail: "「게임 파일 고치기」 를 해 보고, 그래도 꺼지면 「서버장에게 보내기」 를 눌러 주세요.", Action: "repair", Label: "게임 파일 고치기"}
}

// 오류 글에 나온 편의성 모드 id (서버가 넣는 필수 모드 · 마인크래프트 자체는 빼고)
func blamedMod(t string) string {
	known := map[string]bool{}
	if m := cachedManifest(); m != nil {
		for _, o := range m.Optional {
			known[strings.ToLower(o.ID)] = true
		}
	}
	for _, m := range modRe.FindAllStringSubmatch(t, -1) {
		if id := m[1]; known[id] {
			return id
		}
	}
	return ""
}

func cfgModOn(id string) bool {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	on, ok := cfg.Mods[id]
	return ok && on
}

// 고치는 버튼
func applyCrashFix(action string) (string, error) {
	switch {
	case action == "repair":
		if e := repairFiles(); e != "" {
			return "", fmt.Errorf("%s", e)
		}
		return "게임 파일을 확인하기 시작했어요. 끝나면 다시 출정해 주세요", nil
	case action == "shaderOff":
		setMods(map[string]bool{"iris": false, "complementary-reimagined": false})
		return "셰이더를 껐어요. 다시 출정해 보세요", nil
	case strings.HasPrefix(action, "perf:"):
		if !setPerf(strings.TrimPrefix(action, "perf:")) {
			return "", fmt.Errorf("모르는 단계")
		}
		return "게임 성능을 낮췄어요. 다시 출정해 보세요", nil
	case action == "mem:up" || action == "mem:down":
		cfgMu.Lock()
		m := cfg.MemoryMB
		if m <= 0 {
			m = 4096
		}
		if action == "mem:up" {
			m = min(m+1024, 8192)
		} else {
			m = max(m-1024, 2048)
		}
		cfg.MemoryMB = m
		cfgMu.Unlock()
		saveConfig()
		return fmt.Sprintf("게임 메모리를 %dGB 로 바꿨어요. 다시 출정해 보세요", m/1024), nil
	case strings.HasPrefix(action, "mod:"):
		id := strings.TrimPrefix(action, "mod:")
		setMods(map[string]bool{id: false})
		return "「" + id + "」 를 껐어요. 다시 출정해 보세요", nil
	}
	return "", fmt.Errorf("모르는 고치기")
}

func setMods(m map[string]bool) {
	cfgMu.Lock()
	if cfg.Mods == nil {
		cfg.Mods = map[string]bool{}
	}
	for k, v := range m {
		cfg.Mods[k] = v
	}
	cfgMu.Unlock()
	saveConfig()
}

// 「서버장에게 보내기」: 서버 플러그인(/launcher/crash)에 이유 · 기록을 보냄 (로그인 토큰 · 주소는 가림)
func sendCrash() error {
	crashMu.Lock()
	ci, text := lastCrash, crashText
	crashMu.Unlock()
	if ci == nil {
		return fmt.Errorf("보낼 기록이 없어요")
	}
	if ci.Sent {
		return nil
	}
	a := currentAccount()
	body := map[string]any{"launcher": LauncherVersion, "os": runtime.GOOS + "/" + runtime.GOARCH, "kind": ci.Kind, "title": ci.Title, "code": ci.Code, "log": text}
	if a != nil {
		body["uuid"], body["name"] = a.UUID, a.Name
	}
	b, _ := json.Marshal(body)
	c := &http.Client{Timeout: 15 * time.Second, Transport: fallbackRT{http.DefaultTransport}}
	resp, err := c.Post(filesBase()+"/launcher/crash", "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("서버에 보내지 못했어요 (서버가 꺼져 있나 봐요). 설정 → 문제 신고 → 기록 복사로 디스코드에 보내 주세요")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("서버가 받지 않았어요 (HTTP %d). 설정 → 문제 신고 → 기록 복사로 보내 주세요", resp.StatusCode)
	}
	crashMu.Lock()
	ci.Sent = true
	crashMu.Unlock()
	logger.Printf("튕김 기록을 서버장에게 보냄")
	return nil
}

// dir 안에서 prefix 로 시작하고 since 뒤에 생긴 가장 새 파일
func newestSince(dir, prefix string, since time.Time) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	type fi struct {
		p string
		t time.Time
	}
	var fs []fi
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(since.Add(-5*time.Second)) {
			fs = append(fs, fi{filepath.Join(dir, e.Name()), info.ModTime()})
		}
	}
	if len(fs) == 0 {
		return ""
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].t.After(fs[j].t) })
	return fs[0].p
}

// 앞 head 줄 + 끝 tailN 줄 (크래시 리포트는 앞에 이유, 끝에 모드 목록)
func headTail(p string, head, tailN int) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	ls := strings.Split(string(b), "\n")
	if len(ls) <= head+tailN {
		return string(b)
	}
	out := append([]string{}, ls[:head]...)
	if tailN > 0 {
		out = append(out, "…")
		out = append(out, ls[len(ls)-tailN:]...)
	}
	return strings.Join(out, "\n")
}

func redact(s string) string {
	s = scrubLog(s) // 1.9.5 문제 신고와 같이 서버 주소 · 로그인 표 · 사용자 폴더 이름을 가림
	if len(s) > 200_000 {
		s = s[len(s)-200_000:]
	}
	return s
}
