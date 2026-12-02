package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var errBusy = errors.New("another whatsapp-claude process is already connected")

// A part of the history is given up when it turns out missing or damaged this many times. Outages never count.
const historyTries = 3

// WA is the single live connection to WhatsApp. It only receives; nothing in this program sends a message.
type WA struct {
	client  *whatsmeow.Client
	store   *Store
	lock    *flock.Flock
	closeDB func() error
	log     waLog.Logger

	ctx    context.Context // cancelled by Close
	stop   context.CancelFunc
	mu     sync.Mutex
	closed bool
	work   sync.WaitGroup // background jobs that use the database
	wake   chan struct{}  // there may be history to download

	received  atomic.Int64 // messages saved since start
	lastEvent atomic.Int64 // unix time of the last sign of incoming history or messages
	gone      chan error   // the connection ended for good (logged out, outdated client, replaced)
}

// stderrLog keeps stdout clean: in MCP mode stdout belongs to the protocol.
type stderrLog struct{ module string }

func (l stderrLog) out(level, f string, a ...any) {
	fmt.Fprintf(os.Stderr, "%s [%s %s] %s\n", time.Now().Format("15:04:05"), l.module, level, fmt.Sprintf(f, a...))
}
func (l stderrLog) Errorf(f string, a ...any)      { l.out("ERROR", f, a...) }
func (l stderrLog) Warnf(f string, a ...any)       { l.out("WARN", f, a...) }
func (l stderrLog) Infof(string, ...any)           {}
func (l stderrLog) Debugf(string, ...any)          {}
func (l stderrLog) Sub(module string) waLog.Logger { return stderrLog{l.module + "/" + module} }

// openWA takes the lock and opens the saved login. Two processes must never use one login at the same time:
// WhatsApp would keep disconnecting one in favour of the other.
func openWA(ctx context.Context, dir string, st *Store) (*WA, error) {
	lock := flock.New(filepath.Join(dir, "connection.lock"), flock.SetPermissions(0o600))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errBusy
	}
	log := stderrLog{"whatsapp"}
	db, err := openDB(filepath.Join(dir, "login.db"))
	if err != nil {
		lock.Unlock()
		return nil, err
	}
	fail := func(err error) (*WA, error) { db.Close(); lock.Unlock(); return nil, err }
	container := sqlstore.NewWithDB(db, "sqlite3", log.Sub("store"))
	if err := container.Upgrade(ctx); err != nil {
		return fail(err)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		return fail(err)
	}
	if device.ID != nil { // also when the program ended right after the scan, before it could note whose messages these are
		if err := st.SetAccount(ctx, device.ID.User); err != nil {
			return fail(err)
		}
	}
	store.SetOSInfo("whatsapp-claude", [3]uint32{1, 0, 0}) // the name shown under Linked devices on the phone
	w := &WA{client: whatsmeow.NewClient(device, log), store: st, lock: lock, closeDB: db.Close, log: log,
		wake: make(chan struct{}, 1), gone: make(chan error, 1)}
	w.ctx, w.stop = context.WithCancel(context.Background())
	// The library confirms a part of the history before downloading it, so quitting meanwhile would lose it.
	// We store the offer, confirm it ourselves and download it from the stored list, in the next run if need be.
	w.client.ManualHistorySyncDownload = true
	w.client.DisableManualHistorySyncReceipt = true
	// A message is confirmed to WhatsApp only once it is saved, so a failed write or a sudden end does not lose it.
	w.client.SynchronousAck = true
	w.client.EnableDecryptedEventBuffer = true
	w.client.AddEventHandlerWithSuccessStatus(w.handle)
	w.background(w.downloadHistory)
	return w, nil
}

// background runs a job that Close waits for. After Close nothing new starts.
func (w *WA) background(job func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.work.Go(job)
	}
}

func (w *WA) Close() {
	w.client.Disconnect()
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.stop()
	w.work.Wait()
	w.closeDB()
	w.lock.Unlock()
}

