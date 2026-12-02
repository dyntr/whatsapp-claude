package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// openTestWA is the real client; events are handed to it directly and the network is never touched.
func openTestWA(t *testing.T, dir string, st *Store) *WA {
	t.Helper()
	ctx := context.Background()
	w, err := openWA(ctx, dir, st)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Linked() { // what a successful scan leaves behind
		me := types.NewJID("420700000009", types.DefaultUserServer)
		w.client.Store.ID = &me
		w.client.Store.Account = &waAdv.ADVSignedDeviceIdentity{Details: []byte{1}, AccountSignatureKey: make([]byte, 32),
			AccountSignature: make([]byte, 64), DeviceSignature: make([]byte, 64)}
		if err := w.client.Store.Save(ctx); err != nil {
			t.Fatal(err)
		}
		w.handle(&events.PairSuccess{ID: me})
	}
	return w
}

func testWA(t *testing.T) (*WA, *Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return openTestWA(t, dir, st), st, dir
}

func text(chat, sender types.JID, id, body string, fromMe bool) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{ID: id, PushName: "Jana", Timestamp: time.Unix(1_770_000_000, 0),
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: fromMe, IsGroup: chat.Server == types.GroupServer}},
		Message: &waE2E.Message{Conversation: &body},
	}
}

func TestOnlyOneConnection(t *testing.T) {
	w, st, dir := testWA(t)
	if _, err := openWA(context.Background(), dir, st); !errors.Is(err, errBusy) {
		t.Fatalf("a second connection must be refused, got %v", err)
	}
	w.Close()
	w = openTestWA(t, dir, st)
	w.Close()
}

func TestIncomingMessages(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	ctx := context.Background()
	phone, _ := types.ParseJID(jana)
	lid := types.NewJID("99887766", types.HiddenUserServer)

	w.handle(text(phone, phone, "A", "první", false))
	hidden := text(lid, lid, "B", "druhá, přes skryté ID", false)
	hidden.Info.SenderAlt = phone
	w.handle(hidden)
	w.handle(text(types.StatusBroadcastJID, phone, "C", "stav", false))
	w.handle(text(types.NewJID("123", types.NewsletterServer), phone, "D", "kanál", false))

	ms, err := st.Messages(ctx, "", "", time.Time{}, time.Time{}, 10)
	if err != nil || len(ms) != 2 || ms[0].Chat != jana || ms[1].Chat != jana {
		t.Fatalf("want both messages in one chat and nothing else, got %+v %v", ms, err)
	}

	protocol := func(kind waE2E.ProtocolMessage_Type, id, body string) *events.Message {
		e := text(phone, phone, "P"+id+body, "", false)
		e.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: &kind, Key: &waCommon.MessageKey{ID: &id},
			EditedMessage: &waE2E.Message{Conversation: &body}}}
		return e
	}
	w.handle(protocol(waE2E.ProtocolMessage_MESSAGE_EDIT, "A", "první, opravená"))
	w.handle(protocol(waE2E.ProtocolMessage_REVOKE, "B", ""))
	ms, _ = st.Messages(ctx, jana, "", time.Time{}, time.Time{}, 10)
	if len(ms) != 1 || ms[0].Text != "první, opravená" {
		t.Errorf("edit and deletion: %+v", ms)
	}
}

func TestFailedSaveIsNotConfirmed(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	phone, _ := types.ParseJID(jana)
	if !w.handle(text(phone, phone, "A", "uložená", false)) {
		t.Error("a saved message must be confirmed")
	}
	st.db.Exec(`DROP TABLE messages`)
	if w.handle(text(phone, phone, "B", "ztracená", false)) {
		t.Error("a message that was not saved must not be confirmed")
	}
}

