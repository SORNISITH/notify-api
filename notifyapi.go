// Package notifyapi:
//
//	notify := notifyapi.New(notifyapi.Config{Router: r, Auth: auth, DB: db, URL: "https://app.example.com", Token: os.Getenv("TELEGRAM_TOKEN"), Live: live.Publish})
//	err := notify.Init()
//	err = notify.Send(ctx, "user:"+user.ID, notifyapi.Note{Title: "Your order is ready", Link: "/shop/orders/12"})
//	link, err := notify.TelegramLink(ctx, "repair:K7QF-29XM")
//
// Routes: GET /api/notify  POST /api/notify/read  POST+DELETE /api/notify/telegram  GET /api/notify/bell.js
// Custom: Config{Email: sendMail, Admin: perms.Require("notify", "manage")}
package notifyapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	authapi "github.com/SORNISITH/auth-api"
	dbtable "github.com/SORNISITH/db-table"
	telegramapi "github.com/SORNISITH/telegram-api"
	"github.com/gin-gonic/gin"
)

// Note [Public]: one message.
type Note struct {
	ID        string `json:"id" db:"id,key,size=26"`
	To        string `json:"-" db:"topic,size=191,index"`
	Title     string `json:"title" db:"title,size=200"`
	Text      string `json:"text" db:"text,size=2000"`
	Link      string `json:"link" db:"link,size=500"` // "/shop/orders/12" or "https://..."
	Kind      string `json:"kind" db:"kind,size=10"`  // Success, Warning, Failure or "" = only news: the color in the bell
	Read      bool   `json:"read" db:"is_read"`
	CreatedAt int64  `json:"created_at" db:"created_at,index"`
	Quiet     bool   `json:"-" db:"-"` // true -> only the bell, and it replaces the last one with the same Title and Link: "Your profile is saved"
}

// Kinds of a Note.
const (
	Success = "success" // green: saved, accepted, paid
	Warning = "warning" // orange: somebody has to do something
	Failure = "error"   // red: refused, closed, cancelled
)

// chat [Private]: a Telegram chat that gets the messages of a topic; without Chat the link is not used yet.
type chat struct {
	Code      string `db:"code,key,size=26"`
	To        string `db:"topic,size=191,index"`
	Chat      int64  `db:"chat,index"`
	CreatedAt int64  `db:"created_at"`
}

// letter [Private]: a message waiting for Telegram.
type letter struct {
	ID    string `db:"id,key,size=26"`
	To    string `db:"topic,size=191,index"`
	Chat  int64  `db:"chat"`
	Text  string `db:"text,size=4000"`
	Tries int64  `db:"tries"`
	At    int64  `db:"at,index"` // not before
}

// Config [Public]: settings and dependencies.
type Config struct {
	Router      gin.IRouter                                        // r, or nil -> no routes
	Auth        authapi.Authenticator                              // required with Router
	DB          *sql.DB                                            // required
	Dialect     string                                             // "sqlite" (default) | "postgres" | "mysql"
	TablePrefix string                                             // "nz_notify_" (default)
	Prefix      string                                             // "/api/notify" (default)
	URL         string                                             // "https://app.example.com", for links in Telegram
	Token       string                                             // from @BotFather; "" -> no Telegram
	Bot         *telegramapi.Module                                // one bot for this and phone-api, instead of Token
	API         string                                             // "https://api.telegram.org" (default)
	Live        func(topic, event string, value any) error         // live.Publish, or nil -> the bell looks every minute
	LivePath    string                                             // "/api/live" (default), with Live
	Email       func(ctx context.Context, to string, n Note) error // jobs.Add(...); runs when "to" has no Telegram chat
	Admin       gin.HandlerFunc                                    // perms.Require("notify", "manage"); nil -> no Telegram link for the shop
	PushKey     []byte                                             // 32 secret bytes that never change: messages on the lock screen of browsers and installed web apps; nil -> off. The page needs a service worker, storefront-ui has it
	Firebase    []byte                                             // JSON file of a Firebase service account: messages to your iOS and Android app, needs PushKey
	Logger      *slog.Logger                                       // slog.Default() (default)
}

// Module [Public]: sends messages to the bell on the page, Telegram and email.
type Module struct {
	config  Config
	notes   dbtable.Table[Note]
	chats   dbtable.Table[chat]
	letters dbtable.Table[letter]
	devices dbtable.Table[device]
	pusher  *pusher // nil -> no messages to devices
	wake    chan struct{}
	stop    context.CancelFunc
	busy    sync.WaitGroup
	own     bool // made from Token, Close ends it
}

