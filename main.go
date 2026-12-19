// CGMS Launcher (Asia War 서버 전용): Fabric + 보조 모드를 받아(업데이트) 게임을 켬.
// 서명된 서버 정보에 승인된 앱 ID(client id)가 있으면 마이크로소프트 로그인 후 직접 켜고, 없으면 공식 런처에 "Asia War" 프로필을 만들어 엶.
// 화면은 기본 웹 브라우저에 띄움 (http://localhost:25585). 표준 라이브러리만 씀 (윈도우·맥·리눅스 한 소스).
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 빌드할 때 -ldflags "-X main.defaultHost=... -X main.defaultClientID=..." 로 바꿀 수 있음
var (
	LauncherVersion = "1.6.6"
	// 모장 승인된 로그인 앱 ID (공개 값: 서명된 kw-signed.json 에도 들어 있음). 서버에서 새 값을 받으면 그 값을 씀.
	// 1.9.7 기본값을 넣어 둠: 서버가 꺼져 있을 때 「공식 런처로 실행」 으로 바뀌던 것 (깃허브에서 만든 런처에는 이 값이 비어 있었음)
	defaultClientID  = "81e9aea6-4da4-48c4-afbf-308ed404b275"
	defaultHost      = "" // 빌드할 때 -ldflags "-X main.defaultHost=서버주소" 로 넣음 (소스에 IP 를 안 남기려고)
	defaultGamePort  = "25565"
	defaultFilesPort = "8163"
)

// 창을 닫으면: 게임·준비 중·로그인 중이 아니면 끝냄 (게임 중이면 게임이 끝날 때)
// 1.1.0 윈도우 Edge 는 앱 창을 띄운 뒤 처음 프로세스를 바로 끝내기도 함 → 프로세스가 끝났다고 바로 끄지 않고,
// 화면이 아직 상태를 묻고 있는지(살아 있는지) 몇 초 보고 판단
func windowClosed() {
	time.Sleep(8 * time.Second)
	pollMu.Lock()
	alive := time.Since(lastPoll) < 6*time.Second
	pollMu.Unlock()
	if alive {
		logger.Printf("창 프로세스는 끝났지만 화면은 살아 있음 (그대로 둠)")
		return
	}
	if !gameRunning() && !busy() && !loginPending() {
		if stayInTray() { // 2.1.5 알림 칸에 남음
			logger.Printf("창을 닫음: 알림 칸에 남음")
			return
		}
		logger.Printf("창을 닫아 끝냄")
		quitLauncher(0)
	}
}

const uiPort = 25585

//go:embed web
var webFS embed.FS

type Config struct {
	Host        string          `json:"host"`
	GamePort    int             `json:"gamePort"`
	FilesPort   int             `json:"filesPort"`
	MemoryMB    int             `json:"memoryMB"`
	AutoJoin    bool            `json:"autoJoin"`
	Mods        map[string]bool `json:"mods,omitempty"`           // 편의성 모드 켬/끔 (모드 id)
	Exported    string          `json:"exported,omitempty"`       // 다른 런처용으로 마지막에 받아 간 보조 모드 버전
	RealName    string          `json:"realName,omitempty"`       // 1.4.6 게임 속 이름(실명): 다른 사람에게 이 이름으로 보임
	DiscordS    string          `json:"discordSession,omitempty"` // 1.4.8 디스코드 연결용 무작위 표 (서버가 디스코드 계정을 이 표에 붙임)
	DiscordN    string          `json:"discordName,omitempty"`    // 1.8.7 연결된 디스코드 이름 (홈 화면에 「연결됨」으로)
	Terms       string          `json:"terms,omitempty"`          // 1.7.4 동의한 이용약관 판 (1.7.5 설치할 때 한 번만 받음, 판이 바뀌어도 다시 묻지 않음)
	Perf        string          `json:"perf,omitempty"`           // 2.1.3 게임 성능 단계 (low · mid · high)
	PerfPending bool            `json:"perfPending,omitempty"`    // 2.1.3 다음에 켤 때 그래픽 설정을 써 넣을지
	Tray        *bool           `json:"tray,omitempty"`           // 2.1.5 창을 닫아도 알림 칸에 남아 전쟁 알림 (없으면 켬)
	NoAlerts    bool            `json:"noAlerts,omitempty"`       // 2.1.5 알림 칸에는 남되 알림은 안 띄움
	PerfWhy     string          `json:"perfWhy,omitempty"`        // 2.1.5 성능 시험 결과 한 줄
	LowPackSent string          `json:"lowPackSent,omitempty"`    // 2.1.8 서버에 알린 「똥똥컴」 가벼운 팩 상태 (계정UUID:0/1)
	PerfAuto    bool            `json:"perfAuto,omitempty"`       // 2.1.5 성능 단계를 런처가 램을 보고 골랐음 (설정에 「자동으로 골랐어요」)
	NoPresence  bool            `json:"noPresence,omitempty"`     // 2.1.5 디스코드 「게임 중」 표시 끔
	TrayHinted  bool            `json:"trayHinted,omitempty"`     // 2.1.5 「알림 칸에 남아요」 를 한 번 알려 줬는지
	ShaderSet   map[string]bool `json:"shaderSet,omitempty"`      // 1.7.9 셰이더팩을 처음 받았을 때 한 번만 Iris 에 골라 둠 (그 뒤엔 본인이 고른 대로)
}

