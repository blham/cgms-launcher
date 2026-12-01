package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// 2.0.3 설정 화면 「내 모습」: 로그인한 계정의 스킨 그림을 받아 둠 (런처 화면이 3D 인형으로 그림)
var (
	skinMu    sync.Mutex
	skinFor   string
	skinAt    time.Time
	skinModel string
)

func skinPath() string { return filepath.Join(dataDir, "skin.png") }

// 스킨을 받아 skin.png 로. 10분 안에 같은 계정으로 받았으면 그대로
func fetchSkin() (string, error) {
	a := currentAccount()
	if a == nil {
		return "", os.ErrNotExist
	}
	skinMu.Lock()
	defer skinMu.Unlock()
	if skinFor == a.UUID && time.Since(skinAt) < 10*time.Minute {
		if _, err := os.Stat(skinPath()); err == nil {
			return skinModel, nil
		}
	}
	_ = ensureFreshToken()
	a = currentAccount()
	url, model := profileSkin(a.McToken)
	if url == "" {
		url, model = publicSkin(a.UUID) // 2.0.4 로그인 토큰으로 못 받으면 공개 프로필 (세션 서버) 에서
	}
	if url == "" || !strings.HasPrefix(url, "http") {
		logger.Printf("내 모습: 스킨 주소를 못 찾음")
		return "", os.ErrNotExist
	}
	url = strings.Replace(url, "http://", "https://", 1)
	r2, err := httpc.Get(url)
	if err != nil {
		return "", err
	}
	defer r2.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r2.Body, 1<<20))
	if err != nil || r2.StatusCode != 200 || len(b) < 8 || string(b[1:4]) != "PNG" {
		logger.Printf("내 모습: 스킨 그림을 못 받음 (%d)", r2.StatusCode)
		return "", os.ErrNotExist
	}
	if err := os.WriteFile(skinPath(), b, 0o644); err != nil {
		return "", err
	}
	skinFor, skinAt, skinModel = a.UUID, time.Now(), model
	return model, nil
}

// GET /api/skin → 스킨 PNG (머리글 X-Skin-Model: classic | slim). 로그인 안 했거나 못 받으면 404
func handleSkin(w http.ResponseWriter, r *http.Request) {
	model, err := fetchSkin()
	if err != nil {
		http.Error(w, "no skin", http.StatusNotFound)
		return
	}
	b, err := os.ReadFile(skinPath())
	if err != nil {
		http.Error(w, "no skin", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Skin-Model", model)
	_, _ = w.Write(b)
}

// 2.0.3 장신구: 서버의 /launcher/acc.json (차고 있는 것 · 세력 색) + acc_boxes.json (모양) 을 합쳐 줌
var (
	accBoxes   json.RawMessage
	accBoxesAt time.Time
)

func handleAcc(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"worn": map[string]string{}}
	a := currentAccount()
	if a != nil {
		var mine map[string]any
		if err := getJSON(filesBase()+"/launcher/acc.json?u="+a.UUID, &mine); err == nil {
			for k, v := range mine {
				out[k] = v
			}
		}
	}
	skinMu.Lock()
	if accBoxes == nil || time.Since(accBoxesAt) > 30*time.Minute {
		var raw json.RawMessage
		if err := getJSON(filesBase()+"/launcher/acc_boxes.json", &raw); err == nil {
			accBoxes, accBoxesAt = raw, time.Now()
		}
	}
	out["boxes"] = accBoxes
	skinMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// 로그인 토큰으로 내 프로필의 스킨 (ACTIVE)
func profileSkin(tok string) (string, string) {
	req, _ := http.NewRequest("GET", "https://api.minecraftservices.com/minecraft/profile", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := httpc.Do(req)
	if err != nil {
		logger.Printf("내 모습: 프로필 요청 실패: %v", err)
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		logger.Printf("내 모습: 프로필 응답 %d", resp.StatusCode)
		return "", ""
	}
	var prof struct {
		Skins []struct {
			State   string `json:"state"`
			URL     string `json:"url"`
			Variant string `json:"variant"`
		} `json:"skins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&prof); err != nil {
		return "", ""
	}
	url, model := "", "classic"
	for _, s := range prof.Skins {
		if s.State == "ACTIVE" || url == "" {
			url = s.URL
			model = "classic"
			if strings.EqualFold(s.Variant, "SLIM") {
				model = "slim"
			}
		}
	}
	return url, model
}

// 2.0.4 세션 서버의 공개 프로필 (토큰 필요 없음): textures 값 (base64 JSON) 안의 SKIN 주소
func publicSkin(uuid string) (string, string) {
	id := strings.ReplaceAll(uuid, "-", "")
	if id == "" {
		return "", ""
	}
	resp, err := httpc.Get("https://sessionserver.mojang.com/session/minecraft/profile/" + id)
	if err != nil {
		logger.Printf("내 모습: 공개 프로필 요청 실패: %v", err)
		return "", ""
	}
	defer resp.Body.Close()
	var p struct {
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p) != nil {
		logger.Printf("내 모습: 공개 프로필 응답 %d", resp.StatusCode)
		return "", ""
	}
	for _, pr := range p.Properties {
		if pr.Name != "textures" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(pr.Value)
		if err != nil {
			continue
		}
		var t struct {
			Textures struct {
				Skin struct {
					URL      string `json:"url"`
					Metadata struct {
						Model string `json:"model"`
					} `json:"metadata"`
				} `json:"SKIN"`
			} `json:"textures"`
		}
		if json.Unmarshal(raw, &t) == nil && t.Textures.Skin.URL != "" {
			m := "classic"
			if t.Textures.Skin.Metadata.Model == "slim" {
				m = "slim"
			}
			return t.Textures.Skin.URL, m
		}
	}
	return "", ""
}
