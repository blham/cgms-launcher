package main

// 2.1.5 디스코드 「게임 중」 표시 (Rich Presence): 게임을 하는 동안 디스코드 프로필에 「아시아 워 · 고구려 · 성 탈취 중」 처럼 보임.
// 켜져 있는 디스코드 앱과 이 컴퓨터 안에서만 이야기함 (윈도우 이름 있는 파이프 / 맥 · 리눅스 소켓). 서버 앱 번호는 status.json 의 discordApp.
// 디스코드가 꺼져 있으면 아무 일도 안 함. 설정 「디스코드에 게임 중 표시」 로 끔.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

var presenceOnce sync.Once

func presenceOn() bool {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return !cfg.NoPresence
}

func startPresence() { presenceOnce.Do(func() { go presenceLoop() }) }

type rpcConn struct {
	rw  io.ReadWriteCloser
	app string
}

func (c *rpcConn) send(op uint32, v any) error {
	b, _ := json.Marshal(v)
	h := make([]byte, 8)
	binary.LittleEndian.PutUint32(h[0:], op)
	binary.LittleEndian.PutUint32(h[4:], uint32(len(b)))
	if _, err := c.rw.Write(append(h, b...)); err != nil {
		return err
	}
	return c.read()
}

func (c *rpcConn) read() error {
	h := make([]byte, 8)
	if _, err := io.ReadFull(c.rw, h); err != nil {
		return err
	}
	n := binary.LittleEndian.Uint32(h[4:])
	if n > 1<<20 {
		return fmt.Errorf("너무 큼")
	}
	_, err := io.CopyN(io.Discard, c.rw, int64(n))
	return err
}

func dialRPC(app string) (*rpcConn, error) {
	var last error
	for i := 0; i < 10; i++ {
		rw, err := openDiscordIPC(i)
		if err != nil {
			last = err
			continue
		}
		c := &rpcConn{rw: rw, app: app}
		if err := c.send(0, map[string]any{"v": 1, "client_id": app}); err != nil { // 0 = 악수
			rw.Close()
			last = err
			continue
		}
		return c, nil
	}
	return nil, last
}

func presenceLoop() {
	var c *rpcConn
	var shown string
	nonce := 0
	for {
		time.Sleep(15 * time.Second)
		want := gameRunning() && presenceOn()
		if !want {
			if c != nil {
				_ = c.send(1, map[string]any{"cmd": "SET_ACTIVITY", "args": map[string]any{"pid": os.Getpid()}, "nonce": fmt.Sprint(nonce)}) // 지우기
				c.rw.Close()
				c, shown = nil, ""
			}
			continue
		}
		b, err := serverInfo()
		if err != nil {
			continue
		}
		var in struct {
			App  string `json:"discordApp"`
			Name string `json:"name"`
			Act  int    `json:"act"`
			Day  int    `json:"seasonDay"`
			War  *struct {
				Active bool `json:"active"`
			} `json:"war"`
		}
		if json.Unmarshal(b, &in) != nil || in.App == "" {
			continue
		}
		if c == nil {
			if c, err = dialRPC(in.App); err != nil {
				c = nil
				continue // 디스코드가 안 켜져 있음
			}
			logger.Printf("디스코드 「게임 중」 표시 연결")
		}
		details := in.Name
		if details == "" {
			details = "Asia War"
		}
		if a := currentAccount(); a != nil && a.UUID != "" {
			if mb, err := myCard(a.UUID); err == nil {
				var me struct {
					Nation string `json:"nation"`
				}
				if json.Unmarshal(mb, &me) == nil && me.Nation != "" {
					details += " · " + me.Nation
				}
			}
		}
		state := "한반도 세력 전쟁"
		if in.War != nil && in.War.Active {
			state = "⚔ 성 탈취 중"
		} else if in.Act > 0 {
			state = fmt.Sprintf("%d막 · %d일째", in.Act, in.Day)
		}
		key := details + "|" + state
		if key == shown {
			continue
		}
		gameMu.Lock()
		st := gameStart
		gameMu.Unlock()
		nonce++
		act := map[string]any{"details": details, "state": state, "timestamps": map[string]any{"start": st.Unix()}}
		if err := c.send(1, map[string]any{"cmd": "SET_ACTIVITY", "args": map[string]any{"pid": os.Getpid(), "activity": act}, "nonce": fmt.Sprint(nonce)}); err != nil {
			c.rw.Close()
			c, shown = nil, ""
			continue
		}
		shown = key
	}
}
