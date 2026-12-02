package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"
)

// Store keeps chats and messages in one SQLite file. Several processes may read it while one writes.
type Store struct{ db *sql.DB }

type Message struct {
	Chat, ID, Sender, SenderName string
	FromMe                       bool
	Time                         time.Time
	Text                         string
}

type Chat struct {
	JID, Name  string
	Last       Message
	HasLast    bool
	MessageCnt int
}

func openDB(path string) (*sql.DB, error) {
	// Create the file ourselves so it is never readable by other users, not even for a moment.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate"
	return sql.Open("sqlite", dsn)
}

func openStore(dir string) (*Store, error) {
	db, err := openDB(filepath.Join(dir, "messages.db"))
	if err != nil {
		return nil, err
	}
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS chats (jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', search TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS messages (
  chat TEXT NOT NULL, id TEXT NOT NULL, sender TEXT NOT NULL, sender_name TEXT NOT NULL DEFAULT '',
  from_me INTEGER NOT NULL, time INTEGER NOT NULL, text TEXT NOT NULL, search TEXT NOT NULL,
  PRIMARY KEY (chat, id));
CREATE INDEX IF NOT EXISTS messages_time ON messages (chat, time);
CREATE TABLE IF NOT EXISTS contacts (jid TEXT PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS pending_history (id TEXT PRIMARY KEY, notification BLOB NOT NULL, tries INTEGER NOT NULL DEFAULT 0, turn INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// fold makes search ignore case and accents, so "prilis" finds "Příliš".
func fold(t string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(t) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// like turns user text into a LIKE pattern in which % and _ are ordinary characters.
func like(t string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(fold(strings.TrimSpace(t))) + "%"
}

func (s *Store) SaveMessages(ctx context.Context, ms []Message) error {
	if len(ms) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, m := range ms {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chats (jid) VALUES (?) ON CONFLICT DO NOTHING`, m.Chat); err != nil {
			return err
		}
		// A message can arrive twice (live and again in the history); the first copy wins, edits go through EditMessage.
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages (chat,id,sender,sender_name,from_me,time,text,search)
			VALUES (?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
			m.Chat, m.ID, m.Sender, m.SenderName, m.FromMe, m.Time.Unix(), m.Text, fold(m.Text)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Only the author may change a message: the user (fromMe) their own, anyone else those sent under the same id.
// Deletions by group admins are ignored, because a message alone does not prove that its sender is an admin.
const byAuthor = ` WHERE chat=? AND id=? AND ((from_me=1 AND ?) OR (from_me=0 AND NOT ? AND sender=?))`

func (s *Store) EditMessage(ctx context.Context, chat, id, sender string, fromMe bool, text string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET text=?, search=?`+byAuthor, text, fold(text), chat, id, fromMe, fromMe, sender)
	return err
}

func (s *Store) DeleteMessage(ctx context.Context, chat, id, sender string, fromMe bool) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM messages`+byAuthor, chat, id, fromMe, fromMe, sender)
	return err
}

// Merge moves everything stored under WhatsApp's internal id to the phone number once the two are known to be one person.
func (s *Store) Merge(ctx context.Context, lid, phone string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO chats (jid,name,search) SELECT ?,name,search FROM chats WHERE jid=? ON CONFLICT DO NOTHING`, []any{phone, lid}},
		{`UPDATE OR IGNORE messages SET chat=? WHERE chat=?`, []any{phone, lid}},
		{`DELETE FROM messages WHERE chat=?`, []any{lid}}, // copies that were already there
		{`DELETE FROM chats WHERE jid=?`, []any{lid}},
		{`UPDATE messages SET sender=? WHERE sender=?`, []any{phone, lid}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HiddenIDs lists the internal ids that still stand in for a person somewhere in the database.
func (s *Store) HiddenIDs(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT jid FROM chats WHERE jid LIKE '%@lid' UNION SELECT DISTINCT sender FROM messages WHERE sender LIKE '%@lid'`)
}

// SetContacts replaces the names from the user's own address book.
func (s *Store) SetContacts(ctx context.Context, names map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM contacts`); err != nil {
		return err
	}
	for jid, name := range names {
		if _, err := tx.ExecContext(ctx, `INSERT INTO contacts (jid,name) VALUES (?,?)`, jid, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ContactName is the name the user gave a person in their phone, or "".
func (s *Store) ContactName(ctx context.Context, jid string) (name string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT name FROM contacts WHERE jid=?`, jid).Scan(&name)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

// SetAccount remembers whose messages these are. Linking a different phone starts with an empty database.
func (s *Store) SetAccount(ctx context.Context, phone string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old string
	if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='account'`).Scan(&old); err != nil && err != sql.ErrNoRows {
		return err
	}
	if old != phone {
		for _, table := range []string{"messages", "chats", "contacts", "pending_history"} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta (key,value) VALUES ('account',?) ON CONFLICT (key) DO UPDATE SET value=excluded.value`, phone); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Account(ctx context.Context) (phone string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='account'`).Scan(&phone)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

// Pending history: the phone offers each part of the history only once, so the offer is stored before it is confirmed.

func (s *Store) AddPending(ctx context.Context, id string, notification []byte) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO pending_history (id,notification) VALUES (?,?) ON CONFLICT DO NOTHING`, id, notification)
	return err
}

func (s *Store) NextPending(ctx context.Context) (id string, notification []byte, tries int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id,notification,tries FROM pending_history ORDER BY turn, rowid LIMIT 1`).Scan(&id, &notification, &tries)
	if err == sql.ErrNoRows {
		err = nil
	}
	return
}

func (s *Store) PendingCount(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM pending_history`).Scan(&n)
	return
}

// PendingLater puts an offer at the end of the queue. Only a damaged one comes closer to being given up.
func (s *Store) PendingLater(ctx context.Context, id string, damaged bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE pending_history SET tries=tries+?, turn=(SELECT max(turn)+1 FROM pending_history) WHERE id=?`, damaged, id)
	return err
}

func (s *Store) PendingDone(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pending_history WHERE id=?`, id)
	return err
}

func (s *Store) SetChatName(ctx context.Context, jid, name string) error {
	if name == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chats SET name=?, search=? WHERE jid=? AND name<>?`, name, fold(name), jid, name)
	return err
}

func (s *Store) ChatJIDs(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT jid FROM chats`)
}

func (s *Store) strings(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) Counts(ctx context.Context) (chats, messages int, newest time.Time, err error) {
	var t int64
	err = s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM chats), count(*), coalesce(max(time),0) FROM messages`).Scan(&chats, &messages, &t)
	if t > 0 {
		newest = time.Unix(t, 0)
	}
	return
}

// Chats lists conversations, newest first. waiting keeps only one-to-one chats where the other side wrote last.
func (s *Store) Chats(ctx context.Context, query string, waiting bool, limit int) ([]Chat, error) {
	q := `SELECT c.jid, c.name, m.id, m.sender, m.sender_name, m.from_me, m.time, m.text,
	        (SELECT count(*) FROM messages x WHERE x.chat=c.jid)
	      FROM chats c JOIN messages m ON m.rowid=(SELECT rowid FROM messages y WHERE y.chat=c.jid ORDER BY y.time DESC, y.rowid DESC LIMIT 1)
	      WHERE 1=1`
	var args []any
	if strings.TrimSpace(query) != "" {
		q += ` AND (c.search LIKE ? ESCAPE '\' OR c.jid LIKE ? ESCAPE '\')`
		args = append(args, like(query), like(strings.TrimPrefix(strings.ReplaceAll(query, " ", ""), "+")))
	}
	if waiting {
		q += ` AND m.from_me=0 AND c.jid NOT LIKE '%@g.us'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY m.time DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		var t int64
		if err := rows.Scan(&c.JID, &c.Name, &c.Last.ID, &c.Last.Sender, &c.Last.SenderName, &c.Last.FromMe, &t, &c.Last.Text, &c.MessageCnt); err != nil {
			return nil, err
		}
		c.Last.Chat, c.Last.Time, c.HasLast = c.JID, time.Unix(t, 0), true
		out = append(out, c)
	}
	return out, rows.Err()
}

// Messages returns the newest matching messages in reading order (oldest first).
func (s *Store) Messages(ctx context.Context, chat, query string, since, before time.Time, limit int) ([]Message, error) {
	q := `SELECT chat,id,sender,sender_name,from_me,time,text FROM messages WHERE 1=1`
	var args []any
	if chat != "" {
		q, args = q+` AND chat=?`, append(args, chat)
	}
	if strings.TrimSpace(query) != "" {
		q, args = q+` AND search LIKE ? ESCAPE '\'`, append(args, like(query))
	}
	if !since.IsZero() {
		q, args = q+` AND time>=?`, append(args, since.Unix())
	}
	if !before.IsZero() {
		q, args = q+` AND time<?`, append(args, before.Unix())
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY time DESC, rowid DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		var t int64
		if err := rows.Scan(&m.Chat, &m.ID, &m.Sender, &m.SenderName, &m.FromMe, &t, &m.Text); err != nil {
			return nil, err
		}
		m.Time = time.Unix(t, 0)
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

func (s *Store) ChatName(ctx context.Context, jid string) (name string, found bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT name FROM chats WHERE jid=?`, jid).Scan(&name)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return name, err == nil, err
}