// historyOffer builds what the phone sends after linking: one chat under an internal id, its phone number only in the list of mappings.
func historyOffer(t *testing.T, id, lid string) *events.Message {
	t.Helper()
	conv := func(id, body string) *waHistorySync.Conversation {
		msg := func(n string) *waHistorySync.HistorySyncMsg {
			return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
				Key:              &waCommon.MessageKey{RemoteJID: &id, ID: proto.String(n + body), FromMe: proto.Bool(false), Participant: proto.String(lid)},
				MessageTimestamp: proto.Uint64(1_760_000_000), Message: &waE2E.Message{Conversation: &body}}}
		}
		return &waHistorySync.Conversation{ID: &id, Name: proto.String("Chata"), Messages: []*waHistorySync.HistorySyncMsg{msg("1"), msg("2"), msg("1")}}
	}
	raw, err := proto.Marshal(&waHistorySync.HistorySync{
		SyncType:                 waHistorySync.HistorySync_RECENT.Enum(),
		Conversations:            []*waHistorySync.Conversation{conv(lid, "soukromá"), conv(group, "skupinová")},
		PhoneNumberToLidMappings: []*waHistorySync.PhoneNumberToLIDMapping{{PnJID: proto.String(jana), LidJID: &lid}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	z.Write(raw)
	z.Close()
	me := types.NewJID("420700000009", types.DefaultUserServer)
	e := text(me, me, id, "", true)
	e.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(),
		HistorySyncNotification: &waE2E.HistorySyncNotification{InitialHistBootstrapInlinePayload: packed.Bytes()}}}
	return e
}

func waitForHistory(t *testing.T, st *Store) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if n, err := st.PendingCount(context.Background()); err == nil && n == 0 {
			return
		}
	}
	t.Fatal("history was not imported")
}

func checkHistory(t *testing.T, st *Store) {
	t.Helper()
	cs, err := st.Chats(context.Background(), "", false, 10)
	if err != nil || len(cs) != 2 {
		t.Fatalf("want one private chat and one group, got %+v %v", cs, err)
	}
	for _, c := range cs {
		if c.JID != jana && c.JID != group || c.MessageCnt != 2 || c.Last.Sender != jana {
			t.Errorf("chat: %+v", c)
		}
		if c.JID == group && c.Name != "Chata" {
			t.Errorf("group name: %+v", c)
		}
	}
}

func TestHistory(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	if !w.handle(historyOffer(t, "H1", "99887766@lid")) {
		t.Fatal("offer was not accepted")
	}
	waitForHistory(t, st)
	checkHistory(t, st)
}

func TestHistorySurvivesClosedWindow(t *testing.T) {
	w, st, dir := testWA(t)
	w.stop() // the user quits before the download starts
	w.work.Wait()
	w.ctx = context.Background()
	if !w.handle(historyOffer(t, "H1", "99887766@lid")) {
		t.Fatal("offer was not accepted")
	}
	w.Close()
	if n, _ := st.PendingCount(context.Background()); n != 1 {
		t.Fatalf("the offer is lost, pending: %d", n)
	}
	w = openTestWA(t, dir, st)
	defer w.Close()
	w.handle(&events.Connected{})
	waitForHistory(t, st)
	checkHistory(t, st)
}

// unreachable is an offer that has to be downloaded, which cannot work without a network.
func unreachable(t *testing.T, id string) *events.Message {
	e := historyOffer(t, id, "99887766@lid")
	n := e.Message.ProtocolMessage.HistorySyncNotification
	n.InitialHistBootstrapInlinePayload, n.DirectPath = nil, proto.String("/v/history")
	n.MediaKey, n.FileEncSHA256, n.FileSHA256 = make([]byte, 32), make([]byte, 32), make([]byte, 32)
	return e
}

func TestOutageKeepsHistory(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	w.handle(unreachable(t, "H1"))
	for range 3 * historyTries { // every reconnect tries again
		w.poke()
		time.Sleep(30 * time.Millisecond)
	}
	if id, _, tries, _ := st.NextPending(context.Background()); id != "H1" || tries != 0 {
		t.Fatalf("an outage threw the history away or was counted as damage: %q, %d tries", id, tries)
	}
}