func (w *WA) Linked() bool { return w.client.Store.ID != nil }

func (w *WA) end(err error) {
	select {
	case w.gone <- err:
	default:
	}
}

func (w *WA) poke() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// handle returns false when WhatsApp should deliver the event again.
func (w *WA) handle(raw any) bool {
	ctx := w.ctx
	switch e := raw.(type) {
	case *events.Message:
		return w.onMessage(ctx, e) == nil
	case *events.PairSuccess:
		if err := w.store.SetAccount(ctx, e.ID.User); err != nil {
			w.end(fmt.Errorf("the local database cannot be prepared: %w", err))
		}
	case *events.Connected:
		w.poke()
		w.background(func() { w.refreshNames(ctx) })
	case *events.AppStateSyncComplete:
		w.background(func() { w.refreshNames(ctx) })
	case *events.JoinedGroup:
		w.check("group name", w.store.SetChatName(ctx, e.JID.String(), e.Name))
	case *events.GroupInfo:
		if e.Name != nil {
			w.check("group name", w.store.SetChatName(ctx, e.JID.String(), e.Name.Name))
		}
	case *events.LoggedOut:
		w.end(errors.New("the phone unlinked this device, run `whatsapp-claude connect` again"))
	case *events.ClientOutdated:
		w.end(errOutdated)
	case *events.TemporaryBan:
		w.end(fmt.Errorf("WhatsApp temporarily blocked the account: %v", e))
	case *events.StreamReplaced:
		w.end(errors.New("the same login was opened elsewhere"))
	}
	return true
}

var errOutdated = errors.New("WhatsApp no longer accepts this version, install the latest one: https://github.com/dyntr/whatsapp-claude#update")

func (w *WA) check(what string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		w.log.Errorf("saving %s failed: %v", what, err)
	}
}

// phoneJID prefers the phone number over WhatsApp's internal id (LID), so that one person is one chat.
func (w *WA) phoneJID(ctx context.Context, jid, alt types.JID) types.JID {
	jid = jid.ToNonAD()
	if jid.Server != types.HiddenUserServer {
		return jid
	}
	if alt.Server == types.DefaultUserServer {
		return alt.ToNonAD()
	}
	if pn, err := w.client.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
		return pn.ToNonAD()
	}
	return jid
}

// address fills in everything about a message except its text; ok is false outside of chats with people and groups.
func (w *WA) address(ctx context.Context, i types.MessageInfo) (m Message, ok bool) {
	if i.Chat.Server != types.DefaultUserServer && i.Chat.Server != types.HiddenUserServer && i.Chat.Server != types.GroupServer {
		return m, false // statuses, broadcasts, channels
	}
	chatAlt := i.SenderAlt
	if i.IsFromMe {
		chatAlt = i.RecipientAlt
	}
	return Message{
		Chat: w.phoneJID(ctx, i.Chat, chatAlt).String(), ID: i.ID,
		Sender: w.phoneJID(ctx, i.Sender, i.SenderAlt).String(), SenderName: i.PushName,
		FromMe: i.IsFromMe, Time: i.Timestamp,
	}, true
}

func (w *WA) onMessage(ctx context.Context, e *events.Message) error {
	p := e.Message.GetProtocolMessage()
	if n := p.GetHistorySyncNotification(); n != nil {
		if e.Info.IsFromMe {
			return w.offerHistory(ctx, e.Info.ID, n)
		}
		return nil
	}
	m, ok := w.address(ctx, e.Info)
	if !ok {
		return nil
	}
	if p != nil {
		var err error
		switch p.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			err = w.store.DeleteMessage(ctx, m.Chat, p.GetKey().GetID(), m.Sender, m.FromMe)
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			if t := messageText(p.GetEditedMessage()); t != "" {
				err = w.store.EditMessage(ctx, m.Chat, p.GetKey().GetID(), m.Sender, m.FromMe, t)
			}
		}
		w.check("edit or deletion", err)
		return err
	}
	if m.Text = messageText(e.Message); m.Text == "" {
		return nil
	}
	if err := w.save(ctx, []Message{m}); err != nil {
		return err
	}
	if name, _, _ := w.store.ChatName(ctx, m.Chat); name == "" {
		w.nameChat(ctx, m.Chat)
	}
	return nil
}