// 1.7.4 이용약관·개인정보 안내 판 (web/terms.html 을 바꾸면 올릴 것)
const TermsVersion = "2026-11-04"

var (
	dataDir  string
	cfg      Config
	cfgMu    sync.Mutex
	logger   *log.Logger
	apiToken string
	lastPoll = time.Now()
	pollMu   sync.Mutex
)

func defaultDataDir() string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		a := os.Getenv("APPDATA")
		if a == "" {
			a = filepath.Join(home, "AppData", "Roaming")
		}
		return pickDataDir(filepath.Join(a, "AsiaWarLauncher"), filepath.Join(a, "KoreaWarLauncher"), true)
	case "darwin":
		s := filepath.Join(home, "Library", "Application Support")
		return pickDataDir(filepath.Join(s, "AsiaWarLauncher"), filepath.Join(s, "KoreaWarLauncher"), true)
	default:
		x := os.Getenv("XDG_DATA_HOME")
		if x == "" {
			x = filepath.Join(home, ".local", "share")
		}
		// 리눅스는 설치된 런처가 자료 폴더 안(app)에 있어 바로가기가 깨지지 않게 예전 폴더를 그대로 씀
		return pickDataDir(filepath.Join(x, "asiawar-launcher"), filepath.Join(x, "koreawar-launcher"), false)
	}
}

var logFile *os.File // 1.8.9 지우기 전에 닫음 (열려 있으면 자료 폴더가 안 지워졌음)

var movedDataDir string // 1.8.1 이번에 옮긴 예전 자료 폴더 (로그에 남김)

// 1.8.1 이름 변경 (Asia War → Asia War): 예전 자료 폴더가 있으면 새 이름으로 옮김.
// 옮기지 못하면 (게임이나 예전 런처가 켜져 있는 등) 예전 폴더를 그대로 쓰고 다음에 켤 때 다시 해 봄.
func pickDataDir(now, old string, move bool) string {
	if _, err := os.Stat(now); err == nil {
		return now
	}
	if st, err := os.Stat(old); err == nil && st.IsDir() {
		if move && os.Rename(old, now) == nil {
			movedDataDir = old
			return now
		}
		return old
	}
	return now
}

func atoi(s string, d int) int {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return d
	}
	return n
}

func loadConfig() {
	cfg = Config{Host: defaultHost, GamePort: atoi(defaultGamePort, 25565), FilesPort: atoi(defaultFilesPort, 8163), MemoryMB: 4096, AutoJoin: true}
	b, err := os.ReadFile(filepath.Join(dataDir, "launcher.json"))
	if err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	if cfg.Host == "" {
		cfg.Host = defaultHost
	}
	if cfg.MemoryMB < 1024 {
		cfg.MemoryMB = 4096
	}
	if cfg.DiscordS == "" { // 1.9.9 디스코드 표를 처음부터 만들어 둠: 「디스코드 연결」을 누를 때 만들면 이미 켜진 게임은 표를 모른 채 접속해 있어 "먼저 게임에 접속해 주세요" 가 떴음
		cfg.DiscordS = randString(24)
		defer saveConfig()
	}
	if badName(cfg.RealName) { // 1.8.2 예전에 적은 욕 이름은 지워서 호패 만들기 창이 다시 뜨게
		cfg.RealName = ""
	}
}

func saveConfig() {
	cfgMu.Lock()
	b, _ := json.MarshalIndent(cfg, "", "  ")
	cfgMu.Unlock()
	_ = os.WriteFile(filepath.Join(dataDir, "launcher.json"), b, 0o644)
}

func getCfg() Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg
}

// 2.0.0 파일 탐색기 · Finder 로 폴더 열기
func openFolder(dir string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("explorer", dir)
	case "darwin":
		c = exec.Command("open", dir)
	default:
		c = exec.Command("xdg-open", dir)
	}
	// 2.0.2 hideWindow 를 쓰면 탐색기 창도 숨겨진 채로 떠서 안 보였음 (열린다고만 나옴)
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }() // explorer 는 늘 1 을 돌려주므로 결과는 보지 않음
	return nil
}