func TestBadOfferDoesNotBlockOthers(t *testing.T) {
	ctx := context.Background()
	noLink := historyOffer(t, "BAD", "99887766@lid")
	noLink.Message.ProtocolMessage.HistorySyncNotification.InitialHistBootstrapInlinePayload = nil
	unreadable := historyOffer(t, "BAD", "99887766@lid")
	unreadable.Message.ProtocolMessage.HistorySyncNotification.InitialHistBootstrapInlinePayload = []byte("not zlib")
	for name, x := range map[string]struct {
		bad  *events.Message
		left int
	}{"no link": {noLink, 0}, "unreadable": {unreadable, 0}, "unreachable": {unreachable(t, "BAD"), 1}} {
		w, st, _ := testWA(t)
		w.handle(x.bad)
		w.handle(historyOffer(t, "GOOD", "99887766@lid"))
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if n, _ := st.PendingCount(ctx); n == x.left {
				break
			}
		}
		if n, _ := st.PendingCount(ctx); n != x.left {
			t.Errorf("%s: %d offers left, want %d", name, n, x.left)
		}
		checkHistory(t, st)
		w.Close()
	}
}

func TestOffersTakeTurns(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	ctx := context.Background()
	st.AddPending(ctx, "A", []byte{1})
	st.AddPending(ctx, "B", []byte{1})
	st.PendingLater(ctx, "A", true)
	if id, _, _, _ := st.NextPending(ctx); id != "B" {
		t.Errorf("a failed offer must go to the end, next is %s", id)
	}
	st.PendingLater(ctx, "B", false)
	if id, _, tries, _ := st.NextPending(ctx); id != "A" || tries != 1 {
		t.Errorf("next is %s with %d tries", id, tries)
	}
}

func TestFullDiskDoesNotSpin(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	if _, err := st.db.Exec(`CREATE TRIGGER full BEFORE DELETE ON pending_history BEGIN SELECT RAISE(ABORT, 'disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	w.handle(historyOffer(t, "H1", "99887766@lid"))
	time.Sleep(600 * time.Millisecond)
	if n := w.received.Load(); n == 0 || n > 12 { // one pass reads 6 messages
		t.Errorf("the same part was processed over and over: %d messages", n)
	}
}

func TestAccountIsCheckedOnOpen(t *testing.T) {
	w, st, dir := testWA(t)
	phone, _ := types.ParseJID(jana)
	w.handle(text(phone, phone, "A", "zpráva jiného účtu", false))
	w.Close()
	st.db.Exec(`UPDATE meta SET value='420700000001'`) // the program ended between the scan of another phone and SetAccount
	w = openTestWA(t, dir, st)
	defer w.Close()
	if _, n, _, _ := st.Counts(context.Background()); n != 0 {
		t.Fatal("messages of two accounts are mixed")
	}
}

func TestChatsOfOnePersonAreJoined(t *testing.T) {
	w, st, _ := testWA(t)
	defer w.Close()
	ctx := context.Background()
	phone, _ := types.ParseJID(jana)
	lid := types.NewJID("99887766", types.HiddenUserServer)
	w.handle(text(lid, lid, "A", "číslo ještě neznáme", false))
	w.handle(text(phone, phone, "B", "číslo už známe", false))
	if cs, _ := st.Chats(ctx, "", false, 10); len(cs) != 2 {
		t.Fatalf("before: %+v", cs)
	}
	if err := w.client.Store.LIDs.PutLIDMapping(ctx, lid, phone); err != nil {
		t.Fatal(err)
	}
	w.refreshNames(ctx)
	cs, _ := st.Chats(ctx, "", false, 10)
	if len(cs) != 1 || cs[0].JID != jana || cs[0].MessageCnt != 2 {
		t.Fatalf("after: %+v", cs)
	}
}

func TestMessageText(t *testing.T) {
	for want, m := range map[string]*waE2E.Message{
		"":                       nil,
		"[image] účtenka":        {ImageMessage: &waE2E.ImageMessage{Caption: proto.String("účtenka")}},
		"[voice message]":        {AudioMessage: &waE2E.AudioMessage{}},
		"[document faktura.pdf]": {DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("faktura.pdf")}},
		"Objednávka přijata": {TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
			HydratedContentText: proto.String("Objednávka přijata")}}},
		"[unsupported message]": {OrderMessage: &waE2E.OrderMessage{}},
	} {
		if got := messageText(m); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := messageText(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Text: proto.String("👍")}}); got != "" {
		t.Errorf("a reaction is not a message: %q", got)
	}
}
