// Demo of notify-api: go run ./example, then open http://127.0.0.1:8104
package main

import (
	"context"
	"database/sql"
	_ "embed"
	"html/template"
	"log"
	"net/http"
	"sync"

	authapi "github.com/SORNISITH/auth-api"
	notifyapi "github.com/SORNISITH/notify-api"
	themeui "github.com/SORNISITH/theme-ui"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

//go:embed index.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

// demoAuth [Private]: everyone is the demo user, never use it in a real app.
type demoAuth struct{}

// CurrentUser [Private]: the demo user.
func (demoAuth) CurrentUser(*gin.Context) (authapi.User, bool) {
	return authapi.User{ID: "demo", Email: "demo@example.com", Username: "demo"}, true
}

// InjectUser [Private]: does nothing.
func (demoAuth) InjectUser() gin.HandlerFunc { return func(*gin.Context) {} }

// RequireAuth [Private]: lets everyone pass.
func (demoAuth) RequireAuth() gin.HandlerFunc { return func(*gin.Context) {} }

// mail [Private]: one message kept by the fake email sender.
type mail struct {
	To    string `json:"to"`
	Title string `json:"title"`
	Text  string `json:"text"`
	Link  string `json:"link"`
}

// check [Private]: stops the demo on a setup error.
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	db, err := sql.Open("sqlite", ":memory:")
	check(err)
	db.SetMaxOpenConns(1)
	var (
		mu     sync.Mutex
		outbox []mail
	)
	r := gin.New()
	check(themeui.New(themeui.Config{Router: r, Pick: func(c *gin.Context) themeui.Theme {
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		return theme
	}}).Init())
	r.GET("/", func(c *gin.Context) {
		if name, set := c.GetQuery("theme"); set {
			if theme, ok := themeui.Find(name); ok {
				c.SetCookie("theme", theme.Name, 0, "/", "", false, true)
			} else {
				c.SetCookie("theme", "", -1, "/", "", false, true)
			}
			c.Redirect(http.StatusSeeOther, "/")
			return
		}
		name, _ := c.Cookie("theme")
		theme, _ := themeui.Find(name)
		c.Header("Content-Type", "text/html; charset=utf-8")
		if err := page.Execute(c.Writer, gin.H{"Themes": themeui.Themes, "Theme": theme}); err != nil {
			log.Print(err)
		}
	})
	notify := notifyapi.New(notifyapi.Config{
		Router: r, Auth: demoAuth{}, DB: db, Dialect: "sqlite", URL: "http://127.0.0.1:8104",
		Admin: func(*gin.Context) {},
		Email: func(_ context.Context, to string, n notifyapi.Note) error {
			mu.Lock()
			outbox = append(outbox, mail{To: to, Title: n.Title, Text: n.Text, Link: n.Link})
			mu.Unlock()
			return nil
		},
	})
	check(notify.Init())
	defer notify.Close()
	ctx := context.Background()
	check(notify.Send(ctx, "user:demo", notifyapi.Note{Title: "Welcome", Text: "This is your first bell message.", Link: "/"}))
	check(notify.Send(ctx, "shop", notifyapi.Note{Title: "New order", Text: "Order #42 was paid."}))
	r.POST("/demo/send", func(c *gin.Context) {
		var in struct {
			To, Title, Text, Link string
		}
		if err := c.ShouldBindJSON(&in); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
			return
		}
		if err := notify.Send(c.Request.Context(), in.To, notifyapi.Note{Title: in.Title, Text: in.Text, Link: in.Link}); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/demo/outbox", func(c *gin.Context) {
		mu.Lock()
		items := append([]mail{}, outbox...)
		mu.Unlock()
		c.JSON(http.StatusOK, items)
	})
	check(r.Run("127.0.0.1:8104"))
}