func (w *WA) offerHistory(ctx context.Context, id string, n *waE2E.HistorySyncNotification) error {
	w.lastEvent.Store(time.Now().Unix())
	blob, err := proto.Marshal(n)
	if err == nil {
		err = w.store.AddPending(ctx, id, blob)
	}
	if err != nil {
		w.check("history offer", err)
		return err
	}
	if w.client.IsConnected() {
		w.background(func() {
			if err := w.client.SendProtocolMessageReceipt(ctx, id, types.ReceiptTypeHistorySync); err != nil {
				w.log.Warnf("confirming history failed: %v", err)
			}
		})
	}
	w.poke()
	return nil
}

var (
	errUnusable = errors.New("this part of the history can never be read")
	errDamaged  = errors.New("this part of the history is missing or damaged")
)

// downloadHistory works through the stored offers. An offer is removed only after its messages are saved, or when it is
// certain that they can never be had. One that fails goes to the end of the queue, so it never holds up the others.
func (w *WA) downloadHistory() {
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.wake:
		}
		for failures := 0; w.ctx.Err() == nil; {
			id, blob, tries, err := w.store.NextPending(w.ctx)
			if err != nil || id == "" {
				w.check("history", err)
				break
			}
			err = w.importHistory(w.ctx, blob)
			if w.ctx.Err() != nil {
				return
			}
			damaged := errors.Is(err, errDamaged)
			if errors.Is(err, errUnusable) || damaged && tries+1 >= historyTries {
				w.log.Errorf("part of the history is lost: %v", err)
				err = nil
			}
			if err == nil {
				if err = w.store.PendingDone(w.ctx, id); err == nil {
					failures = 0
					continue
				}
			}
			w.log.Warnf("part of the history is not finished yet: %v", err)
			w.check("history", w.store.PendingLater(w.ctx, id, damaged))
			failures++
			select {
			case <-w.ctx.Done():
				return
			case <-w.wake: // connected again, or another part arrived
			case <-time.After(min(time.Duration(failures)*5*time.Second, time.Minute)):
			}
		}
	}
}

func (w *WA) importHistory(ctx context.Context, blob []byte) error {
	var n waE2E.HistorySyncNotification
	if err := proto.Unmarshal(blob, &n); err != nil {
		return fmt.Errorf("%w: %w", errUnusable, err)
	}
	h, err := w.client.DownloadHistorySync(ctx, &n, true) // true: phone numbers for internal ids are stored first
	if err != nil {
		if n.InitialHistBootstrapInlinePayload != nil || errors.Is(err, whatsmeow.ErrNoURLPresent) {
			return fmt.Errorf("%w: %w", errUnusable, err) // everything we will ever get is already here
		}
		for _, e := range []error{whatsmeow.ErrMediaDownloadFailedWith403, whatsmeow.ErrMediaDownloadFailedWith404, whatsmeow.ErrMediaDownloadFailedWith410,
			whatsmeow.ErrInvalidMediaEncSHA256, whatsmeow.ErrInvalidMediaSHA256, whatsmeow.ErrInvalidMediaHMAC, whatsmeow.ErrTooShortFile, whatsmeow.ErrFileLengthMismatch} {
			if errors.Is(err, e) {
				return fmt.Errorf("%w: %w", errDamaged, err)
			}
		}
		if !strings.HasPrefix(err.Error(), "failed to download") { // downloaded, but not readable
			return fmt.Errorf("%w: %w", errDamaged, err)
		}
		return err
	}
	if err := w.onHistory(ctx, h); err != nil {
		return err
	}
	if n.GetDirectPath() != "" {
		if err := w.client.DeleteMedia(ctx, whatsmeow.MediaHistory, n.GetDirectPath(), n.GetFileEncSHA256(), n.GetEncHandle()); err != nil {
			w.log.Debugf("history file stays on the server: %v", err)
		}
	}
	return nil
}

