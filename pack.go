package main

import (
	"encoding/json"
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

func syncPack(man *Manifest) {
	if man == nil || man.ResourcePack == nil || man.ResourcePack.Sha1 == "" {
		return
	}
	rp := man.ResourcePack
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
