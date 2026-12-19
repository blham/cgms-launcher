package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// 2.1.2 서버 리소스팩을 게임 켜기 전에 resourcepacks/AsiaWar-RP.zip 으로 깔고 켜 둠.
// 보조 모드 2.2.7 이 서버가 보내는 팩과 sha1 이 같으면 접속 때 받지도 다시 읽지도 않음 → 접속 렉이 없음 (게임 켤 때 한 번만 읽음).
// 못 받아도 게임은 켬 (그때는 예전처럼 접속할 때 서버가 보냄).

const packFile = "AsiaWar-RP.zip"

type PackFile struct {
	URL  string `json:"url"`
	Sha1 string `json:"sha1"`
	Size int64  `json:"size"`
}

// 2.1.8 게임 성능 「똥똥컴」이고 서버가 가벼운 팩을 주면 그걸 같은 이름으로 깔고, 서버에도 알려서 같은 팩을 보내게 함.
func wantLightPack(man *Manifest) bool {
	return getCfg().Perf == "vlow" && man.ResourcePackLight != nil && man.ResourcePackLight.Sha1 != ""
}

func syncPack(man *Manifest) {
	if man == nil || man.ResourcePack == nil || man.ResourcePack.Sha1 == "" {
		return
	}
	light := wantLightPack(man)
	if err := tellLightPack(light); err != nil {
		logger.Printf("서버에 가벼운 팩 상태를 알리지 못했어요: %v", err)
	}
	rp := man.ResourcePack
	if light {
		rp = man.ResourcePackLight
	}
	url := rp.URL
	if !strings.HasPrefix(url, "http") {
		url = filesBase() + "/" + strings.TrimPrefix(url, "/")
	}
	path := filepath.Join(gameDir(), "resourcepacks", packFile)
	t := dlTask{URL: url, Path: path, Sha1: rp.Sha1, Size: rp.Size}
	if needDownload(t) {
		if err := downloadAll("리소스팩 미리 받는 중", []dlTask{t}, 1); err != nil {
			logger.Printf("리소스팩을 미리 받지 못했어요 (접속할 때 받음): %v", err)
			return
		}
	}
	enablePack(gameDir())
}

// options.txt 의 resourcePacks 목록 맨 뒤(가장 위)에 file/AsiaWar-RP.zip 을 넣음. 다른 줄과 다른 팩은 그대로.
func enablePack(gd string) {
	opt := filepath.Join(gd, "options.txt")
	b, _ := os.ReadFile(opt)
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	id := "file/" + packFile
	found := false
	for i, l := range lines {
		for _, key := range []string{"resourcePacks:", "incompatibleResourcePacks:"} {
			if !strings.HasPrefix(l, key) {
				continue
			}
			var list []string
			_ = json.Unmarshal([]byte(strings.TrimPrefix(l, key)), &list)
			var out []string
			for _, s := range list {
				if s != id {
					out = append(out, s)
				}
			}
			if key == "resourcePacks:" {
				found = true
				if len(out) == 0 {
					out = []string{"vanilla"}
				}
				out = append(out, id)
			}
			if out == nil {
				out = []string{}
			}
			j, _ := json.Marshal(out)
			lines[i] = key + string(j)
		}
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if !found {
		lines = append(lines, `resourcePacks:["vanilla","`+id+`"]`)
	}
	_ = os.MkdirAll(gd, 0o755)
	_ = os.WriteFile(opt, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// 2.1.8 서버에 「이 계정은 가벼운 팩」 을 알림 (바뀌었을 때만). 디스코드 연결처럼 모장 join → 서버가 hasJoined 로 본인 확인.
// 마인크래프트 토큰은 모장에게만 감.
func tellLightPack(on bool) error {
	a := currentAccount()
	if a == nil || a.UUID == "" {
		return nil
	}
	v := "0"
	if on {
		v = "1"
	}
	key := a.UUID + ":" + v
	if getCfg().LowPackSent == key {
		return nil
	}
	if !on && getCfg().LowPackSent == "" {
		return nil // 한 번도 켠 적 없으면 알릴 것 없음
	}
	if err := ensureFreshToken(); err != nil {
		return err
	}
	a = currentAccount()
	if a == nil || a.McToken == "" {
		return fmt.Errorf("no token")
	}
	var ch struct {
		ServerID string `json:"serverId"`
	}
	if err := getJSON(filesBase()+"/launcher/lowspec-challenge", &ch); err != nil || ch.ServerID == "" {
		return fmt.Errorf("challenge: %v", err)
	}
	code, raw, err := postJSON(sessionJoin, map[string]string{
		"accessToken":     a.McToken,
		"selectedProfile": a.UUID,
		"serverId":        ch.ServerID,
	}, nil, nil)
	if err != nil || (code != 204 && code != 200) {
		return fmt.Errorf("session join: %d %v %s", code, err, string(raw))
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := getJSON(filesBase()+"/launcher/lowspec?name="+url.QueryEscape(a.Name)+"&sid="+ch.ServerID+"&on="+v, &out); err != nil || !out.OK {
		return fmt.Errorf("lowspec: %v", err)
	}
	cfgMu.Lock()
	cfg.LowPackSent = key
	cfgMu.Unlock()
	saveConfig()
	logger.Printf("서버에 가벼운 팩 %s 을 알렸어요", v)
	return nil
}