func (w *WA) onHistory(ctx context.Context, h *waHistorySync.HistorySync) error {
	for _, c := range h.GetConversations() {
		jid, err := types.ParseJID(c.GetID())
		if err != nil {
			continue
		}
		if pn, err := types.ParseJID(c.GetPnJID()); err == nil && jid.Server == types.HiddenUserServer && pn.Server == types.DefaultUserServer {
			w.check("phone number", w.client.Store.LIDs.PutLIDMapping(ctx, jid, pn))
		}
		var batch []Message
		for _, hm := range c.GetMessages() {
			e, err := w.client.ParseWebMessage(jid, hm.GetMessage())
			if err != nil {
				continue // system notices have no sender
			}
			if m, ok := w.address(ctx, e.Info); ok {
				if m.Text = messageText(e.Message); m.Text != "" {
					batch = append(batch, m)
				}
			}
		}
		if err := w.save(ctx, batch); err != nil {
			return err
		}
		if len(batch) > 0 && jid.Server == types.GroupServer {
			w.check("group name", w.store.SetChatName(ctx, batch[0].Chat, c.GetName()))
		}
	}
	w.refreshNames(ctx)
	return nil
}

func (w *WA) save(ctx context.Context, ms []Message) error {
	err := w.store.SaveMessages(ctx, ms)
	w.check(fmt.Sprintf("%d messages", len(ms)), err)
	if err == nil && len(ms) > 0 {
		w.received.Add(int64(len(ms)))
		w.lastEvent.Store(time.Now().Unix())
	}
	return err
}

// unverified marks a name people chose for themselves, the way WhatsApp does. Anyone can call themselves anything.
func unverified(name string) string {
	if name = strings.TrimSpace(name); name == "" {
		return ""
	}
	return "~" + name
}

func contactName(c types.ContactInfo) string {
	if c.FullName != "" {
		return c.FullName
	}
	return c.FirstName
}

func (w *WA) nameChat(ctx context.Context, chat string) {
	jid, err := types.ParseJID(chat)
	if err != nil || jid.Server == types.GroupServer {
		return
	}
	c, err := w.client.Store.Contacts.GetContact(ctx, jid)
	if err != nil {
		return
	}
	for _, n := range []string{contactName(c), unverified(c.BusinessName), unverified(c.PushName)} {
		if n != "" {
			w.check("contact name", w.store.SetChatName(ctx, chat, n))
			return
		}
	}
}

// refreshNames joins chats that turned out to be one person and fills in names from the address book and groups.
func (w *WA) refreshNames(ctx context.Context) {
	hidden, err := w.store.HiddenIDs(ctx)
	w.check("names", err)
	for _, h := range hidden {
		if lid, err := types.ParseJID(h); err == nil {
			if pn := w.phoneJID(ctx, lid, types.EmptyJID); pn.Server == types.DefaultUserServer {
				w.check("merged chat", w.store.Merge(ctx, h, pn.String()))
			}
		}
	}
	if all, err := w.client.Store.Contacts.GetAllContacts(ctx); err == nil {
		names := map[string]string{}
		for jid, c := range all {
			if n := contactName(c); n != "" {
				names[w.phoneJID(ctx, jid, types.EmptyJID).String()] = n
			}
		}
		w.check("contacts", w.store.SetContacts(ctx, names))
	}
	chats, err := w.store.ChatJIDs(ctx)
	w.check("names", err)
	for _, c := range chats {
		w.nameChat(ctx, c)
	}
	if !w.client.IsLoggedIn() {
		return
	}
	groups, err := w.client.GetJoinedGroups(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Warnf("group names are not available yet: %v", err)
		}
		return
	}
	for _, g := range groups {
		w.check("group name", w.store.SetChatName(ctx, g.JID.String(), g.Name))
	}
}

