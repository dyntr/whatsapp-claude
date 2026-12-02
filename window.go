package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

//go:embed web/index.html web/window.js
var web embed.FS

// Window is the local page with the code plus whatever shows it: a native window on macOS, a browser elsewhere.
type Window struct {
	URL    string
	Closed chan struct{} // closed when the user closes the native window; never in browser mode

	mu    sync.Mutex
	state windowState
	srv   *http.Server
	cmd   *exec.Cmd
}

type windowState struct {
	State   string   `json:"state"` // waiting | code | linking | done | ready | later | error
	Version int      `json:"version"`
	Code    []string `json:"code,omitempty"` // QR rows, "1" = dark module
	Error   string   `json:"error,omitempty"`
	Count   int64    `json:"count"`
}

func openWindow() (*Window, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	w := &Window{Closed: make(chan struct{}), state: windowState{State: "waiting"}}
	host, base := ln.Addr().String(), "/"+hex.EncodeToString(secret)+"/"
	w.URL = "http://" + host + base + "#" + language()
	w.srv = &http.Server{Handler: w.handler(host, base), ReadHeaderTimeout: 5 * time.Second}
	go w.srv.Serve(ln)
	w.show()
	return w, nil
}

// language is the system language; the native macOS window would otherwise always report English.
func language() string {
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output(); err == nil {
			if f := strings.FieldsFunc(string(out), func(r rune) bool { return strings.ContainsRune("(),\" \n", r) }); len(f) > 0 {
				return f[0]
			}
		}
	}
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if l := os.Getenv(v); l != "" {
			return strings.ReplaceAll(strings.SplitN(l, ".", 2)[0], "_", "-")
		}
	}
	return "" // the page falls back to the browser's language
}

// handler answers only on the random path and only under our own address, so no website can read the code.
func (w *Window) handler(host, base string) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.Method != http.MethodGet {
			http.NotFound(rw, r)
			return
		}
		h := rw.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		switch r.URL.Path {
		case base:
			page, _ := web.ReadFile("web/index.html")
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
			rw.Write(page)
		case base + "state":
			w.mu.Lock()
			body, _ := json.Marshal(w.state)
			w.mu.Unlock()
			h.Set("Content-Type", "application/json")
			rw.Write(body)
		default:
			http.NotFound(rw, r)
		}
	})
}

func (w *Window) SetCode(code string) error {
	c, err := qr.Encode(code, qr.L)
	if err != nil {
		return err
	}
	rows := make([]string, c.Size)
	for y := range rows {
		var b strings.Builder
		for x := range c.Size {
			if c.Black(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[y] = b.String()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.State, w.state.Code = "code", rows
	w.state.Version++
	return nil
}

func (w *Window) Set(state, message string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.State, w.state.Error, w.state.Code = state, message, nil
}

func (w *Window) SetCount(n int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.Count = n
}

func (w *Window) Close() {
	if w.cmd != nil && w.cmd.Process != nil {
		w.cmd.Process.Kill()
	}
	w.srv.Close()
}

func (w *Window) show() {
	if os.Getenv("WHATSAPP_CLAUDE_NO_WINDOW") != "" {
		return
	}
	if runtime.GOOS == "darwin" {
		// A real window without any browser around it, drawn by the JavaScript runtime every Mac already has.
		script, _ := web.ReadFile("web/window.js")
		cmd := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-", w.URL)
		cmd.Stdin = strings.NewReader(string(script))
		started := time.Now()
		if cmd.Start() == nil {
			w.cmd = cmd
			go func() {
				err := cmd.Wait()
				if err != nil && time.Since(started) < 3*time.Second {
					openBrowser(w.URL) // no window server (ssh) or a macOS change broke the script
					return
				}
				close(w.Closed)
			}()
			return
		}
	}
	openBrowser(w.URL)
}

// openBrowser prefers a chromeless "app" window of a Chromium browser and falls back to the default browser.
func openBrowser(url string) {
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")} {
			if root != "" {
				candidates = append(candidates, filepath.Join(root, `Google\Chrome\Application\chrome.exe`),
					filepath.Join(root, `Microsoft\Edge\Application\msedge.exe`))
			}
		}
	case "linux":
		candidates = []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge", "brave-browser"}
	}
	for _, c := range candidates {
		if path, err := exec.LookPath(c); err == nil {
			if start(exec.Command(path, "--app="+url, "--window-size=1240,770")) {
				return
			}
		}
	}
	switch runtime.GOOS {
	case "darwin":
		start(exec.Command("/usr/bin/open", url))
	case "windows":
		start(exec.Command("rundll32", "url.dll,FileProtocolHandler", url))
	default:
		start(exec.Command("xdg-open", url))
	}
}

func start(cmd *exec.Cmd) bool {
	if cmd.Start() != nil {
		return false
	}
	go cmd.Wait()
	return true
}