func openBrowser(url string) {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		c = exec.Command("open", url)
	default:
		c = exec.Command("xdg-open", url)
	}
	hideWindow(c)
	if err := c.Start(); err != nil {
		logger.Printf("브라우저를 열지 못함: %v (직접 %s 를 여세요)", err, url)
	}
}

func main() {
	if d := packagedDataDir(); packaged() && d != "" { // 1.9.9 스토어판은 예전 폴더 옮기기도 하지 않음
		dataDir = d
	} else {
		dataDir = defaultDataDir()
	}
	if devBuild { // 시험용 빌드는 진짜 런처와 다른 폴더를 씀
		dataDir += "-test"
	}
	if d := os.Getenv("KW_LAUNCHER_DIR"); d != "" {
		dataDir = d
	}
	_ = os.MkdirAll(filepath.Join(dataDir, "logs"), 0o755)
	// 1.1.1 이어 쓰기 (두 번째로 켠 런처가 첫 런처 기록을 지우지 않게), 2MB 넘으면 새로
	lp := filepath.Join(dataDir, "logs", "launcher.log")
	if st, err := os.Stat(lp); err == nil && st.Size() > 2<<20 {
		_ = os.Rename(lp, lp+".old")
	}
	lf, err := os.OpenFile(lp, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		logFile = lf
		logger = log.New(lf, "", log.LstdFlags)
	} else {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	logger.Printf("CGMS Launcher %s (%s/%s) 자료 폴더 %s", LauncherVersion, runtime.GOOS, runtime.GOARCH, dataDir)
	if movedDataDir != "" {
		logger.Printf("예전 자료 폴더 %s 를 새 이름으로 옮김", movedDataDir)
	}
	loadConfig()
	for _, a := range os.Args[1:] {
		if a == "--setup-preview" && devBuild { // 1.7.4 개발용: 설치 화면만 (가짜 진행)
			setupPreview()
			return
		}
	}
	if maybeInstall(os.Args[1:]) { // 윈도우: 설치 안 된 자리에서 켜면 설치하고 설치된 런처를 켬
		return
	}
	updated := false
	for _, a := range os.Args[1:] {
		if a == "--updated" {
			updated = true
		}
		if a == "--repair" { // 2.1.5 설치 도구에서 「복구」 · 「지우고 새로 깔기」 로 깔았음 → 다음에 받을 때 모든 파일 확인
			deepCheck.Store(true)
			logger.Printf("설치 도구가 복구를 부탁함: 게임 파일을 모두 확인해요")
		}
	}
	go cleanOldExe()
	if updated {
		go afterUpdate()
	}
	go cleanupOldInstall()
	go cleanupLegacyInstall()                                  // 1.8.1 예전 이름 설치 폴더 정리
	go func() { time.Sleep(3 * time.Second); startAlerts() }() // 2.1.5 알림 칸 아이콘 · 전쟁 알림
	startPresence()                                            // 2.1.5 디스코드 「게임 중」 표시
	loadAccount()

	ui := fmt.Sprintf("http://localhost:%d/", uiPort)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", uiPort))
	for i := 0; err != nil && updated && i < 30; i++ { // 업데이트 직후: 예전 런처가 포트를 놓을 때까지
		time.Sleep(300 * time.Millisecond)
		ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", uiPort))
	}
	takeover := false
	if err != nil && !updated && takeOverRunning(ui) { // 1.5.7 뒤에 남아 있던 런처(게임 중이 아니면)는 끄고 이 런처가 이어서 켜짐
		for i := 0; i < 40; i++ {
			time.Sleep(150 * time.Millisecond)
			if ln, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", uiPort)); err == nil {
				takeover = true
				logger.Printf("뒤에 남아 있던 런처를 끄고 새로 켬")
				break
			}
		}
	}
	if err != nil { // 이미 켜져 있음: 그 창만 다시 열기
		logger.Printf("이미 켜져 있음: %v", err)
		req, _ := http.NewRequest("POST", ui+"api/show", nil) // 이미 켜진 런처에게 창을 다시 열라고 (그 런처의 토큰으로)
		req.Header.Set("X-KW-Token", runningToken())
		if resp, err := httpc.Do(req); err == nil && resp.StatusCode == 200 {
			resp.Body.Close()
		} else {
			openBrowser(ui)
		}
		return
	}
	tb := make([]byte, 16)
	_, _ = rand.Read(tb)
	apiToken = hex.EncodeToString(tb)
	_ = os.WriteFile(filepath.Join(dataDir, "api-token"), []byte(apiToken), 0o600) // 1.2.6 설치·제거 도구가 이 런처를 끌 때 씀 (본인만 읽힘)

	mux := http.NewServeMux()
	sub, _ := fs.Sub(webFS, "web")
	static := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			b, _ := webFS.ReadFile("web/index.html")
			nb := make([]byte, 16)
			_, _ = rand.Read(nb)
			nonce := hex.EncodeToString(nb)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			// 1.2.7 화면 보안 규칙: 이 화면이 직접 넣은 스크립트(nonce)만 실행, 외부로 요청·이동 못 함
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'nonce-"+nonce+"'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https://mc-heads.net; font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'; object-src 'none'")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
			html := strings.Replace(string(b), "__TOKEN__", apiToken, 1)
			html = strings.ReplaceAll(html, "__NONCE__", nonce)
			_, _ = w.Write([]byte(html))
			return
		}
		static.ServeHTTP(w, r)
	})
	registerAPI(mux)
	mux.HandleFunc("/auth", handleAuthCallback) // 마이크로소프트 로그인 돌아오는 곳 (직접 실행 모드)
	srv := &http.Server{Handler: hostGuard(mux), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	restartHook = func() { _ = srv.Close() }
	go serverWatcher()
	go cleanupOldWindowProfile() // 1.6.1 윈도우: 예전 엣지 앱 창이 남긴 프로필·프로세스 정리
	if updated || takeover {     // 예전 창이 그대로 붙어 있으면 새 창을 안 띄움
		wait := 4 * time.Second
		if takeover {
			wait = 3 * time.Second // 예전 창은 1초마다 묻다가 새 런처가 뜨면 스스로 새로고침함
		}
		go func() {
			time.Sleep(wait)
			pollMu.Lock()
			alive := time.Since(lastPoll) < 6*time.Second
			pollMu.Unlock()
			if !alive {
				openWindow(ui)
			}
		}()
		pollMu.Lock()
		lastPoll = time.Now().Add(-7 * time.Second) // "창 안 붙음" 으로 시작 (3분 꺼짐 타이머엔 안 걸리게)
		pollMu.Unlock()
	} else {
		openWindow(ui)
	}
	go func() { // 1.2.4 켤 때 한 번 + 켜 둔 동안 10분마다 (서버가 새 런처를 올리면 게임 중이 아닐 때 바로 바뀜)
		_, _ = fetchManifest() // 로그인 앱 ID·접속 주소 등 (서명된 값) 미리
		checkUpdate()
		for {
			time.Sleep(10 * time.Minute)
			if !gameRunning() && !busy() && !loginPending() {
				_, _ = fetchManifest()
				checkUpdate()
			}
		}
	}()

	// 창(브라우저 탭)을 닫고 게임도 안 켜져 있으면 잠시 뒤 스스로 끝남
	for {
		time.Sleep(5 * time.Second)
		pollMu.Lock()
		idle := time.Since(lastPoll)
		pollMu.Unlock()
		if idle > 3*time.Minute && !gameRunning() && !busy() && !loginPending() {
			logger.Printf("창이 닫혀 끝냄")
			quitLauncher(0)
		}
	}
}

