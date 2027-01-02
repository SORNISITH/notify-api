package notifyapi

import (
	_ "embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

//go:embed web/bell.js
var bell []byte

// mount [Private]: mounts the routes.
func (m *Module) mount() {
	r := m.config.Router.Group(m.config.Prefix)
	r.GET("/bell.js", func(c *gin.Context) {
		c.Header("Cache-Control", "max-age=60, stale-while-revalidate=86400") // the old file at once, the new one next time
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/javascript; charset=utf-8", bell)
	})
	mine := r.Group("", m.config.Auth.RequireAuth())
	mine.GET("", m.handleList)
	mine.POST("/read", m.handleRead)
	mine.POST("/telegram", m.handleConnect)
	mine.DELETE("/telegram", m.handleDisconnect)
	if m.pusher != nil {
		mine.POST("/push", m.handlePush)
		mine.DELETE("/push", m.handleNoPush)
	}
	if m.config.Admin != nil {
		r.POST("/admin/telegram", m.config.Admin, m.handleTopic)
	}
}

// fail [Private]: writes an error to the log and answers 500.
func (m *Module) fail(c *gin.Context, err error) {
	m.config.Logger.Error("notify-api: "+c.Request.Method+" "+c.FullPath(), "error", err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": "something went wrong, try again"})
}

// handleList [Route]: GET /api/notify
func (m *Module) handleList(c *gin.Context) {
	to, ok := m.me(c)
	if !ok {
		return
	}
	notes, unread, err := m.List(c.Request.Context(), to)
	if err != nil {
		m.fail(c, err)
		return
	}
	connected, err := m.Connected(c.Request.Context(), to)
	if err != nil {
		m.fail(c, err)
		return
	}
	telegram, live := "off", ""
	if m.config.Bot != nil {
		telegram = "possible"
		if connected {
			telegram = "connected"
		}
	}
	push := ""
	if m.pusher != nil {
		push = m.pusher.public()
	}
	if m.config.Live != nil {
		live = m.config.LivePath
	}
	c.JSON(http.StatusOK, gin.H{"notes": notes, "unread": unread, "telegram": telegram, "live": live, "push": push, "app": m.pusher != nil && m.pusher.fire != nil})
}

// handleRead [Route]: POST /api/notify/read
func (m *Module) handleRead(c *gin.Context) {
	var in struct{ ID string }
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if to, ok := m.me(c); ok {
		if err := m.MarkRead(c.Request.Context(), to, in.ID); err != nil {
			m.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// link [Private]: answers with a new Telegram link.
func (m *Module) link(c *gin.Context, to string) {
	link, err := m.TelegramLink(c.Request.Context(), to)
	if err != nil {
		m.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"link": link})
}

// handleConnect [Route]: POST /api/notify/telegram
func (m *Module) handleConnect(c *gin.Context) {
	if to, ok := m.me(c); ok {
		m.link(c, to)
	}
}

// handleDisconnect [Route]: DELETE /api/notify/telegram
func (m *Module) handleDisconnect(c *gin.Context) {
	if to, ok := m.me(c); ok {
		if err := m.Disconnect(c.Request.Context(), to); err != nil {
			m.fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// handleTopic [Route]: POST /api/notify/admin/telegram
func (m *Module) handleTopic(c *gin.Context) {
	var in struct{ To string }
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<10)
	if err := c.ShouldBindJSON(&in); err != nil || in.To == "" || len(in.To) > 191 {
		c.JSON(http.StatusBadRequest, gin.H{"error": `send {"to": "shop"}`})
		return
	}
	c.Header("Cache-Control", "no-store")
	m.link(c, in.To)
}
