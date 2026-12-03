package main

// Native messaging host mode: Chrome/Edge launch FastGrab.exe as a native
// messaging host (registered by the installer) so the browser extension
// can start the app on demand and bring its window forward, instead of
// opening a dead http://127.0.0.1 page when the app is not running.
//
// Protocol: 4-byte little-endian length + JSON, both directions.
// Commands: {"cmd":"ping"}, {"cmd":"launch"}, {"cmd":"show"}.
// Replies:  {"ok":true,"running":bool,"port":int}

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func isNativeHostInvocation() bool {
	for _, a := range os.Args[1:] {
		if a == "--native-host" || strings.HasPrefix(a, "chrome-extension://") {
			return true
		}
	}
	return false
}

type hostMsg struct {
	Cmd string `json:"cmd"`
}

func runNativeHost() {
	in := os.Stdin
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(in, hdr[:]); err != nil {
			return // browser closed the pipe
		}
		n := binary.LittleEndian.Uint32(hdr[:])
		if n == 0 || n > 1<<20 {
			return
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(in, buf); err != nil {
			return
		}
		var msg hostMsg
		_ = json.Unmarshal(buf, &msg)
		reply := handleHostCmd(msg.Cmd)
		data, _ := json.Marshal(reply)
		var out [4]byte
		binary.LittleEndian.PutUint32(out[:], uint32(len(data)))
		if _, err := os.Stdout.Write(out[:]); err != nil {
			return
		}
		if _, err := os.Stdout.Write(data); err != nil {
			return
		}
	}
}

func handleHostCmd(cmd string) map[string]any {
	switch cmd {
	case "launch":
		port := findRunningPort()
		if port == 0 {
			if err := launchSelf(); err != nil {
				return map[string]any{"ok": false, "running": false, "port": 0, "error": err.Error()}
			}
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				time.Sleep(300 * time.Millisecond)
				if port = findRunningPort(); port != 0 {
					break
				}
			}
		}
		return map[string]any{"ok": port != 0, "running": port != 0, "port": port}
	case "show":
		port := findRunningPort()
		if port != 0 {
			client := &http.Client{Timeout: 1200 * time.Millisecond}
			resp, err := client.Post("http://127.0.0.1:"+strconv.Itoa(port)+"/api/show", "application/json", strings.NewReader("{}"))
			if err == nil {
				resp.Body.Close()
			}
		}
		return map[string]any{"ok": port != 0, "running": port != 0, "port": port}
	default: // ping
		port := findRunningPort()
		return map[string]any{"ok": true, "running": port != 0, "port": port}
	}
}

func launchSelf() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	cmd.Dir = exeDirFor(exe)
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func exeDirFor(exe string) string {
	if i := strings.LastIndexAny(exe, `/\`); i >= 0 {
		return exe[:i]
	}
	return "."
}

// findRunningPort returns the port of a running FastGrab instance, or 0.
func findRunningPort() int {
	client := &http.Client{Timeout: 600 * time.Millisecond}
	for p := 8765; p <= 8774; p++ {
		resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(p) + "/api/jobs")
		if err != nil {
			continue
		}
		var d struct {
			OK   bool   `json:"ok"`
			App  string `json:"app"`
			Jobs []any  `json:"jobs"`
		}
		err = json.NewDecoder(resp.Body).Decode(&d)
		resp.Body.Close()
		if err == nil && d.OK && (d.App == "FastGrab" || d.Jobs != nil) {
			return p
		}
	}
	return 0
}

// focusExistingInstance asks a running FastGrab to show its window.
// Returns true when an instance was found (caller should exit).
func focusExistingInstance() bool {
	port := findRunningPort()
	if port == 0 {
		return false
	}
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, err := client.Post("http://127.0.0.1:"+strconv.Itoa(port)+"/api/show", "application/json", strings.NewReader("{}"))
	if err == nil {
		resp.Body.Close()
	}
	return true
}
