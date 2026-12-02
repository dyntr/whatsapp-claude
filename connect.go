package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
)

const (
	linkTimeout = 30 * time.Minute // how long the window keeps offering fresh codes
	historyIdle = 25 * time.Second // history is done when nothing new came for this long…
	historyMax  = 5 * time.Minute  // …or after this, whatever comes first
)

func runConnect(ctx context.Context, dir string) error {
	st, err := openStore(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	w, err := openWA(ctx, dir, st)
	if errors.Is(err, errBusy) {
		if phone, _ := st.Account(ctx); phone != "" {
			fmt.Println("WhatsApp is already linked and Claude is using it right now. Start a new Claude session to use this version.")
			return nil
		}
		return errors.New("another window with the code is already open")
	}
	if err != nil {
		return err
	}
	defer w.Close()
	if w.Linked() {
		fmt.Println("This computer is already linked. To link another phone, run `whatsapp-claude disconnect` first.")
		printNext()
		return nil
	}

	win, err := openWindow()
	if err != nil {
		return err
	}
	defer win.Close()
	fmt.Println("Scan the code with your phone: WhatsApp → Linked devices → Link a device")
	fmt.Println("If no window opened, use this address:", win.URL)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // closing the window before the phone is linked ends the program
		select {
		case <-win.Closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := w.link(ctx, win); err != nil {
		if ctx.Err() != nil {
			if w.Linked() {
				fmt.Println("The phone is linked. Messages will be downloaded when Claude starts.")
				printNext()
				return nil
			}
			return errors.New("the window was closed before a phone was linked")
		}
		win.Set("error", err.Error())
		select {
		case <-win.Closed:
		case <-time.After(30 * time.Second):
		}
		return err
	}
	fmt.Println("Linked. Downloading recent messages from the phone…")
	win.Set("done", "")

	start, pending := time.Now(), 0
	for time.Since(start) < historyMax {
		select {
		case <-time.After(time.Second):
		case err := <-w.gone:
			return err
		case <-ctx.Done(): // parts not downloaded yet are stored as offers and finished when Claude starts
			fmt.Println("The window is closed. The rest of the messages will be downloaded when Claude starts.")
			printNext()
			return nil
		}
		win.SetCount(w.received.Load())
		if pending, err = st.PendingCount(ctx); err != nil && ctx.Err() == nil {
			return err
		}
		last := time.Unix(w.lastEvent.Load(), 0)
		if last.Before(start) {
			last = start
		}
		if pending == 0 && time.Since(last) > historyIdle {
			break
		}
	}
	if pending > 0 {
		win.Set("later", "")
		fmt.Printf("%d messages saved so far. The rest will be downloaded when Claude starts.\n", w.received.Load())
	} else {
		win.Set("ready", "")
		fmt.Printf("Done, %d messages saved.\n", w.received.Load())
	}
	printNext()
	select {
	case <-win.Closed:
	case <-ctx.Done():
	case <-time.After(15 * time.Second):
	}
	return nil
}

// link shows codes until the phone scans one and WhatsApp confirms the login.
func (w *WA) link(ctx context.Context, win *Window) error {
	deadline := time.Now().Add(linkTimeout)
	for time.Now().Before(deadline) {
		codes, err := w.client.GetQRChannel(ctx)
		if err != nil {
			return err
		}
		if err := w.client.ConnectContext(ctx); err != nil {
			return fmt.Errorf("cannot reach WhatsApp: %w", err)
		}
		for item := range codes {
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				if err := win.SetCode(item.Code); err != nil {
					return err
				}
			case whatsmeow.QRChannelSuccess.Event:
				win.Set("linking", "")
				return w.waitLoggedIn(ctx)
			case whatsmeow.QRChannelTimeout.Event: // one batch of codes ran out, ask for another
			case whatsmeow.QRChannelEventPasskeyRequest:
				return errors.New("this account requires a passkey to link devices, which this program does not support")
			case whatsmeow.QRChannelClientOutdated.Event:
				return errOutdated
			default:
				if item.Error != nil {
					return fmt.Errorf("linking failed: %w", item.Error)
				}
				return fmt.Errorf("linking failed: %s", item.Event)
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		w.client.Disconnect()
		win.Set("waiting", "")
		time.Sleep(2 * time.Second)
	}
	return errors.New("nobody scanned the code in time, run `whatsapp-claude connect` again")
}

// waitLoggedIn waits for the reconnect WhatsApp forces right after a successful scan.
func (w *WA) waitLoggedIn(ctx context.Context) error {
	for end := time.Now().Add(time.Minute); time.Now().Before(end); {
		if w.Linked() && w.client.IsLoggedIn() {
			return nil
		}
		select {
		case <-time.After(300 * time.Millisecond):
		case err := <-w.gone:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("the phone was linked but the login did not finish, try again")
}

func printNext() {
	fmt.Printf("\nTo add it to Claude Code, run this once:\n  %s register\n", os.Args[0])
}

// runRegister adds this program to Claude Code. Another data folder gets its own name, so two numbers can live side by side.
func runRegister(ctx context.Context, dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	name, env := "whatsapp-claude", []string(nil)
	if os.Getenv("WHATSAPP_CLAUDE_DIR") != "" {
		suffix := strings.Trim(strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return '-'
		}, fold(filepath.Base(dir))), "-")
		name += "-" + suffix
		env = []string{"--env", "WHATSAPP_CLAUDE_DIR=" + dir}
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return fmt.Errorf("Claude Code was not found. Install it, or add this program to your Claude app by hand:\n  command: %s\n  argument: mcp", exe)
	}
	if exec.CommandContext(ctx, claude, "mcp", "get", name).Run() == nil {
		fmt.Printf("Claude Code already has %q.\n", name)
		return nil
	}
	args := append(append([]string{"mcp", "add", name, "--scope", "user"}, env...), "--", exe, "mcp")
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("claude mcp add failed: %w", err)
	}
	fmt.Println(`Start a new Claude Code session and ask: "Who is waiting for my reply on WhatsApp?"`)
	return nil
}

func runStatus(ctx context.Context, dir string) error {
	st, err := openStore(dir)
	if err != nil {
		return err
	}
	defer st.Close()
	linked := "yes"
	w, err := openWA(ctx, dir, st)
	switch {
	case errors.Is(err, errBusy):
		linked = "yes, or being linked right now (in use by another process)"
	case err != nil:
		return err
	default:
		if !w.Linked() {
			linked = "no, run `whatsapp-claude connect`"
		}
		w.Close()
	}
	chats, messages, newest, err := st.Counts(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("Linked:   %s\nStored:   %d messages in %d chats\n", linked, messages, chats)
	if !newest.IsZero() {
		fmt.Println("Newest:  ", newest.Format("2006-01-02 15:04"))
	}
	fmt.Println("Data:    ", dir)
	return nil
}

func runDisconnect(ctx context.Context, dir string) error {
	st, err := openStore(dir)
	if err != nil {
		return err
	}
	w, err := openWA(ctx, dir, st)
	if err != nil {
		st.Close()
		if errors.Is(err, errBusy) {
			return errors.New("close Claude first, it is using the connection")
		}
		return err
	}
	unlinked := true
	if w.Linked() {
		unlinked = false
		if err := w.client.ConnectContext(ctx); err == nil && w.waitLoggedIn(ctx) == nil {
			unlinked = w.client.Logout(ctx) == nil
		}
	}
	w.Close()
	st.Close()
	// Only files this program created; the folder may be one the user chose.
	for _, f := range []string{"messages.db", "login.db"} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(filepath.Join(dir, f+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	fmt.Println("Local messages and login deleted.")
	if !unlinked {
		fmt.Println("WhatsApp could not be reached: remove the device on your phone too (WhatsApp → Linked devices → whatsapp-claude).")
	}
	return nil
}
