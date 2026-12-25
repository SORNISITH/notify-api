package notifyapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ErrNoTelegram [Public]: Token is not set.
var ErrNoTelegram = errors.New("notify-api: Telegram is off, set Token")

// client [Private]: Telegram keeps a question for new messages open for 50 seconds.
var client = &http.Client{Timeout: 70 * time.Second}

// refusal [Private]: an error answer of Telegram.
type refusal struct {
	Code  int
	Text  string
	After int // seconds to wait
}

// Error [Private]: returns the message.
func (r *refusal) Error() string { return fmt.Sprintf("telegram %d: %s", r.Code, r.Text) }

// TelegramLink [Public]: returns a link; who opens it and presses Start gets the messages of the topic.
func (m *Module) TelegramLink(ctx context.Context, to string) (string, error) {
	if m.config.Token == "" {
		return "", ErrNoTelegram
	}
	if to == "" || len(to) > 191 {
		return "", errors.New("notify-api: the topic is required")
	}
	bot, err := m.botName(ctx)
	if err != nil {
		return "", err
	}
	open, err := m.chats.Find(ctx, "WHERE topic = ? AND chat = 0 ORDER BY created_at LIMIT 1", to)
	if err != nil {
		return "", err
	}
	if len(open) == 0 {
		open = []chat{{Code: rand.Text(), To: to, CreatedAt: time.Now().UnixMilli()}}
		if err := m.chats.Insert(ctx, open[0]); err != nil {
			return "", err
		}
	}
	return "https://t.me/" + bot + "?start=" + open[0].Code, nil
}

// Connected [Public]: tells if the topic has a Telegram chat.
func (m *Module) Connected(ctx context.Context, to string) (bool, error) {
	chats, err := m.chats.Find(ctx, "WHERE topic = ? AND chat <> 0 LIMIT 1", to)
	return len(chats) > 0, err
}

// Disconnect [Public]: stops Telegram for a topic.
func (m *Module) Disconnect(ctx context.Context, to string) error {
	_, err := m.chats.Exec(ctx, "DELETE FROM {t} WHERE topic = ?", to)
	return err
}

// botName [Private]: asks Telegram once for the name of the bot.
func (m *Module) botName(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bot != "" {
		return m.bot, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var me struct {
		Name string `json:"username"`
	}
	if err := m.telegram(ctx, "getMe", nil, &me); err != nil {
		return "", err
	}
	m.bot = me.Name
	return m.bot, nil
}

// telegram [Private]: calls a method of the Telegram Bot API.
func (m *Module) telegram(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.config.API+"/bot"+m.config.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram: wrong Token or API")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		// The address holds the token: never show it.
		return errors.New(strings.ReplaceAll(err.Error(), m.config.Token, "TOKEN"))
	}
	defer response.Body.Close()
	var answer struct {
		OK     bool            `json:"ok"`
		Code   int             `json:"error_code"`
		Text   string          `json:"description"`
		Result json.RawMessage `json:"result"`
		More   struct {
			After int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("telegram %d: %w", response.StatusCode, err)
	}
	if !answer.OK {
		return &refusal{answer.Code, answer.Text, answer.More.After}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer.Result, out)
}

// sleep [Private]: waits, or returns false when the module closes.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// listen [Private]: reads what people write to the bot.
// shortcut: Telegram allows one process per bot, use one bot and one process, or a webhook for more.
func (m *Module) listen(ctx context.Context) {
	next := int64(0)
	for ctx.Err() == nil {
		var updates []struct {
			ID      int64 `json:"update_id"`
			Message struct {
				Text string `json:"text"`
				Chat struct {
					ID int64 `json:"id"`
				} `json:"chat"`
			} `json:"message"`
		}
		err := m.telegram(ctx, "getUpdates", map[string]any{"offset": next, "timeout": 50, "allowed_updates": []string{"message"}}, &updates)
		for _, u := range updates {
			if u.Message.Chat.ID != 0 {
				if err = m.receive(ctx, u.Message.Chat.ID, strings.TrimSpace(u.Message.Text)); err != nil {
					break // the same message comes again
				}
			}
			next = u.ID + 1
		}
		if err != nil && ctx.Err() == nil {
			m.config.Logger.Warn("notify-api: Telegram", "error", err)
			sleep(ctx, 15*time.Second)
		}
	}
}

// receive [Private]: connects a chat with /start CODE, and removes it with /stop.
func (m *Module) receive(ctx context.Context, id int64, text string) error {
	command, code, _ := strings.Cut(text, " ")
	command, _, _ = strings.Cut(command, "@") // "/start@my_bot" in a group
	answer := ""
	switch {
	case command == "/start" && code != "":
		// A link works once.
		n, err := m.chats.Exec(ctx, "UPDATE {t} SET chat = ? WHERE code = ? AND chat = 0", id, strings.TrimSpace(code))
		if err != nil {
			return err
		}
		if answer = "This link is not valid any more. Open the page and press the button again."; n == 1 {
			answer = "Done. You get the news here. Send /stop to end it."
		}
	case command == "/stop":
		if _, err := m.chats.Exec(ctx, "DELETE FROM {t} WHERE chat = ?", id); err != nil {
			return err
		}
		answer = "Stopped."
	default:
		return nil
	}
	if err := m.telegram(ctx, "sendMessage", map[string]any{"chat_id": id, "text": answer}, nil); err != nil {
		m.config.Logger.Warn("notify-api: Telegram answer", "error", err)
	}
	return nil
}

// deliver [Private]: sends waiting messages.
func (m *Module) deliver(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := m.sendWaiting(ctx)
		if err != nil && ctx.Err() == nil {
			m.config.Logger.Error("notify-api: send", "error", err)
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-m.wake:
		case <-time.After(2 * time.Second):
		}
	}
}

