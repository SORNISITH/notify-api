package notifyapi

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/SORNISITH/db-connector"
	"github.com/gin-gonic/gin"
)

// The example of RFC 8291.
func TestEncrypt(t *testing.T) {
	raw, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	own, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	got, err := encrypt([]byte("When I grow up, I want to be a watermelon"), "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "BTBZMqHH6r4Tts7J_aSIgg", own, salt)
	if want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"; err != nil || b64.EncodeToString(got) != want {
		t.Errorf("%v\n%s\n%s", err, b64.EncodeToString(got), want)
	}
}

func TestPush(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/a.db?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	browser, app, gone := make(chan *http.Request, 9), make(chan string, 9), false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/token":
			_, _ = w.Write([]byte(`{"access_token":"secret","expires_in":3600}`))
		case strings.HasSuffix(r.URL.Path, "messages:send"):
			app <- r.Header.Get("Authorization") + string(body)
		case gone:
			w.WriteHeader(http.StatusGone)
		default:
			browser <- r
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer server.Close()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	account, _ := json.Marshal(map[string]string{"project_id": "shop", "client_email": "a@example.com", "token_uri": server.URL + "/token", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	r := gin.New()
	m := New(Config{Router: r, Auth: testAuth{}, DB: db, URL: "https://app.example.com", PushKey: make([]byte, 32), Firebase: account})
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	m.pusher.client, m.pusher.fire.api = server.Client(), server.URL
	do := func(user, method, body string, status int) {
		t.Helper()
		q, w := httptest.NewRequest(method, "/api/notify/push", strings.NewReader(body)), httptest.NewRecorder()
		q.Header.Set("X-User", user)
		if r.ServeHTTP(w, q); w.Code != status {
			t.Fatalf("%s %s: %d %s", method, body, w.Code, w.Body)
		}
	}
	sub := func(address string) string {
		return `{"endpoint":"` + address + `","keys":{"p256dh":"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4","auth":"BTBZMqHH6r4Tts7J_aSIgg"}}`
	}
	for _, wrong := range []string{"http://fcm.googleapis.com/x", "https://127.0.0.1/x", "https://evil.example/fcm.googleapis.com", "https://fcm.googleapis.com:99/x", "https://fcm.googleapis.com@evil.example/", "https://x.push.apple.com.evil.example/"} {
		do("ann", "POST", sub(wrong), 400)
	}
	do("ann", "POST", `{"endpoint":"https://fcm.googleapis.com/x","keys":{"p256dh":"x","auth":"y"}}`, 400)
	do("ann", "POST", sub("https://fcm.googleapis.com/fcm/send/1"), 204)
	m.pusher.hosts = []string{strings.TrimPrefix(server.URL, "https://")}
	do("", "POST", sub(server.URL), 401)
	if _, err := m.devices.Exec(t.Context(), "UPDATE {t} SET address = ? WHERE topic = ?", server.URL+"/send", "user:ann"); err != nil {
		t.Fatal(err)
	}
	do("bob", "POST", `{"app":"phone"}`, 204)
	do("ann", "POST", `{"app":"phone"}`, 204) // the phone has another account now
	send := func(to string) {
		t.Helper()
		if err := m.Send(t.Context(), to, Note{Title: "New order", Link: "/shop"}); err != nil {
			t.Fatal(err)
		}
		m.busy.Wait()
	}
	send("user:bob")
	if len(app)+len(browser) != 0 {
		t.Error("the old account gets messages")
	}
	send("user:ann")
	if len(browser) != 1 || len(app) != 1 {
		t.Fatal("not sent: ", len(browser), len(app))
	}
	if q := <-browser; !strings.HasPrefix(q.Header.Get("Authorization"), "vapid t=") || q.Header.Get("Content-Encoding") != "aes128gcm" {
		t.Error(q.Header)
	}
	if got := <-app; !strings.HasPrefix(got, "Bearer secret") || !strings.Contains(got, `"link":"/shop"`) {
		t.Error(got)
	}
	do("bob", "DELETE", `{"app":"phone"}`, 204) // not the phone of bob
	gone = true
	send("user:ann")
	gone = false
	send("user:ann")
	if len(browser) != 0 || len(app) != 2 {
		t.Error("a closed browser stays, or bob stopped the phone of ann: ", len(browser), len(app))
	}
	if err := m.Forget(t.Context(), "user:ann"); err != nil {
		t.Fatal(err)
	}
	if left, err := m.devices.Find(t.Context(), ""); err != nil || len(left) != 0 {
		t.Error(left, err)
	}
}
