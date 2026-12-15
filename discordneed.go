package main

// 2.1.4 서버를 새로 열 때마다 디스코드 인증을 다시 해야 함.
// 런처로 로그인한 계정이면 서버에 /discord/need?u=<uuid> 로 "지금 이 계정이 들어오려면 인증이 필요한가" 를 물어봄 (20초 동안 기억).
// 예전 서버(이 창구가 없음)나 연결이 안 되면 ok=false → 예전처럼 동작.

import (
	"net/url"
	"sync"
	"time"
)

var (
	needMu   sync.Mutex
	needAt   time.Time
	needUUID string
	needVal  bool
	needOK   bool
)

func discordNeed() (need bool, ok bool) {
	a := currentAccount()
	if a == nil || a.UUID == "" {
		return false, false
	}
	needMu.Lock()
	defer needMu.Unlock()
	if needUUID == a.UUID && time.Since(needAt) < 20*time.Second {
		return needVal, needOK
	}
	var out struct {
		Need *bool `json:"need"`
	}
	needUUID, needAt, needOK, needVal = a.UUID, time.Now(), false, false
	if err := getJSON(filesBase()+"/discord/need?u="+url.QueryEscape(a.UUID), &out); err == nil && out.Need != nil {
		needOK, needVal = true, *out.Need
	}
	return needVal, needOK
}

// 연결 버튼을 누르면 다음 상태 확인 때 바로 다시 물어보게
func discordNeedReset() {
	needMu.Lock()
	needAt = time.Time{}
	needMu.Unlock()
}