// sendWaiting [Private]: sends up to 20 messages and returns how many it tried.
func (m *Module) sendWaiting(ctx context.Context) (int, error) {
	letters, err := m.letters.Find(ctx, "WHERE at <= ? ORDER BY at, id LIMIT 20", time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	for _, l := range letters {
		// Taken for 2 minutes, so another process does not send it too.
		n, err := m.letters.Exec(ctx, "UPDATE {t} SET tries = tries + 1, at = ? WHERE id = ? AND at = ?", time.Now().Add(2*time.Minute).UnixMilli(), l.ID, l.At)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		err = m.telegram(ctx, "sendMessage", map[string]any{"chat_id": l.Chat, "text": l.Text}, nil)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var no *refusal
		refused := errors.As(err, &no)
		switch {
		case refused && no.Code == http.StatusForbidden: // the person has blocked the bot
			_, a := m.chats.Exec(ctx, "DELETE FROM {t} WHERE chat = ?", l.Chat)
			_, b := m.letters.Exec(ctx, "DELETE FROM {t} WHERE chat = ?", l.Chat)
			err = errors.Join(a, b)
		case refused && no.Code == http.StatusTooManyRequests:
			_, err = m.letters.Exec(ctx, "UPDATE {t} SET tries = tries - 1, at = ? WHERE id = ?", time.Now().Add(time.Duration(no.After+1)*time.Second).UnixMilli(), l.ID)
		case err != nil && l.Tries < 5 && !(refused && no.Code == http.StatusBadRequest):
			m.config.Logger.Warn("notify-api: Telegram, trying again", "error", err)
			_, err = m.letters.Exec(ctx, "UPDATE {t} SET at = ? WHERE id = ?", time.Now().Add(10*time.Second<<(2*l.Tries)).UnixMilli(), l.ID)
		default:
			if err != nil {
				m.config.Logger.Error("notify-api: message not sent", "topic", l.To, "error", err)
			}
			_, err = m.letters.Exec(ctx, "DELETE FROM {t} WHERE id = ?", l.ID)
		}
		if err != nil {
			return 0, err
		}
	}
	return len(letters), nil
}
