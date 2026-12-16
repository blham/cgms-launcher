//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
)

func openDiscordIPC(i int) (io.ReadWriteCloser, error) {
	return os.OpenFile(fmt.Sprintf(`\\.\pipe\discord-ipc-%d`, i), os.O_RDWR, 0)
}