// ConfigFromEnv [Public]: reads TELEGRAM_TOKEN and PUBLIC_URL.
func ConfigFromEnv() Config {
	return Config{Token: strings.TrimSpace(os.Getenv("TELEGRAM_TOKEN")), URL: strings.TrimSpace(os.Getenv("PUBLIC_URL"))}
}

// New [Public]: creates the module.
func New(config Config) *Module {
	or := func(value *string, fallback string) {
		if *value == "" {
			*value = fallback
		}
	}
	or(&config.Dialect, "sqlite")
	or(&config.TablePrefix, "nz_notify_")
	or(&config.Prefix, "/api/notify")
	or(&config.API, "https://api.telegram.org")
	or(&config.LivePath, "/api/live")
	config.URL = strings.TrimRight(config.URL, "/")
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Module{
		config: config, wake: make(chan struct{}, 1),
		notes:   dbtable.Table[Note]{DB: config.DB, Dialect: config.Dialect, Name: config.TablePrefix + "notes"},
		chats:   dbtable.Table[chat]{DB: config.DB, Dialect: config.Dialect, Name: config.TablePrefix + "chats"},
		letters: dbtable.Table[letter]{DB: config.DB, Dialect: config.Dialect, Name: config.TablePrefix + "letters"},
		devices: dbtable.Table[device]{DB: config.DB, Dialect: config.Dialect, Name: config.TablePrefix + "devices"},
	}
}

