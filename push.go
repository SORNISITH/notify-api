package notifyapi

import (
	"bytes"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// device [Private]: a browser or an app that shows messages on the lock screen.
type device struct {
	ID        string `db:"id,key,size=64"` // hash of Address
	To        string `db:"topic,size=191,index"`
	App       bool   `db:"app"` // true -> Address is a token of Firebase, false -> an address of the browser
	Address   string `db:"address,size=2000"`
	Key       string `db:"p256dh,size=100"`
	Secret    string `db:"auth,size=50"`
	CreatedAt int64  `db:"created_at,index"`
}

// maxDevices [Private]: devices of one person, the newest stay.
const maxDevices = 10

var b64 = base64.RawURLEncoding

// pusher [Private]: sends to browsers and, with Config.Firebase, to apps.
type pusher struct {
	key    *ecdsa.PrivateKey
	client *http.Client
	slots  chan struct{} // requests at the same time
	hosts  []string      // where browsers get their messages
	fire   *firebase
}

// firebase [Private]: the service account of a Firebase project, and its token for an hour.
type firebase struct {
	Project string `json:"project_id"`
	Email   string `json:"client_email"`
	PEM     string `json:"private_key"`
	TokenAt string `json:"token_uri"`
	api     string
	key     *rsa.PrivateKey
	mu      sync.Mutex
	token   string
	until   time.Time
}

// newPusher [Private]: makes the key of the browser messages from Config.PushKey, and reads Config.Firebase.
func newPusher(config Config) (*pusher, error) {
	p := &pusher{slots: make(chan struct{}, 16), hosts: []string{"fcm.googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"},
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if len(config.PushKey) < 32 {
		return nil, errors.New("notify-api: PushKey needs 32 bytes or more")
	}
	for i := 0; p.key == nil && i < 8; i++ { // almost every number is a key
		raw, err := hkdf.Key(sha256.New, config.PushKey, nil, fmt.Sprint("notify-api push ", i), 32)
		if err != nil {
			return nil, err
		}
		p.key, _ = ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	}
	if p.key == nil {
		return nil, errors.New("notify-api: PushKey does not work, use another one")
	}
	if len(config.Firebase) == 0 {
		return p, nil
	}
	f := &firebase{api: "https://fcm.googleapis.com"}
	if err := json.Unmarshal(config.Firebase, f); err != nil {
		return nil, errors.New("notify-api: Firebase is not the JSON file of a service account")
	}
	block, _ := pem.Decode([]byte(f.PEM))
	if block == nil || f.Project == "" || f.Email == "" || f.TokenAt == "" {
		return nil, errors.New("notify-api: Firebase is not the JSON file of a service account")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	key, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, errors.New("notify-api: the private_key of Firebase cannot be read")
	}
	f.key, p.fire = key, f
	return p, nil
}

// public [Private]: the key for pushManager.subscribe.
func (p *pusher) public() string {
	raw, _ := p.key.PublicKey.Bytes()
	return b64.EncodeToString(raw)
}

// known [Private]: tells if this is an address of a browser maker, never one of your own network.
func (p *pusher) known(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	for _, host := range p.hosts {
		if u.Host == host || strings.HasPrefix(host, ".") && strings.HasSuffix(u.Host, host) {
			return true
		}
	}
	return false
}

// encrypt [Private]: makes the body of a browser message, RFC 8291.
func encrypt(text []byte, theirKey, secret string, own *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	raw, err := b64.DecodeString(strings.TrimRight(theirKey, "="))
	if err != nil {
		return nil, err
	}
	auth, err := b64.DecodeString(strings.TrimRight(secret, "="))
	if err != nil || len(auth) != 16 {
		return nil, errors.New("wrong auth")
	}
	to, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, err
	}
	shared, err := own.ECDH(to)
	if err != nil {
		return nil, err
	}
	from := own.PublicKey().Bytes()
	first, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(raw)+string(from), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, first, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, first, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	head := binary.BigEndian.AppendUint32(append([]byte{}, salt...), 4096)
	head = append(append(head, byte(len(from))), from...)
	return box.Seal(head, nonce, append(append([]byte{}, text...), 2), nil), nil
}

// signed [Private]: makes a JWT.
func signed(kind string, claims map[string]any, sign func(sum []byte) ([]byte, error)) (string, error) {
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	text := b64.EncodeToString([]byte(`{"alg":"`+kind+`","typ":"JWT"}`)) + "." + b64.EncodeToString(body)
	sum := sha256.Sum256([]byte(text))
	mark, err := sign(sum[:])
	return text + "." + b64.EncodeToString(mark), err
}

// send [Private]: sends one message; gone = the device does not want it any more.
func (p *pusher) send(ctx context.Context, d device, n Note, contact string) (gone bool, err error) {
	if d.App {
		return p.fire.send(ctx, p.client, d.Address, n)
	}
	text, err := json.Marshal(map[string]string{"id": n.ID, "title": n.Title, "text": string([]rune(n.Text)[:min(len([]rune(n.Text)), 500)]), "link": n.Link})
	if err != nil {
		return false, err
	}
	own, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return false, err
	}
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	body, err := encrypt(text, d.Key, d.Secret, own, salt)
	if err != nil {
		return true, err
	}
	u, err := url.Parse(d.Address)
	if err != nil {
		return true, err
	}
	token, err := signed("ES256", map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": contact}, func(sum []byte) ([]byte, error) {
		r, s, err := ecdsa.Sign(rand.Reader, p.key, sum)
		if err != nil {
			return nil, err
		}
		mark := make([]byte, 64)
		r.FillBytes(mark[:32])
		s.FillBytes(mark[32:])
		return mark, nil
	})
	if err != nil {
		return false, err
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Address, bytes.NewReader(body))
	if err != nil {
		return true, err
	}
	q.Header.Set("Content-Encoding", "aes128gcm")
	q.Header.Set("TTL", "86400")
	q.Header.Set("Urgency", "high")
	q.Header.Set("Authorization", "vapid t="+token+", k="+p.public())
	r, err := p.client.Do(q)
	if err != nil {
		return false, err
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode < 300:
		return false, nil
	case r.StatusCode == http.StatusNotFound || r.StatusCode == http.StatusGone || r.StatusCode == http.StatusForbidden:
		return true, nil
	}
	return false, fmt.Errorf("push service answers %d", r.StatusCode)
}

