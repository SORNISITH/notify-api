# notify-api: Bell, Telegram and email

**[Example](https://sornisith.github.io/example/notify-api)**

One call sends a message to the bell on your page, to Telegram and to email. Customers without an account can get news on Telegram too. Messages for Telegram wait in the database and are tried again after an error. Works with SQLite, PostgreSQL and MySQL.

![Bell with messages](screenshot.png)

## Configuration

```go
notify := notifyapi.New(notifyapi.Config{
	Router: r, Auth: auth, DB: db.DB, Dialect: string(db.Dialect), Admin: perms.Require("notify", "manage"),
	URL: "https://app.example.com", Token: os.Getenv("TELEGRAM_TOKEN"), Live: live.Publish,
})
err := notify.Init()
defer notify.Close()

err = notify.Send(ctx, "user:"+user.ID, notifyapi.Note{Title: "Your order is ready", Text: "Open until 18:00", Link: "/shop/orders/12"})
```

```html
<script type="module" src="/api/notify/bell.js"></script>
<nz-bell lang="km"></nz-bell> <!-- en, km, vi, zh; other words: texts='{"News": "ដំណឹង"}' -->
```

### Config

| Field | Type | Default |
| --- | --- | --- |
| `DB` | `*sql.DB` | required |
| `Router` | `gin.IRouter` | none = no routes |
| `Auth` | `authapi.Authenticator` | required with `Router` |
| `URL` | `string` | required with `Token` or `Bot`: address of your app |
| `Token` | `string` | none = no Telegram; from [@BotFather](https://t.me/BotFather) |
| `Bot` | `*telegramapi.Module` | none; instead of `Token`, the same bot as `phone-api` |
| `Dialect` | `string` | `"sqlite"`, `"postgres"`, `"mysql"` |
| `TablePrefix` | `string` | `"nz_notify_"` |
| `Prefix` | `string` | `"/api/notify"` |
| `API` | `string` | `"https://api.telegram.org"` |
| `Live` | `func(topic, event string, value any) error` | none = the bell looks every minute |
| `LivePath` | `string` | `"/api/live"` |
| `PushKey` | `[]byte` | none; 32 secret bytes that never change: button "Notify me on this device" in the bell, messages on the lock screen of browsers and installed web apps; needs a service worker with `push` (`storefront-ui` has it) and https |
| `Firebase` | `[]byte` | none; JSON of a Firebase service account: the same for an iOS or Android app made with Capacitor and `@capacitor-firebase/messaging`; needs `PushKey` |
| `Email` | `func(ctx, to string, n Note) error` | none; runs when `to` has no Telegram |
| `Admin` | `gin.HandlerFunc` | none = no Telegram link for the shop |
| `Logger` | `*slog.Logger` | `slog.Default()` |

| Environment | Field |
| --- | --- |
| `TELEGRAM_TOKEN` | `Token` |
| `PUBLIC_URL` | `URL` |

## Custom

Colors of the bell: `notifyapi.Success` green, `Warning` orange, `Failure` red, `""` blue.

```go
err = notify.Send(ctx, "user:"+id, notifyapi.Note{Title: "Your shop is open", Kind: notifyapi.Success, Link: "/sell"})
```

```go
// news of a repair for a customer without an account
repairapi.Config{
	OnChange: func(ctx context.Context, t repairapi.Ticket) {
		_ = notify.Send(ctx, "repair:"+t.Code, notifyapi.Note{Title: t.Product + ": " + t.Status, Text: t.Message, Link: "/repair"})
	},
	Links: func(ctx context.Context, t repairapi.Ticket) []repairapi.Link {
		link, err := notify.TelegramLink(ctx, "repair:"+t.Code)
		if err != nil {
			return nil
		}
		return []repairapi.Link{{Text: "News on Telegram", URL: link}}
	},
}

// email
notifyapi.Config{Email: func(ctx context.Context, to string, n notifyapi.Note) error {
	id, isUser := strings.CutPrefix(to, "user:")
	if !isUser {
		return nil
	}
	return jobs.Add(ctx, "mail", mailapi.Message{To: emailOf(ctx, id), Subject: n.Title, Text: n.Text})
}}

jobs.Every("clean news", 24*time.Hour, func(ctx context.Context) error { _, err := notify.Clean(ctx, 90*24*time.Hour); return err })
authapi.Config{OnDelete: func(ctx context.Context, user authapi.User) error { return notify.Forget(ctx, "user:"+user.ID) }}
```

## Theme

Colors, font, gap, corners, borders and shadows come from [theme-ui](https://github.com/SORNISITH/theme-ui). Without it: the default look, light or dark.

```go
themeui.New(themeui.Config{Router: router, Theme: themeui.Nord}).Init() // all UI modules
```

## API

- `notifyapi.New(config Config) *Module`, `(m *Module) Init() error`, `Close()`, `ConfigFromEnv() Config`
- `Send(ctx, to, Note) error`: `to` is `"user:ID"` or your own topic: `"shop"`, `"repair:K7QF-29XM"`
- `Note{Quiet: true}`: only the bell, and it replaces the last one with the same `Title` and `Link`
- `document.dispatchEvent(new Event("nz-saved"))`: the bell looks at once
- `document.addEventListener("nz-signed", (e) => e.detail)`: the bell tells the page if somebody is signed in
- `TelegramLink(ctx, to) (string, error)`, `Connected(ctx, to) (bool, error)`, `Disconnect(ctx, to) error`
- `List(ctx, to) ([]Note, unread int, err error)`, `MarkRead(ctx, to, id) error`
- `Forget(ctx, to) error`, `Clean(ctx, age) (int64, error)`

## Endpoints

| Method | Path | Returns |
| --- | --- | --- |
| `GET` | `/api/notify` | `{"notes": [], "unread": 0, "telegram": "possible", "live": "/api/live"}` |
| `POST` | `/api/notify/read` `{"id": ""}` | `204`; `""` = all |
| `POST` | `/api/notify/telegram` | `{"link": "https://t.me/..."}` |
| `DELETE` | `/api/notify/telegram` | `204` |
| `POST` `DELETE` | `/api/notify/push` `{"endpoint": "", "keys": {}}` or `{"app": "TOKEN"}` | `204`; this device gets messages, or no more; 10 devices for each person |
| `POST` | `/api/notify/admin/telegram` `{"to": "shop"}` | link for the phone or group of the shop |
| `GET` | `/api/notify/bell.js` | the bell |

## Limits

- Only `"user:ID"` has a bell. Other topics go to Telegram and email.
- A Telegram link works once. The person presses Start, and `/stop` ends it.
- One bot for alerts and login: use `Bot` with [telegram-api](https://github.com/SORNISITH/telegram-api). Many servers: one of them listens.
