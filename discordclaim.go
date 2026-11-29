package main

// 2.0.1 디스코드 연결을 게임 접속 없이: 런처가 가진 마이크로소프트(마인크래프트) 로그인으로
// 마인크래프트 서버가 접속할 때 쓰는 방식 그대로 확인을 받음.
//  1) 우리 서버에서 1회용 확인 값(serverId)을 받고 (/discord/nonce?s=)
//  2) 모장 세션 서버에 "이 계정이 그 serverId 로 접속한다"고 알림 (/session/minecraft/join, 토큰은 모장에게만)
//  3) 우리 서버에 이름 · serverId 를 보내면 서버가 모장에 hasJoined 로 물어 계정(UUID)을 확인하고 표(s)를 그 계정에 묶음
// 마인크래프트 토큰은 우리 서버로 가지 않음.

import (
	"errors"
	"fmt"
	"net/url"
)

const sessionJoin = "https://sessionserver.mojang.com/session/minecraft/join"

func claimDiscordByLogin(s string) error {
	if currentAccount() == nil {
		return errors.New("no account")
	}
	if err := ensureFreshToken(); err != nil {
		return err
	}
	a := currentAccount()
	if a == nil || a.McToken == "" || a.UUID == "" {
		return errors.New("no token")
	}
	var nonce struct {
		ID string `json:"id"`
	}
	if err := getJSON(filesBase()+"/discord/nonce?s="+url.QueryEscape(s), &nonce); err != nil || nonce.ID == "" {
		return fmt.Errorf("nonce: %v", err)
	}
	code, raw, err := postJSON(sessionJoin, map[string]string{
		"accessToken":     a.McToken,
		"selectedProfile": a.UUID,
		"serverId":        nonce.ID,
	}, nil, nil)
	if err != nil || (code != 204 && code != 200) {
		return fmt.Errorf("session join: %d %v %s", code, err, string(raw))
	}
	var out struct {
		OK  bool   `json:"ok"`
		Err string `json:"error"`
	}
	code, _, err = postJSON(filesBase()+"/discord/claim", map[string]string{"s": s, "name": a.Name, "id": nonce.ID}, &out, nil)
	if err != nil || code != 200 || !out.OK {
		return fmt.Errorf("claim: %d %v %s", code, err, out.Err)
	}
	return nil
}
