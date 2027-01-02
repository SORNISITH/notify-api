// <nz-bell lang="en" label="News"></nz-bell>
const API = new URL(".", import.meta.url).pathname.replace(/\/$/, "")
const TEXTS = {"km": {"Good news": "ដំណឹងល្អ", "Please look": "សូមពិនិត្យមើល", "Problem": "មានបញ្ហា", "News": "ដំណឹង", "Mark all as read": "សម្គាល់ថាបានអានទាំងអស់", "Nothing new.": "មិនមានអ្វីថ្មីទេ។", "Stop Telegram": "ឈប់ទទួលតាម Telegram", "Get it on Telegram": "ទទួលតាម Telegram", "No connection, try again.": "គ្មានអ៊ីនធឺណិត សូមព្យាយាមម្ដងទៀត។", "Press Start in Telegram, then you get the news there.": "ចុច Start ក្នុង Telegram បន្ទាប់មកអ្នកនឹងទទួលដំណឹងនៅទីនោះ។", "Notify me on this device": "ជូនដំណឹងលើទូរស័ព្ទនេះ", "Stop on this device": "ឈប់ជូនដំណឹងលើទូរស័ព្ទនេះ", "Allow notifications in the settings of the app or browser.": "អនុញ្ញាតការជូនដំណឹងក្នុងការកំណត់របស់កម្មវិធី ឬកម្មវិធីរុករក។"}, "vi": {"Good news": "Tin tốt", "Please look": "Cần xem", "Problem": "Có vấn đề", "News": "Thông báo", "Mark all as read": "Đánh dấu đã đọc tất cả", "Nothing new.": "Không có gì mới.", "Stop Telegram": "Ngừng nhận qua Telegram", "Get it on Telegram": "Nhận qua Telegram", "No connection, try again.": "Không có kết nối, hãy thử lại.", "Press Start in Telegram, then you get the news there.": "Nhấn Start trong Telegram, sau đó bạn nhận thông báo ở đó.", "Notify me on this device": "Thông báo trên thiết bị này", "Stop on this device": "Tắt thông báo trên thiết bị này", "Allow notifications in the settings of the app or browser.": "Hãy cho phép thông báo trong cài đặt của ứng dụng hoặc trình duyệt."}, "zh": {"Good news": "好消息", "Please look": "请查看", "Problem": "有问题", "News": "通知", "Mark all as read": "全部标为已读", "Nothing new.": "没有新通知。", "Stop Telegram": "停止 Telegram 通知", "Get it on Telegram": "在 Telegram 上接收", "No connection, try again.": "没有网络连接，请重试。", "Press Start in Telegram, then you get the news there.": "在 Telegram 中点击 Start，之后即可在那里收到通知。", "Notify me on this device": "在此设备上通知我", "Stop on this device": "停止在此设备上通知", "Allow notifications in the settings of the app or browser.": "请在应用或浏览器的设置中允许通知。"}}
const SIGNS = { success: "M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M8 12.500l2.700 2.700 5.300-6", warning: "M12 3.500L22 20H2zM12 10v4.500M12 17.300v.1", error: "M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M9 9l6 6M15 9l-6 6" }
const NAMES = { success: "Good news", warning: "Please look", error: "Problem" }, NEWS = "M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18M12 11v5.500M12 7.700v.1"
const css = `
:host{--ink:var(--nz-text,light-dark(#222,#dfe3e8));--paper:var(--nz-panel,light-dark(#fff,#1c2025));--soft:var(--nz-muted,light-dark(#636363,#9ba4ae));--edge:var(--nz-line,light-dark(#c8c8c8,#3d444d));--ring:var(--nz-bad,light-dark(#c0392b,#ff8f82));position:relative;display:inline-block;color:var(--ink);font:1rem/1.45 var(--nz-font,Iosevka,"Iosevka Term",ui-monospace,Menlo,Consolas,"Noto Sans Khmer",monospace)}
*{box-sizing:border-box}[hidden]{display:none!important}button{font:inherit;color:inherit;background:none;border:0;cursor:pointer;padding:0}:focus-visible{outline:.15rem solid;outline-offset:.15rem}
#bell{position:relative;width:2.75rem;height:2.75rem;color:inherit;display:grid;place-items:center}#bell svg{width:1.6rem;height:1.6rem;transform-origin:50% 10%}
#bell b{position:absolute;top:.1rem;right:0;min-width:1.3rem;padding:0 .3rem;border-radius:var(--nz-round,0);background:var(--ring);color:var(--nz-on-primary,light-dark(#fff,#08213a));font-size:.8rem;line-height:1.3rem;text-align:center;font-variant-numeric:tabular-nums}
.ring svg{animation:ring .7s ease-in-out}@keyframes ring{20%{transform:rotate(16deg)}45%{transform:rotate(-13deg)}70%{transform:rotate(8deg)}}@media(prefers-reduced-motion:reduce){.ring svg{animation:none}}
#list{color:var(--ink);font-size:1rem;font-weight:400;position:absolute;right:0;top:calc(100% + .3rem);z-index:50;width:min(24rem,calc(100vw - 1.5rem));max-height:min(34rem,75vh);display:flex;flex-direction:column;background:var(--paper);border:var(--nz-border,1px solid var(--edge));border-radius:var(--nz-round,0);box-shadow:var(--nz-shadow,none)}
header{display:flex;justify-content:space-between;align-items:baseline;padding:.8rem 1rem .5rem}header strong{font-size:1.2rem}header button,footer button{text-decoration:underline;text-underline-offset:.2em;color:var(--soft)}
ul{list-style:none;margin:0;padding:0;overflow-y:auto}li{border-top:1px solid var(--edge)}li a{display:block;padding:.75rem 1.4rem .75rem 2.9rem;color:inherit;text-decoration:none;position:relative;overflow-wrap:anywhere}li a[href]:hover{background:color-mix(in srgb,var(--ink) 6%,transparent)}
li strong{display:block;font-weight:500}li p{margin:0;color:var(--soft);white-space:pre-line}li time{font-size:.875rem;color:var(--soft)}li svg{position:absolute;left:.9rem;top:.85rem;width:1.5rem;height:1.5rem;color:var(--tone)}li{--tone:var(--nz-primary,light-dark(#1f5fa8,#7db4f2))}li.success{--tone:var(--nz-good,light-dark(#1a7f37,#5fd080))}li.warning{--tone:var(--nz-warn,light-dark(#a85b00,#f0b45c))}li.error{--tone:var(--nz-bad,light-dark(#c0392b,#ff8f82))}li a{border-left:.25rem solid var(--tone)}li.success strong,li.warning strong,li.error strong{color:var(--tone)}li.new{background:color-mix(in srgb,var(--tone) 10%,transparent)}li.new strong{font-weight:700}li.new a:before{content:"";position:absolute;right:.6rem;top:1.25rem;width:.5rem;height:.5rem;border-radius:50%;background:var(--tone)}
.empty,footer{padding:.8rem 1rem;margin:0;color:var(--soft)}footer{border-top:1px solid var(--edge)}
@media(max-width:30rem){#list{position:fixed;inset:auto .75rem .75rem;width:auto}}`

