package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const (
	jana  = "420700000001@s.whatsapp.net"
	petr  = "420700000002@s.whatsapp.net"
	group = "120363000000000001@g.us"
)

func testStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	base := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	err = st.SaveMessages(context.Background(), []Message{
		{Chat: jana, ID: "1", Sender: jana, SenderName: "Jana", Time: base, Text: "Příliš žluťoučký kůň"},
		{Chat: jana, ID: "2", Sender: "me", FromMe: true, Time: base.Add(time.Minute), Text: "sleva 100% platí"},
		{Chat: petr, ID: "3", Sender: petr, SenderName: "Petr", Time: base.Add(2 * time.Minute), Text: "Kdy se uvidíme?"},
		{Chat: group, ID: "4", Sender: petr, SenderName: "Petr", Time: base.Add(3 * time.Minute), Text: "Ahoj všichni"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for jid, name := range map[string]string{jana: "Jana Nováková", petr: "Petr", group: "Chata"} {
		if err := st.SetChatName(context.Background(), jid, name); err != nil {
			t.Fatal(err)
		}
	}
	return st, dir
}

func TestSearch(t *testing.T) {
	st, _ := testStore(t)
	for query, want := range map[string]int{"prilis zlutoucky": 1, "PŘÍLIŠ": 1, "100%": 1, "%": 1, "_": 0, "kdy": 1, "nic takového": 0} {
		got, err := st.Messages(context.Background(), "", query, time.Time{}, time.Time{}, 50)
		if err != nil || len(got) != want {
			t.Errorf("search %q: got %d messages (%v), want %d", query, len(got), err, want)
		}
	}
}

func TestChats(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	all, err := st.Chats(ctx, "", false, 10)
	if err != nil || len(all) != 3 || all[0].Name != "Chata" {
		t.Fatalf("all chats: %+v %v", all, err)
	}
	waiting, _ := st.Chats(ctx, "", true, 10)
	if len(waiting) != 1 || waiting[0].Name != "Petr" {
		t.Errorf("waiting for reply: %+v", waiting)
	}
	for _, q := range []string{"novakova", "+420 700 000 001"} {
		if got, _ := st.Chats(ctx, q, false, 10); len(got) != 1 || got[0].Name != "Jana Nováková" {
			t.Errorf("chats %q: %+v", q, got)
		}
	}
}

func TestPaging(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	newest, _ := st.Messages(ctx, jana, "", time.Time{}, time.Time{}, 1)
	if len(newest) != 1 || newest[0].ID != "2" {
		t.Fatalf("newest: %+v", newest)
	}
	older, _ := st.Messages(ctx, jana, "", time.Time{}, newest[0].Time, 10)
	if len(older) != 1 || older[0].ID != "1" {
		t.Errorf("older: %+v", older)
	}
}

func TestDuplicatesEditsDeletes(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	if err := st.SaveMessages(ctx, []Message{{Chat: petr, ID: "3", Sender: petr, Time: time.Now(), Text: "copy"}}); err != nil {
		t.Fatal(err)
	}
	read := func() []Message {
		ms, err := st.Messages(ctx, petr, "", time.Time{}, time.Time{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return ms
	}
	if ms := read(); len(ms) != 1 || ms[0].Text != "Kdy se uvidíme?" {
		t.Fatalf("duplicate changed the message: %+v", ms)
	}
	st.EditMessage(ctx, petr, "3", "someone-else@s.whatsapp.net", false, "forged")
	if ms := read(); ms[0].Text == "forged" {
		t.Fatal("a stranger edited the message")
	}
	st.EditMessage(ctx, petr, "3", petr, false, "Kdy přijedeš?")
	if ms := read(); ms[0].Text != "Kdy přijedeš?" {
		t.Fatalf("edit was lost: %+v", ms)
	}
	st.DeleteMessage(ctx, petr, "3", "someone-else@s.whatsapp.net", false)
	if ms := read(); len(ms) != 1 {
		t.Fatal("a stranger deleted the message")
	}
	st.DeleteMessage(ctx, petr, "3", petr, false)
	if ms := read(); len(ms) != 0 {
		t.Fatalf("deleted message is still there: %+v", ms)
	}
	st.DeleteMessage(ctx, group, "4", jana, false)
	if ms, _ := st.Messages(ctx, group, "", time.Time{}, time.Time{}, 10); len(ms) != 1 {
		t.Fatal("a group member deleted someone else's message")
	}
	st.DeleteMessage(ctx, jana, "2", jana, false)
	if ms, _ := st.Messages(ctx, jana, "", time.Time{}, time.Time{}, 10); len(ms) != 2 {
		t.Fatal("the other side deleted the user's own message")
	}
	st.DeleteMessage(ctx, jana, "2", "another-id-of-mine@lid", true)
	if ms, _ := st.Messages(ctx, jana, "", time.Time{}, time.Time{}, 10); len(ms) != 1 {
		t.Fatal("the user could not delete their own message")
	}
}

func TestAnotherAccountStartsEmpty(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	st.SetAccount(ctx, "420700000009")
	st.SaveMessages(ctx, []Message{{Chat: petr, ID: "9", Sender: petr, Time: time.Now(), Text: "moje"}})
	st.SetAccount(ctx, "420700000009")
	if _, n, _, _ := st.Counts(ctx); n != 1 {
		t.Fatalf("linking the same phone again must keep messages, have %d", n)
	}
	if err := st.SetAccount(ctx, "420700000008"); err != nil {
		t.Fatal(err)
	}
	if chats, n, _, _ := st.Counts(ctx); n != 0 || chats != 0 {
		t.Fatalf("messages of another account stayed: %d", n)
	}
}

func TestFilesArePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix permissions")
	}
	_, dir := testStore(t)
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for _, f := range files {
		if i, err := os.Stat(f); err != nil || i.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is readable by others: %v %v", f, i.Mode(), err)
		}
	}
}