// bearer [Private]: the token for Firebase, a new one each hour.
func (f *firebase) bearer(ctx context.Context, client *http.Client) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.until) {
		return f.token, nil
	}
	now := time.Now()
	ask, err := signed("RS256", map[string]any{"iss": f.Email, "scope": "https://www.googleapis.com/auth/firebase.messaging", "aud": f.TokenAt, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}, func(sum []byte) ([]byte, error) {
		return rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum)
	})
	if err != nil {
		return "", err
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, f.TokenAt, strings.NewReader(url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {ask}}.Encode()))
	if err != nil {
		return "", err
	}
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r, err := client.Do(q)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	var out struct {
		Token string `json:"access_token"`
		Lives int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&out); err != nil || out.Token == "" {
		return "", fmt.Errorf("Firebase gives no token, answer %d", r.StatusCode)
	}
	f.token, f.until = out.Token, now.Add(time.Duration(out.Lives)*time.Second-time.Minute)
	return f.token, nil
}

// send [Private]: sends one message to an app.
func (f *firebase) send(ctx context.Context, client *http.Client, to string, n Note) (gone bool, err error) {
	if f == nil { // Firebase was switched off
		return false, nil
	}
	token, err := f.bearer(ctx, client)
	if err != nil {
		return false, err
	}
	body, err := json.Marshal(map[string]any{"message": map[string]any{"token": to, "notification": map[string]string{"title": n.Title, "body": n.Text}, "data": map[string]string{"link": n.Link},
		"android": map[string]string{"priority": "HIGH"}, "apns": map[string]any{"payload": map[string]any{"aps": map[string]string{"sound": "default"}}}}})
	if err != nil {
		return false, err
	}
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, f.api+"/v1/projects/"+url.PathEscape(f.Project)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	q.Header.Set("Authorization", "Bearer "+token)
	q.Header.Set("Content-Type", "application/json")
	r, err := client.Do(q)
	if err != nil {
		return false, err
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotFound {
		return true, nil
	}
	if r.StatusCode >= 300 {
		return false, fmt.Errorf("Firebase answers %d", r.StatusCode)
	}
	return false, nil
}

// push [Private]: sends a message to all devices of a topic, in the background.
// shortcut: no second try, the bell has the message too; save it like a Telegram letter for more.
func (m *Module) push(ctx context.Context, n Note) error {
	if m.pusher == nil || n.Quiet {
		return nil
	}
	devices, err := m.devices.Find(ctx, "WHERE topic = ?", n.To)
	if err != nil {
		return err
	}
	for _, d := range devices {
		m.busy.Go(func() {
			m.pusher.slots <- struct{}{}
			defer func() { <-m.pusher.slots }()
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			gone, err := m.pusher.send(ctx, d, n, m.config.URL)
			if gone {
				_, err = m.devices.Exec(ctx, "DELETE FROM {t} WHERE id = ?", d.ID)
			}
			if err != nil {
				m.config.Logger.Warn("notify-api: message to a device", "error", err)
			}
		})
	}
	return nil
}

// wish [Private]: the body of the push routes: a subscription of the browser, or {"app": "token of Firebase"}.
type wish struct {
	Endpoint string
	App      string
	Keys     struct{ P256dh, Auth string }
}

// device [Private]: reads a wish of the signed-in user, or answers 400.
func (m *Module) device(c *gin.Context) (device, bool) {
	var in wish
	to, ok := m.me(c)
	if !ok {
		return device{}, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<13)
	if err := c.ShouldBindJSON(&in); err != nil || in.Endpoint == "" && in.App == "" || len(in.Endpoint) > 2000 || len(in.App) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return device{}, false
	}
	d := device{To: to, App: in.App != "", Address: in.Endpoint + in.App, Key: in.Keys.P256dh, Secret: in.Keys.Auth, CreatedAt: time.Now().UnixMilli()}
	sum := sha256.Sum256([]byte(d.Address))
	d.ID = hex.EncodeToString(sum[:])
	return d, true
}

