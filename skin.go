package main

import (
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
	req, _ := http.NewRequest("GET", "https://api.minecraftservices.com/minecraft/profile", nil)
	req.Header.Set("Authorization", "Bearer "+a.McToken)
	resp, err := httpc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var prof struct {
		Skins []struct {
			State   string `json:"state"`
			URL     string `json:"url"`
			Variant string `json:"variant"`
		} `json:"skins"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&prof); err != nil {
		return "", err
	}
	url, model := "", "classic"
	for _, s := range prof.Skins {
		if s.State == "ACTIVE" || url == "" {
			url = s.URL
			if strings.EqualFold(s.Variant, "SLIM") {
				model = "slim"
			} else {
				model = "classic"
			}
		}
	}
	if url == "" || !strings.HasPrefix(url, "http") {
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
