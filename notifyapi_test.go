package notifyapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	authapi "github.com/SORNISITH/auth-api"
	dbconnector "github.com/SORNISITH/db-connector"
	"github.com/gin-gonic/gin"
)

type testAuth struct{}

func (testAuth) CurrentUser(c *gin.Context) (authapi.User, bool) {
	id := c.GetHeader("X-User")
	return authapi.User{ID: id}, id != ""
}

func (testAuth) InjectUser() gin.HandlerFunc { return func(*gin.Context) {} }

func (a testAuth) RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := a.CurrentUser(c); !ok {
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}
}

func call(t *testing.T, r http.Handler, user, method, path, body string, status int, into any) string {
	t.Helper()
	q := httptest.NewRequest(method, path, strings.NewReader(body))
	q.Header.Set("X-User", user)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, q)
	if w.Code != status {
		t.Fatalf("%s %s %s: %d, want %d: %s", user, method, path, w.Code, status, w.Body)
	}
	if into != nil {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			t.Fatal(err, w.Body)
		}
	}
	return w.Body.String()
}

// telegram is a small copy of the Bot API.
type telegram struct {
	mu     sync.Mutex
	inbox  []string
	sent   []string
	refuse string // answer of the next sendMessage
	id     int
}

func (b *telegram) write(chat int, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.id++
	b.inbox = append(b.inbox, fmt.Sprintf(`{"update_id":%d,"message":{"text":%q,"chat":{"id":%d}}}`, b.id, text, chat))
}

func (b *telegram) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch strings.TrimPrefix(q.URL.Path, "/botSECRET/") {
	case "getMe":
		fmt.Fprint(w, `{"ok":true,"result":{"username":"sok_bot"}}`)
	case "getUpdates":
		fmt.Fprintf(w, `{"ok":true,"result":[%s]}`, strings.Join(b.inbox, ","))
		if b.inbox = nil; len(b.inbox) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	case "sendMessage":
		if b.refuse != "" {
			fmt.Fprint(w, b.refuse)
			b.refuse = ""
			return
		}
		var in struct {
			Chat int `json:"chat_id"`
			Text string
		}
		_ = json.NewDecoder(q.Body).Decode(&in)
		b.sent = append(b.sent, fmt.Sprint(in.Chat, " ", in.Text))
		fmt.Fprint(w, `{"ok":true,"result":{}}`)
	default:
		http.NotFound(w, q)
	}
}