customElements.define("nz-bell", class extends HTMLElement {
  connectedCallback() {
    if (this.shadowRoot) return
    this.state = { notes: [], unread: 0, telegram: "off", live: "" }
    const root = this.attachShadow({ mode: "open" })
    root.innerHTML = `<style>${css}</style><button id="bell" aria-expanded="false" aria-controls="list"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true"><path d="M12 3v1.5M5 17.5h14c-1.4-1.5-1.8-3.300-1.800-6.500a5.200 5.200 0 0 0-10.400 0c0 3.200-.4 5-1.800 6.500zM10 20.500h4"/></svg><b hidden></b></button>
<section id="list" hidden><header><strong></strong><button id="all"></button></header><ul></ul><p class="empty"></p><footer><button id="push" hidden></button> <button id="telegram"></button><span></span></footer></section>`
    this.$ = (q) => root.querySelector(q)
    this.$("header strong").textContent = this.t("News")
    this.$("#all").textContent = this.t("Mark all as read")
    this.$("#bell").onclick = () => this.toggle(this.$("#list").hidden)
    this.$("#all").onclick = () => this.read("")
    this.$("#telegram").onclick = () => this.telegram()
    this.$("#push").onclick = () => this.push()
    this.outside = (e) => { if (!e.composedPath().includes(this)) this.toggle(false) }
    this.onkeydown = (e) => { if (e.key == "Escape" && !this.$("#list").hidden) { this.toggle(false); this.$("#bell").focus() } }
    document.addEventListener("click", this.outside)
    this.look = () => { if (!document.hidden) this.load() }
    document.addEventListener("visibilitychange", this.look)
    // A page tells that it saved something: document.dispatchEvent(new Event("nz-saved"))
    this.saved = () => setTimeout(async () => { const last = this.state.notes[0]?.id; await this.load(); if (this.state.notes[0]?.id != last) this.ring() }, 300)
    document.addEventListener("nz-saved", this.saved)
    // A page that has a bell inside <nz-bell> shows it from the start, the last number stays until the new one is here.
    this.hidden = !this.firstElementChild
    if (!this.hidden) try { this.state.unread = +localStorage.nzNews || 0; this.show() } catch {}
    this.load().then(() => {
      if (!this.isConnected || this.hidden) return
      if (!this.state.live) { this.timer = setInterval(this.look, 60000); return }
      this.listen()
      addEventListener("pagehide", this.leave)
      addEventListener("pageshow", this.back)
    })
  }
  // A page that the browser keeps for "Back" must not hold one of its 6 connections.
  leave = () => this.source?.close()
  back = (e) => { if (e.persisted) this.listen() }
  listen() {
    this.source = new EventSource(this.state.live + "?topic=user:me")
    this.source.addEventListener("notify", async () => { await this.load(); this.ring() })
    this.source.addEventListener("ready", () => this.load())
  }
  disconnectedCallback() {
    removeEventListener("pagehide", this.leave)
    removeEventListener("pageshow", this.back)
    this.source?.close()
    clearInterval(this.timer)
    document.removeEventListener("click", this.outside)
    document.removeEventListener("visibilitychange", this.look)
    document.removeEventListener("nz-saved", this.saved)
  }
  // texts: <nz-bell texts='{"News": "ដំណឹង"}'>
  t(text) { try { return JSON.parse(this.getAttribute("texts") || "{}")[text] || TEXTS[this.lang]?.[text] || text } catch { return text } }
  async api(method, path, body) {
    const r = await fetch(API + path, { method, headers: { "Content-Type": "application/json", Accept: "application/json" }, body: body && JSON.stringify(body) })
    if (!r.ok) throw Object.assign(new Error(), { status: r.status })
    return r.status == 204 ? null : r.json()
  }
  async load() {
    try { this.state = await this.api("GET", ""); this.hidden = false; this.signed(true); this.device(); try { localStorage.nzNews = this.state.unread } catch {} } catch (error) { if (error.status == 401) { this.hidden = true; this.signed(false); this.forget() } return }
    this.show()
  }
  ring() { const b = this.$("#bell"); b.classList.remove("ring"); void b.offsetWidth; b.classList.add("ring") }
  // The menu of the page hears who is here: document.addEventListener("nz-signed", (e) => e.detail)
  signed(detail) { this.dispatchEvent(new CustomEvent("nz-signed", { detail, bubbles: true, composed: true })) }

  toggle(open) { this.$("#list").hidden = !open; this.$("#bell").setAttribute("aria-expanded", open) }
  show() {
    const { notes, unread, telegram } = this.state, lang = this.lang || undefined
    this.$("#bell").setAttribute("aria-label", this.t("News") + (unread ? ", " + unread : ""))
    this.$("#bell b").hidden = !unread
    this.$("#bell b").textContent = unread > 49 ? "50+" : unread
    this.$("#all").hidden = !unread
    this.$(".empty").hidden = notes.length > 0
    this.$(".empty").textContent = this.t("Nothing new.")
    this.$("#telegram").hidden = telegram == "off"
    this.$("footer").hidden = telegram == "off" && this.$("#push").hidden
    this.$("footer span").textContent = ""
    this.$("#telegram").textContent = this.t(telegram == "connected" ? "Stop Telegram" : "Get it on Telegram")
    this.$("ul").replaceChildren(...notes.map((n) => {
      const li = document.createElement("li"), a = document.createElement("a"), title = document.createElement("strong"), text = document.createElement("p"), time = document.createElement("time")
      if (!n.read) li.classList.add("new")
      const kind = SIGNS[n.kind] ? n.kind : "", sign = document.createElement("template")
      if (kind) li.classList.add(kind)
      sign.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" role="img"><path d="${SIGNS[kind] || NEWS}"/></svg>`
      sign.content.firstChild.setAttribute("aria-label", this.t(NAMES[kind] || "News"))
      if (n.link) a.href = n.link
      title.textContent = n.title; text.textContent = n.text; text.hidden = !n.text
      time.dateTime = new Date(n.created_at).toISOString()
      time.textContent = new Date(n.created_at).toLocaleString(lang, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
      a.append(sign.content, title, text, time)
      a.onclick = () => { if (!n.read) this.read(n.id) }
      li.append(a)
      return li
    }))
  }
  async read(id) {
    try { await fetch(API + "/read", { method: "POST", keepalive: true, headers: { "Content-Type": "application/json" }, body: JSON.stringify({ id }) }); await this.load() } catch { this.$("footer").hidden = false; this.$("footer span").textContent = this.t("No connection, try again.") }
  }
  // native: the messages of an iOS or Android app made with Capacitor and @capacitor-firebase/messaging.
  get native() { return globalThis.Capacitor?.isNativePlatform?.() ? Capacitor.Plugins.FirebaseMessaging : null }
  async worker() { return "PushManager" in globalThis && navigator.serviceWorker?.controller ? navigator.serviceWorker.ready : null }
  // device: shows the button when this device can get messages, and if it gets them.
  async device() {
    if (this.asked) return
    this.asked = true
    try {
      if (this.native ? !this.state.app : !this.state.push) return
      if (this.native) {
        this.on = localStorage.nzPush == "1" && (await this.native.checkPermissions()).receive == "granted"
        this.native.addListener("notificationActionPerformed", (e) => { const link = e.notification?.data?.link; if (/^\/(?!\/)/.test(link || "")) location.href = link })
        if (this.on) await this.keep()
      } else {
        const worker = await this.worker()
        if (!worker) { this.asked = false; return }
        this.on = !!await worker.pushManager.getSubscription() && Notification.permission == "granted"
        if (this.on && localStorage.nzPush != this.state.push) await this.keep()
      }
    } catch { return }
    this.button()
  }
  button() { const b = this.$("#push"); b.hidden = false; b.textContent = this.t(this.on ? "Stop on this device" : "Notify me on this device"); this.$("footer").hidden = false }
  // keep: saves this device for the signed-in person.
  async keep() {
    if (this.native) { await this.api("POST", "/push", { app: (await this.native.getToken()).token }); localStorage.nzPush = "1"; return }
    const manager = (await this.worker()).pushManager, key = Uint8Array.from(atob(this.state.push.replaceAll("-", "+").replaceAll("_", "/")), (c) => c.charCodeAt(0))
    let one = await manager.getSubscription()
    if (one && localStorage.nzPush != this.state.push) { await one.unsubscribe(); one = null } // made with another key or for another person
    await this.api("POST", "/push", (one || await manager.subscribe({ userVisibleOnly: true, applicationServerKey: key })).toJSON())
    localStorage.nzPush = this.state.push
  }
  // forget: nobody is signed in, so this device shows nothing any more.
  async forget() {
    try {
      delete localStorage.nzNews
      if (!localStorage.nzPush) return
      delete localStorage.nzPush
      if (this.native) await this.native.deleteToken()
      else await (await (await navigator.serviceWorker?.ready)?.pushManager.getSubscription())?.unsubscribe()
    } catch {}
  }
  async push() {
    const b = this.$("#push"); b.disabled = true; this.$("footer span").textContent = ""
    try {
      if (this.on) {
        const body = this.native ? { app: (await this.native.getToken()).token } : (await (await this.worker()).pushManager.getSubscription())?.toJSON()
        if (body) await this.api("DELETE", "/push", body)
        await this.forget(); this.on = false
      } else {
        const answer = this.native ? (await this.native.requestPermissions()).receive : await Notification.requestPermission()
        if (answer != "granted") { this.$("footer span").textContent = " " + this.t("Allow notifications in the settings of the app or browser."); return }
        await this.keep(); this.on = true
      }
      this.button()
    } catch { this.$("footer span").textContent = " " + this.t("No connection, try again.") } finally { b.disabled = false }
  }
  async telegram() {
    try {
      if (this.state.telegram == "connected") { await this.api("DELETE", "/telegram"); return this.load() }
      const tab = open("", "_blank")
      try { const { link } = await this.api("POST", "/telegram"); if (tab) tab.location = link; else location.href = link } catch (error) { tab?.close(); throw error }
      this.$("footer span").textContent = " " + this.t("Press Start in Telegram, then you get the news there.")
    } catch { this.$("footer span").textContent = " " + this.t("No connection, try again.") }
  }
})
