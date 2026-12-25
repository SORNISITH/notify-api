package notifyapi

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"

	telegramapi "github.com/SORNISITH/telegram-api"
)

// ErrNoTelegram [Public]: no Token and no Bot.
var ErrNoTelegram = errors.New("notify-api: Telegram is off, set Token or Bot")

// TelegramLink [Public]: returns a link; who opens it and presses Start gets the messages of the topic.
func (m *Module) TelegramLink(ctx context.Context, to string) (string, error) {
	if m.config.Bot == nil {
		return "", ErrNoTelegram
	}
	if to == "" || len(to) > 191 {
		return "", errors.New("notify-api: the topic is required")
	}
	bot, err := m.config.Bot.Name(ctx)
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

// receive [Private]: connects a chat with /start CODE, and removes it with /stop.
func (m *Module) receive(ctx context.Context, in telegramapi.Message) (bool, error) {
	id := in.Chat
	command, code, _ := strings.Cut(in.Text, " ")
	command, _, _ = strings.Cut(command, "@") // "/start@my_bot" in a group
	answer := ""
	switch {
	case command == "/start" && code != "" && !strings.Contains(code, "_"): // "login_..." belongs to phone-api
		// A link works once.
		n, err := m.chats.Exec(ctx, "UPDATE {t} SET chat = ? WHERE code = ? AND chat = 0", id, strings.TrimSpace(code))
		if err != nil {
			return true, err
		}
		if answer = "This link is not valid any more. Open the page and press the button again."; n == 1 {
			answer = "Done. You get the news here. Send /stop to end it."
		}
	case command == "/stop":
		if _, err := m.chats.Exec(ctx, "DELETE FROM {t} WHERE chat = ?", id); err != nil {
			return true, err
		}
		answer = "Stopped."
	default:
		return false, nil
	}
	if err := m.config.Bot.Send(ctx, id, answer); err != nil {
		m.config.Logger.Warn("notify-api: Telegram answer", "error", err)
	}
	return true, nil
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
		err = m.config.Bot.Send(ctx, l.Chat, l.Text)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var no *telegramapi.Error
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