// silent are parts of a message that are not something a person wrote.
var silent = map[protoreflect.Name]bool{
	"senderKeyDistributionMessage": true, "fastRatchetKeySenderKeyDistributionMessage": true, "messageContextInfo": true,
	"protocolMessage": true, "reactionMessage": true, "encReactionMessage": true, "pollUpdateMessage": true,
	"pinInChatMessage": true, "keepInChatMessage": true, "albumMessage": true, "placeholderMessage": true,
}

// messageText returns the text of a message, or a short note in brackets for anything that is not text.
func messageText(m *waE2E.Message) string {
	note := func(kind string, parts ...string) string {
		return strings.TrimSpace("[" + kind + "] " + strings.TrimSpace(strings.Join(parts, " ")))
	}
	template := func(t *waE2E.TemplateMessage) string {
		return t.GetHydratedTemplate().GetHydratedContentText() + t.GetHydratedFourRowTemplate().GetHydratedContentText() +
			t.GetInteractiveMessageTemplate().GetBody().GetText()
	}
	switch {
	case m == nil:
		return ""
	case m.GetConversation() != "":
		return m.GetConversation()
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage() != nil:
		return note("image", m.GetImageMessage().GetCaption())
	case m.GetVideoMessage() != nil:
		return note("video", m.GetVideoMessage().GetCaption())
	case m.GetPtvMessage() != nil:
		return note("video")
	case m.GetAudioMessage() != nil:
		return note("voice message")
	case m.GetDocumentMessage() != nil:
		return note(strings.TrimSpace("document "+m.GetDocumentMessage().GetFileName()), m.GetDocumentMessage().GetCaption())
	case m.GetStickerMessage() != nil:
		return note("sticker")
	case m.GetLocationMessage() != nil:
		return note("location", m.GetLocationMessage().GetName(), m.GetLocationMessage().GetAddress())
	case m.GetLiveLocationMessage() != nil:
		return note("live location", m.GetLiveLocationMessage().GetCaption())
	case m.GetContactMessage() != nil:
		return note("contact", m.GetContactMessage().GetDisplayName())
	case m.GetContactsArrayMessage() != nil:
		return note("contacts", m.GetContactsArrayMessage().GetDisplayName())
	case m.GetPollCreationMessage() != nil:
		return note("poll", m.GetPollCreationMessage().GetName())
	case m.GetPollCreationMessageV3() != nil:
		return note("poll", m.GetPollCreationMessageV3().GetName())
	case template(m.GetTemplateMessage()) != "":
		return template(m.GetTemplateMessage())
	case m.GetButtonsMessage().GetContentText() != "":
		return m.GetButtonsMessage().GetContentText()
	case m.GetInteractiveMessage().GetBody().GetText() != "":
		return m.GetInteractiveMessage().GetBody().GetText()
	case m.GetListMessage() != nil:
		return note("list", m.GetListMessage().GetTitle(), m.GetListMessage().GetDescription())
	case m.GetButtonsResponseMessage().GetSelectedDisplayText() != "":
		return m.GetButtonsResponseMessage().GetSelectedDisplayText()
	case m.GetTemplateButtonReplyMessage().GetSelectedDisplayText() != "":
		return m.GetTemplateButtonReplyMessage().GetSelectedDisplayText()
	case m.GetListResponseMessage().GetTitle() != "":
		return m.GetListResponseMessage().GetTitle()
	}
	unknown := ""
	m.ProtoReflect().Range(func(f protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if !silent[f.Name()] && f.Name() != "conversation" {
			unknown = note("unsupported message")
		}
		return unknown == ""
	})
	return unknown
}
