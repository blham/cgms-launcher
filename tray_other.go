//go:build !windows

package main

// 2.1.5 알림 칸 아이콘 · 알림은 윈도우에서만 (맥 · 리눅스는 창을 닫으면 예전처럼 끝남)
func startTray()                            {}
func stopTray()                             {}
func trayNotify(title, text, action string) {}
func traySupported() bool                   { return false }