func (b *telegram) wait(t *testing.T, want string) {
	t.Helper()
	for range 200 {
		b.mu.Lock()
		all := strings.Join(b.sent, "|")
		b.mu.Unlock()
		if strings.Contains(all, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%q did not come: %q", want, b.sent)
}

func TestNotify(t *testing.T) {
	gin.SetMode(gin.TestMode)
	eachDatabase(t, func(t *testing.T, db *sql.DB, dialect, table string) {
		ctx := t.Context()
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		bot := &telegram{}
		server := httptest.NewServer(bot)
		defer server.Close()
		var live, mails []string
		r := gin.New()
		m := New(Config{Router: r, Auth: testAuth{}, DB: db, Dialect: dialect, TablePrefix: table, URL: "https://app.example.com/", Token: "SECRET", API: server.URL,
			Admin: func(c *gin.Context) {
				if c.GetHeader("X-User") != "boss" {
					c.AbortWithStatus(http.StatusForbidden)
				}
			},
			Live:  func(topic, event string, _ any) error { live = append(live, topic+" "+event); return nil },
			Email: func(_ context.Context, to string, n Note) error { mails = append(mails, to+" "+n.Title); return nil }})
		must(m.Init())
		defer m.Close()

		for _, wrong := range []Note{{}, {Title: "a", Link: "javascript:alert(1)"}, {Title: "a", Link: "//evil.example"}, {Title: "a", Link: "/\\evil.example"}} {
			if m.Send(ctx, "user:ann", wrong) == nil {
				t.Errorf("accepted: %+v", wrong)
			}
		}
		must(m.Send(ctx, "user:ann", Note{Title: "Order ready", Text: "ជំរាបសួរ", Link: "/orders/1"}))
		var in struct {
			Notes    []Note
			Unread   int
			Telegram string
		}
		call(t, r, "", "GET", "/api/notify", "", 401, nil)
		if call(t, r, "bob", "GET", "/api/notify", "", 200, &in); len(in.Notes) != 0 {
			t.Error("another user sees the message")
		}
		if call(t, r, "ann", "GET", "/api/notify", "", 200, &in); in.Unread != 1 || in.Notes[0].Text != "ជំរាបសួរ" || in.Telegram != "possible" {
			t.Errorf("%+v", in)
		}
		call(t, r, "bob", "POST", "/api/notify/read", `{"id":"`+in.Notes[0].ID+`"}`, 204, nil)
		if _, unread, _ := m.List(ctx, "user:ann"); unread != 1 {
			t.Error("another user marks it as read")
		}
		call(t, r, "ann", "POST", "/api/notify/read", `{}`, 204, nil)
		if _, unread, _ := m.List(ctx, "user:ann"); unread != 0 {
			t.Error("still unread")
		}
		if fmt.Sprint(live, mails) != "[user:ann notify] [user:ann Order ready]" {
			t.Error(live, mails)
		}

		// Telegram: the link connects one chat, once.
		var out struct{ Link string }
		call(t, r, "ann", "POST", "/api/notify/telegram", "", 200, &out)
		_, code, _ := strings.Cut(out.Link, "https://t.me/sok_bot?start=")
		if again, err := m.TelegramLink(ctx, "user:ann"); code == "" || again != out.Link || err != nil {
			t.Fatal(out.Link, again, err)
		}
		bot.write(7, "/start "+code)
		bot.wait(t, "7 Done")
		bot.write(8, "/start "+code)
		bot.wait(t, "8 This link is not valid")
		must(m.Send(ctx, "user:ann", Note{Title: "Paid", Link: "/orders/1"}))
		bot.wait(t, "7 Paid\nhttps://app.example.com/orders/1")
		if len(mails) != 1 {
			t.Error("an email next to Telegram")
		}
		if call(t, r, "ann", "GET", "/api/notify", "", 200, &in); in.Telegram != "connected" {
			t.Error(in.Telegram)
		}

		// The shop, and an answer "too fast".
		call(t, r, "ann", "POST", "/api/notify/admin/telegram", `{"to":"shop"}`, 403, nil)
		call(t, r, "boss", "POST", "/api/notify/admin/telegram", `{"to":"shop"}`, 200, &out)
		_, code, _ = strings.Cut(out.Link, "=")
		bot.write(-9, "/start@sok_bot "+code)
		bot.wait(t, "-9 Done")
		bot.mu.Lock()
		bot.refuse = `{"ok":false,"error_code":429,"description":"slow","parameters":{"retry_after":0}}`
		bot.mu.Unlock()
		must(m.Send(ctx, "shop", Note{Title: "New repair"}))
		bot.wait(t, "-9 New repair")

		// The person has blocked the bot.
		bot.mu.Lock()
		bot.refuse = `{"ok":false,"error_code":403,"description":"blocked"}`
		bot.mu.Unlock()
		must(m.Send(ctx, "user:ann", Note{Title: "Lost"}))
		for range 100 {
			if on, _ := m.Connected(ctx, "user:ann"); !on {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if on, err := m.Connected(ctx, "user:ann"); on || err != nil {
			t.Error("the blocked chat stays", err)
		}
		bot.write(-9, "/stop")
		bot.wait(t, "-9 Stopped")
		must(m.Forget(ctx, "user:ann"))
		if notes, _, _ := m.List(ctx, "user:ann"); len(notes) != 0 {
			t.Error(notes)
		}
		if text := call(t, r, "", "GET", "/api/notify/bell.js", "", 200, nil); !strings.Contains(text, "nz-bell") {
			t.Error("no bell")
		}
	})
}

func TestTokenIsSecret(t *testing.T) {
	var log bytes.Buffer
	m := New(Config{Token: "SECRET", API: "http://127.0.0.1:1", Logger: slog.New(slog.NewTextHandler(&log, nil))})
	if err := m.telegram(t.Context(), "getMe", nil, nil); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Error(err)
	}
}

func eachDatabase(t *testing.T, test func(t *testing.T, db *sql.DB, dialect, table string)) {
	for name, dsn := range map[string]string{
		"sqlite":   filepath.Join(t.TempDir(), "test.db"),
		"postgres": env("DB_TEST_POSTGRES_DSN", "postgres://nzshare:nzshare@127.0.0.1:5432/nzshare?sslmode=disable"),
		"mysql":    env("DB_TEST_MYSQL_DSN", "nzshare:nzshare@tcp(127.0.0.1:3306)/nzshare?parseTime=true"),
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			db, err := dbconnector.Open(ctx, dbconnector.Config{Dialect: dbconnector.Dialect(name), DSN: dsn})
			if err != nil {
				if name == "sqlite" {
					t.Fatal(err)
				}
				t.Skip("no server: ", err)
			}
			table := fmt.Sprintf("nz_test_%d", time.Now().UnixNano()%1e10)
			t.Cleanup(func() {
				for _, name := range []string{"notes", "chats", "letters"} {
					if _, err := db.DB.Exec("DROP TABLE IF EXISTS " + table + name); err != nil {
						t.Error(err)
					}
				}
				db.Close()
			})
			test(t, db.DB, name, table)
		})
	}
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
