// whatsapp-claude links your WhatsApp to Claude: scan a QR code in a window, then let Claude read your chats over MCP.
// Messages are stored only on this computer. The program cannot send any.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

var version = "1.0.0"

const usage = `whatsapp-claude %s

  whatsapp-claude connect      open the window with the QR code and link your phone
  whatsapp-claude register     add it to Claude Code
  whatsapp-claude mcp          MCP server for Claude (Claude starts this itself)
  whatsapp-claude status       what is linked and how many messages are stored
  whatsapp-claude disconnect   unlink the device and delete all local data
`

// dataDir is where the login and messages live. WHATSAPP_CLAUDE_DIR overrides it (a second number, tests).
func dataDir() (string, error) {
	dir := os.Getenv("WHATSAPP_CLAUDE_DIR")
	if rest, ok := strings.CutPrefix(dir, "~/"); ok { // nobody expands ~ in Claude's configuration file
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, rest)
	}
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "whatsapp-claude")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

func main() {
	cmd := "connect"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dir, err := dataDir()
	if err == nil {
		switch cmd {
		case "connect":
			err = runConnect(ctx, dir)
		case "register":
			err = runRegister(ctx, dir)
		case "mcp":
			err = runMCP(ctx, dir)
		case "status":
			err = runStatus(ctx, dir)
		case "disconnect":
			err = runDisconnect(ctx, dir)
		case "version", "--version", "-v":
			fmt.Println(version)
		case "help", "--help", "-h":
			fmt.Printf(usage, version)
		default:
			fmt.Fprintf(os.Stderr, usage, version)
			os.Exit(2)
		}
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