// Init [Public]: creates the tables, mounts the routes and starts Telegram.
func (m *Module) Init() error {
	c := m.config
	if c.DB == nil || c.Router != nil && c.Auth == nil {
		return errors.New("notify-api: DB is required, and Auth with Router")
	}
	if u, err := url.Parse(c.URL); (c.Token != "" || c.Bot != nil) && (err != nil || u.Host == "") {
		return errors.New(`notify-api: URL must be the address of your app with Telegram, "https://app.example.com"`)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := errors.Join(m.notes.Sync(ctx), m.chats.Sync(ctx), m.letters.Sync(ctx), m.devices.Sync(ctx)); err != nil {
		return fmt.Errorf("notify-api: %w", err)
	}
	if c.PushKey != nil {
		if u, err := url.Parse(c.URL); err != nil || u.Host == "" {
			return errors.New(`notify-api: URL must be the address of your app with PushKey, "https://app.example.com"`)
		}
		var err error
		if m.pusher, err = newPusher(c); err != nil {
			return err
		}
	}
	if c.Router != nil {
		m.mount()
	}
	if c.Token != "" && c.Bot == nil {
		m.own, m.config.Bot = true, telegramapi.New(telegramapi.Config{Token: c.Token, API: c.API, DB: c.DB, Dialect: c.Dialect, Table: c.TablePrefix + "turn", Logger: c.Logger})
		if err := m.config.Bot.Init(); err != nil {
			return err
		}
	}
	if m.config.Bot != nil {
		run, stop := context.WithCancel(context.Background())
		m.stop = stop
		m.config.Bot.On(m.receive)
		m.busy.Go(func() { m.deliver(run) })
	}
	return nil
}

// Close [Public]: stops Telegram; waiting messages stay in the database.
func (m *Module) Close() {
	if m.stop != nil {
		m.stop()
	}
	m.busy.Wait()
	if m.own {
		m.config.Bot.Close()
	}
}

// Send [Public]: sends a message to "user:ID" or your own topic such as "shop" or "repair:K7QF-29XM".
func (m *Module) Send(ctx context.Context, to string, n Note) error {
	n.ID, n.To, n.Read, n.CreatedAt = rand.Text(), to, false, time.Now().UnixMilli()
	n.Title, n.Text = cut(n.Title, 200), cut(n.Text, 2000)
	if !slices.Contains([]string{"", Success, Warning, Failure}, n.Kind) {
		return fmt.Errorf("notify-api: unknown Kind %q", n.Kind)
	}
	if to == "" || len(to) > 191 || n.Title == "" || !safeLink(n.Link) {
		return errors.New(`notify-api: the topic and Title are required, Link must start with "/" or "https://"`)
	}
	var chats []chat
	if !n.Quiet {
		var err error
		if chats, err = m.chats.Find(ctx, "WHERE topic = ? AND chat <> 0", to); err != nil {
			return err
		}
	}
	text := n.Title
	if n.Text != "" {
		text += "\n" + n.Text
	}
	if n.Link != "" {
		text += "\n" + m.full(n.Link)
	}
	// The bell and Telegram get the message together, or none.
	if err := dbtable.Tx(ctx, m.config.DB, func(tx *sql.Tx) error {
		if strings.HasPrefix(to, "user:") {
			if n.Quiet {
				if _, err := m.notes.In(tx).Exec(ctx, "DELETE FROM {t} WHERE topic = ? AND title = ? AND link = ?", to, n.Title, n.Link); err != nil {
					return err
				}
			}
			if err := m.notes.In(tx).Insert(ctx, n); err != nil {
				return err
			}
		}
		if m.config.Bot == nil {
			return nil
		}
		for _, c := range chats {
			if err := m.letters.In(tx).Insert(ctx, letter{ID: rand.Text(), To: to, Chat: c.Chat, Text: text, At: n.CreatedAt}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	if m.config.Live != nil && strings.HasPrefix(to, "user:") {
		if err := m.config.Live(to, "notify", n); err != nil {
			m.config.Logger.Warn("notify-api: live", "error", err)
		}
	}
	if err := m.push(ctx, n); err != nil {
		m.config.Logger.Warn("notify-api: devices", "error", err)
	}
	if m.config.Email != nil && !n.Quiet && (len(chats) == 0 || m.config.Bot == nil) {
		return m.config.Email(ctx, to, n)
	}
	return nil
}

// cut [Private]: cleans a text and makes it shorter.
func cut(text string, most int) string {
	letters := []rune(strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")))
	return string(letters[:min(len(letters), most)])
}

// safeLink [Private]: allows pages of the app and https.
func safeLink(link string) bool {
	return link == "" || len(link) <= 500 && (strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://localhost") || strings.HasPrefix(link, "/") && !strings.HasPrefix(link, "//") && !strings.ContainsAny(link, "\\\r\n\t"))
}

// full [Private]: adds the address of the app to "/page".
func (m *Module) full(link string) string {
	if strings.HasPrefix(link, "/") {
		return m.config.URL + link
	}
	return link
}

// List [Public]: returns the newest 50 messages of a topic and the number of unread ones.
func (m *Module) List(ctx context.Context, to string) ([]Note, int, error) {
	notes, err := m.notes.Find(ctx, "WHERE topic = ? ORDER BY created_at DESC, id LIMIT 50", to)
	unread := 0
	for _, n := range notes {
		if !n.Read {
			unread++
		}
	}
	return notes, unread, err
}

// MarkRead [Public]: marks one message, or all with id "".
func (m *Module) MarkRead(ctx context.Context, to, id string) error {
	where, args := "WHERE topic = ?", []any{true, to}
	if id != "" {
		where, args = where+" AND id = ?", append(args, id)
	}
	_, err := m.notes.Exec(ctx, "UPDATE {t} SET is_read = ? "+where, args...)
	return err
}

// Forget [Public]: deletes messages, devices and Telegram chats of a topic, for authapi.Config{OnDelete}.
func (m *Module) Forget(ctx context.Context, to string) error {
	_, a := m.notes.Exec(ctx, "DELETE FROM {t} WHERE topic = ?", to)
	_, b := m.letters.Exec(ctx, "DELETE FROM {t} WHERE topic = ?", to)
	_, d := m.devices.Exec(ctx, "DELETE FROM {t} WHERE topic = ?", to)
	return errors.Join(a, b, d, m.Disconnect(ctx, to))
}

// Clean [Public]: deletes old messages; notify.Clean(ctx, 90*24*time.Hour).
func (m *Module) Clean(ctx context.Context, older time.Duration) (int64, error) {
	before := time.Now().Add(-older).UnixMilli()
	n, a := m.notes.Exec(ctx, "DELETE FROM {t} WHERE created_at < ?", before)
	_, b := m.chats.Exec(ctx, "DELETE FROM {t} WHERE chat = 0 AND created_at < ?", before)
	return n, errors.Join(a, b)
}

// me [Private]: returns the topic of the signed-in user, or answers 401.
func (m *Module) me(c *gin.Context) (string, bool) {
	c.Header("Cache-Control", "no-store")
	user, ok := m.config.Auth.CurrentUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"authenticated": false})
	}
	return "user:" + user.ID, ok
}