// 1.2.6 DNS 리바인딩 막기: 주소창이 localhost / 127.0.0.1 인 요청만 받음
// (악성 사이트가 자기 도메인을 127.0.0.1 로 돌려서 런처 정보를 읽어 가는 것 방지)
func hostGuard(h http.Handler) http.Handler {
	ok := map[string]bool{
		fmt.Sprintf("localhost:%d", uiPort): true,
		fmt.Sprintf("127.0.0.1:%d", uiPort): true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok[strings.ToLower(r.Host)] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// 1.6.4 다른 사이트가 런처 API 를 부르지 못하게 (브라우저가 붙이는 Sec-Fetch-Site / Origin 으로 확인)
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if sf := r.Header.Get("Sec-Fetch-Site"); sf == "cross-site" || sf == "same-site" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if o := r.Header.Get("Origin"); o != "" && !ok[strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(o, "http://"), "https://"))] {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// 1.5.7 이미 켜져 있는 런처가 게임 중이 아니면 끄라고 함 (끄라고 했으면 true)
func takeOverRunning(ui string) bool {
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(ui + "api/state")
	if err != nil {
		return false
	}
	var st struct {
		Running bool `json:"running"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&st)
	resp.Body.Close()
	if st.Running {
		return false // 게임 중이면 그 런처를 그대로 둠 (창만 다시 열기)
	}
	req, _ := http.NewRequest("POST", ui+"api/quit", nil)
	req.Header.Set("X-KW-Token", runningToken())
	resp, err = c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// 켜져 있는 런처의 토큰 (같은 사용자만 읽힘)
func runningToken() string {
	b, _ := os.ReadFile(filepath.Join(dataDir, "api-token"))
	return strings.TrimSpace(string(b))
}
