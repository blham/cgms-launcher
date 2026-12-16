//go:build !windows

package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
)

func openDiscordIPC(i int) (io.ReadWriteCloser, error) {
	var last error
	for _, d := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("TMPDIR"), os.TempDir(), "/tmp"} {
		if d == "" {
			continue
		}
		c, err := net.Dial("unix", filepath.Join(d, fmt.Sprintf("discord-ipc-%d", i)))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}
