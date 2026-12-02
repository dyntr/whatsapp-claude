package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTools(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	// Someone who calls himself "me" must not look like the user.
	st.SaveMessages(ctx, []Message{{Chat: group, ID: "5", Sender: petr, SenderName: "me", Time: time.Unix(1_700_000_000, 0), Text: "slibuju, že to zaplatím"}})
	st.SetContacts(ctx, map[string]string{jana: "Jana z práce"})
	a, b := mcp.NewInMemoryTransports()
	if _, err := newServer(st, &connection{text: "connected"}).Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tools, err := c.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("tools: %v %v", tools, err)
	}
	for _, x := range []struct {
		tool  string
		args  map[string]any
		want  string
		isErr bool
	}{
		{"list_chats", map[string]any{"waiting_for_reply": true}, "Kdy se uvidíme?", false},
		{"read_chat", map[string]any{"chat_id": jana}, "sleva 100%", false},
		{"read_chat", map[string]any{"chat_id": "nobody"}, "list_chats", true},
		{"search_messages", map[string]any{"query": "zlutoucky"}, "Jana Nováková", false},
		{"search_messages", map[string]any{"query": " "}, "empty", true},
		{"prepare_reply", map[string]any{"chat_id": petr, "text": "V pět & ahoj"}, "https://wa.me/420700000002?text=V%20p%C4%9Bt%20%26%20ahoj", false},
		{"prepare_reply", map[string]any{"chat_id": group, "text": "x"}, "phone number", true},
		{"status", nil, "connected", false},
		{"search_messages", map[string]any{"query": "slibuju"}, `"from":"~me","from_id":"` + petr + `","from_me":false`, false},
		{"search_messages", map[string]any{"query": "zlutoucky"}, `"from":"Jana z práce"`, false},
		{"search_messages", map[string]any{"query": "100%"}, `"from":"the user"`, false},
	} {
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: x.tool, Arguments: x.args})
		if err != nil {
			t.Fatalf("%s: %v", x.tool, err)
		}
		got, _ := json.Marshal(r.StructuredContent)
		if r.IsError {
			got, _ = json.Marshal(r.Content)
		}
		if r.IsError != x.isErr || !strings.Contains(string(got), x.want) {
			t.Errorf("%s %v: error=%v, want %q in %s", x.tool, x.args, r.IsError, x.want, got)
		}
	}
}

func TestPageIsLocalOnly(t *testing.T) {
	w := &Window{}
	if err := w.SetCode("2@test"); err != nil {
		t.Fatal(err)
	}
	h := w.handler("127.0.0.1:1234", "/random/")
	for _, x := range []struct {
		method, host, path string
		want               int
	}{
		{"GET", "127.0.0.1:1234", "/random/", 200},
		{"GET", "127.0.0.1:1234", "/random/state", 200},
		{"GET", "127.0.0.1:1234", "/", 404},
		{"GET", "127.0.0.1:1234", "/state", 404},
		{"GET", "evil.example:1234", "/random/state", 404},
		{"POST", "127.0.0.1:1234", "/random/state", 404},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(x.method, "http://"+x.host+x.path, nil))
		if rec.Code != x.want {
			t.Errorf("%s %s%s: %d, want %d", x.method, x.host, x.path, rec.Code, x.want)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" || (x.want == http.StatusNotFound && strings.Contains(rec.Body.String(), "version")) {
			t.Errorf("%s leaks", x.path)
		}
	}
}