// handlePush [Route]: POST /api/notify/push, a PushSubscription of the browser or {"app": "token of Firebase"}
func (m *Module) handlePush(c *gin.Context) {
	d, ok := m.device(c)
	if !ok {
		return
	}
	if d.App && m.pusher.fire == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "messages to apps are off"})
		return
	}
	if !d.App {
		own, err := ecdh.P256().GenerateKey(rand.Reader)
		if err == nil {
			_, err = encrypt(nil, d.Key, d.Secret, own, make([]byte, 16))
		}
		if err != nil || !m.pusher.known(d.Address) || len(d.Key) > 100 || len(d.Secret) > 50 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "this browser is not known"})
			return
		}
	}
	ctx := c.Request.Context()
	// The same phone with another account belongs to the new account.
	if _, err := m.devices.Exec(ctx, "DELETE FROM {t} WHERE id = ?", d.ID); err != nil {
		m.fail(c, err)
		return
	}
	if err := m.devices.Insert(ctx, d); err != nil {
		m.fail(c, err)
		return
	}
	all, err := m.devices.Find(ctx, "WHERE topic = ? ORDER BY created_at DESC, id", d.To)
	for _, old := range all[min(len(all), maxDevices):] {
		_, failed := m.devices.Exec(ctx, "DELETE FROM {t} WHERE id = ?", old.ID)
		err = errors.Join(err, failed)
	}
	if err != nil {
		m.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// handleNoPush [Route]: DELETE /api/notify/push, the same body
func (m *Module) handleNoPush(c *gin.Context) {
	if d, ok := m.device(c); ok {
		if _, err := m.devices.Exec(c.Request.Context(), "DELETE FROM {t} WHERE id = ? AND topic = ?", d.ID, d.To); err != nil {
			m.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}
