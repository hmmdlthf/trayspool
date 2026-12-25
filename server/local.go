// Package server is the bridge's local WebSocket route: the loopback endpoint websites connect to.
// It is the security boundary: a site the user has not allowed gets nothing, not even the version.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hmmdlthf/trayspool/models"
	"github.com/hmmdlthf/trayspool/protocol"
	"github.com/hmmdlthf/trayspool/queue"
	"github.com/hmmdlthf/trayspool/store"
)

const (
	// DefaultAskTimeout is how long the user has to answer "Allow this site?".
	DefaultAskTimeout = 60 * time.Second
	// DefaultAskCooldown is how long a site whose prompt timed out or failed is refused without
	// a new prompt.
	DefaultAskCooldown = 30 * time.Second

	maxMessage = 10 << 20 // bytes per incoming message
	sendBuffer = 64       // outgoing messages queued per connection before it is dropped
	writeWait  = 10 * time.Second
	// lingerTime bounds how long an oversized message is discarded off the socket after the
	// 1009 close, so the sender finishes writing and can read the close frame.
	lingerTime = 2 * time.Second
)

// RendererUserAgentToken is in the User-Agent of the app's own HTML renderer (WebView2). A page
// being printed must never reach the bridge, so a request carrying it is refused.
const RendererUserAgentToken = "TraySpoolRenderer/1"

// Error codes sent in protocol.Error.
const (
	CodeBadRequest    = "bad_request"
	CodeQueueError    = "queue_error"
	CodePrintersError = "printers_error"
	CodeSetupError    = "setup_error"
)

// Approver asks the user whether a site may use the bridge.
type Approver interface {
	Ask(ctx context.Context, origin string) (store.Decision, error)
}

// Local serves the local WebSocket route.
type Local struct {
	Store         *store.Store
	Queue         *queue.Queue
	Printers      func() ([]protocol.PrinterInfo, error)
	Setup         func(protocol.PrinterSetup) error                      // nil: printer.setup is refused
	Preview       func(protocol.Preview) (protocol.PreviewResult, error) // nil: previews fail
	Approver      Approver
	BridgeVersion string
	AskTimeout    time.Duration // DefaultAskTimeout when zero
	AskCooldown   time.Duration // DefaultAskCooldown when zero

	mu       sync.Mutex
	conns    map[string]map[*conn]struct{} // open connections by normalised origin
	asks     map[string]*pendingAsk        // approval prompts in progress by normalised origin (at most one)
	cooldown map[string]time.Time          // origins refused without a prompt until the time given
}

type conn struct {
	ws     *websocket.Conn
	send   chan []byte // written only under Local.mu while !closed; drained by writeLoop
	closed bool        // guarded by Local.mu
}

type pendingAsk struct {
	done     chan struct{} // closed when decision and err are set
	decision store.Decision
	err      error
}

var upgrader = websocket.Upgrader{
	// The origin is checked against the user's decisions before Upgrade is called.
	CheckOrigin: func(*http.Request) bool { return true },
}

// Handler returns the HTTP handler for the route.
func (l *Local) Handler() http.Handler { return http.HandlerFunc(l.serve) }

func forbid(w http.ResponseWriter) { http.Error(w, "forbidden", http.StatusForbidden) }

// fromThisPC reports whether r is addressed to this bridge by a loopback name (127.0.0.1, [::1]
// or localhost, with the port it arrived on) and does not come from the app's HTML renderer. A
// page that reached the bridge through another name (DNS rebinding, localtest.me) is refused.
func fromThisPC(r *http.Request) bool {
	if strings.Contains(r.Header.Get("User-Agent"), RendererUserAgentToken) {
		return false
	}
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil { // no port: the scheme's default
		host, port = r.Host, "80"
		if r.TLS != nil {
			port = "443"
		}
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
	default:
		return false
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	_, localPort, err := net.SplitHostPort(local.String())
	if err != nil {
		return false
	}
	p, err := strconv.Atoi(port)
	return err == nil && strconv.Itoa(p) == localPort
}

// rendererOrigin reports whether origin is a page of the app's HTML renderer (served from a
// .invalid host, such as https://trayspool-page.invalid), which may never use the bridge.
func rendererOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return h == "invalid" || strings.HasSuffix(h, ".invalid")
}

func (l *Local) serve(w http.ResponseWriter, r *http.Request) {
	if !fromThisPC(r) {
		forbid(w)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) { // never prompt the user for a request that cannot connect
		http.Error(w, "websocket upgrade required", http.StatusBadRequest)
		return
	}
	raw := r.Header.Get("Origin")
	if raw == "" {
		forbid(w)
		return
	}
	site := l.Store.Site(raw)
	if site.Origin == "" { // the store could not parse it
		forbid(w)
		return
	}
	origin := site.Origin
	if rendererOrigin(origin) { // never asked about, whatever is stored
		forbid(w)
		return
	}
	switch site.Decision {
	case store.Allowed:
	case store.Blocked:
		forbid(w)
		return
	default:
		d, err := l.decide(r.Context(), origin)
		if err != nil || d != store.Allowed {
			forbid(w)
			return
		}
	}

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has already replied
	}
	l.run(ws, origin)
}

// decide waits for the user's answer about origin. Connections from the same origin share one
// prompt; a later connection that arrives after the answer was stored reads it from the store.
// Only one prompt is shown at a time: while another site's prompt is open, the origin is refused
// without asking. So is an origin whose last prompt timed out or failed, for AskCooldown.
func (l *Local) decide(ctx context.Context, origin string) (store.Decision, error) {
	l.mu.Lock()
	p, ok := l.asks[origin]
	if !ok {
		if d := l.Store.Site(origin).Decision; d == store.Allowed || d == store.Blocked {
			l.mu.Unlock()
			return d, nil
		}
		now := time.Now()
		for o, until := range l.cooldown {
			if !now.Before(until) {
				delete(l.cooldown, o)
			}
		}
		if _, ok := l.cooldown[origin]; ok {
			l.mu.Unlock()
			return store.Unknown, fmt.Errorf("server: %s was asked about recently", origin)
		}
		if len(l.asks) > 0 {
			l.mu.Unlock()
			return store.Unknown, fmt.Errorf("server: another site's prompt is open")
		}
		p = &pendingAsk{done: make(chan struct{})}
		if l.asks == nil {
			l.asks = map[string]*pendingAsk{}
		}
		l.asks[origin] = p
		go l.ask(origin, p)
	}
	l.mu.Unlock()

	select {
	case <-p.done:
		return p.decision, p.err
	case <-ctx.Done():
		return store.Unknown, ctx.Err()
	}
}

// ask runs one approval prompt. An Allowed or Blocked answer is stored; a timeout, an error or
// any other answer stores nothing, so the site can ask again later (after AskCooldown if the
// prompt timed out or failed).
func (l *Local) ask(origin string, p *pendingAsk) {
	defer func() {
		l.mu.Lock()
		delete(l.asks, origin)
		if p.err != nil {
			cool := l.AskCooldown
			if cool <= 0 {
				cool = DefaultAskCooldown
			}
			if l.cooldown == nil {
				l.cooldown = map[string]time.Time{}
			}
			l.cooldown[origin] = time.Now().Add(cool)
		}
		l.mu.Unlock()
		close(p.done)
	}()
	if l.Approver == nil {
		p.err = errors.New("server: no approver")
		return
	}
	timeout := l.AskTimeout
	if timeout <= 0 {
		timeout = DefaultAskTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	type answer struct {
		d   store.Decision
		err error
	}
	res := make(chan answer, 1)
	go func() {
		d, err := l.Approver.Ask(ctx, origin)
		res <- answer{d, err}
	}()
	var a answer
	select {
	case a = <-res:
	case <-ctx.Done(): // an approver that ignores ctx must not hold the connection
		p.err = fmt.Errorf("server: no answer about %s within %v", origin, timeout)
		return
	}
	if a.err != nil {
		p.err = a.err
		return
	}
	if a.d == store.Allowed || a.d == store.Blocked {
		if err := l.Store.SetSite(origin, a.d); err != nil {
			p.err = err
			return
		}
	}
	p.decision = a.d
}

// run serves one accepted connection until it closes.
func (l *Local) run(ws *websocket.Conn, origin string) {
	c := &conn{ws: ws, send: make(chan []byte, sendBuffer)}
	c.send <- mustJSON(protocol.Hello{Type: protocol.TypeHello, Version: protocol.Version, Bridge: l.BridgeVersion, Features: protocol.Features})

	l.mu.Lock()
	if l.conns == nil {
		l.conns = map[string]map[*conn]struct{}{}
	}
	if l.conns[origin] == nil {
		l.conns[origin] = map[*conn]struct{}{}
	}
	l.conns[origin][c] = struct{}{}
	l.mu.Unlock()

	writerDone := make(chan struct{})
	go c.writeLoop(writerDone)

	ws.SetReadLimit(maxMessage)
	revoked := false
	for {
		_, b, err := ws.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				// The library has sent close 1009. Throw away the rest of the message, unread
				// and unkept, so the sender's write completes and it can read the close frame.
				nc := ws.NetConn()
				nc.SetReadDeadline(time.Now().Add(lingerTime))
				io.Copy(io.Discard, nc)
			}
			break
		}
		if !l.handle(c, origin, b) {
			revoked = true
			break
		}
	}

	l.mu.Lock()
	l.dropLocked(c, origin)
	close(c.send)
	l.mu.Unlock()
	<-writerDone
	if revoked {
		ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "site is not allowed"),
			time.Now().Add(writeWait))
	}
	ws.Close()
}

// Revoke closes every open connection of origin with close code 1008. Call it after blocking or
// removing the site in the store, which is what refuses the site's next connection.
func (l *Local) Revoke(origin string) {
	key := l.Store.Site(origin).Origin // the normalised origin connections are kept under
	if key == "" {
		return
	}
	l.mu.Lock()
	var cs []*conn
	for c := range l.conns[key] {
		cs = append(cs, c)
		l.dropLocked(c, key)
	}
	l.mu.Unlock()
	for _, c := range cs {
		// WriteControl may be called alongside the connection's writer; closing ends its read loop.
		c.ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "site is not allowed"),
			time.Now().Add(writeWait))
		c.ws.Close()
	}
}

// writeLoop is the only writer of c.ws's data messages.
func (c *conn) writeLoop(done chan<- struct{}) {
	defer close(done)
	failed := false
	for b := range c.send {
		if failed {
			continue
		}
		c.ws.SetWriteDeadline(time.Now().Add(writeWait))
		if err := c.ws.WriteMessage(websocket.TextMessage, b); err != nil {
			failed = true
			c.ws.Close() // ends the read loop
		}
	}
}

// dropLocked stops delivering to c. Caller holds l.mu.
func (l *Local) dropLocked(c *conn, origin string) {
	c.closed = true
	if set := l.conns[origin]; set != nil {
		delete(set, c)
		if len(set) == 0 {
			delete(l.conns, origin)
		}
	}
}

// sendLocked queues b for c without blocking. A connection whose buffer is full is not keeping
// up and is closed. Caller holds l.mu.
func (l *Local) sendLocked(c *conn, origin string, b []byte) {
	if c.closed {
		return
	}
	select {
	case c.send <- b:
	default:
		l.dropLocked(c, origin)
		c.ws.Close() // ends the read loop, which finishes the cleanup
	}
}

func (l *Local) reply(c *conn, origin string, v any) {
	b := mustJSON(v)
	l.mu.Lock()
	l.sendLocked(c, origin, b)
	l.mu.Unlock()
}

func (l *Local) fail(c *conn, origin, code, msg string) {
	l.reply(c, origin, protocol.Error{Type: protocol.TypeError, Code: code, Message: msg})
}

// Notify sends a job status to every open connection of origin. It never blocks; it is the
// queue's notify function.
func (l *Local) Notify(origin string, s protocol.JobStatus) {
	b := mustJSON(s)
	l.mu.Lock()
	defer l.mu.Unlock()
	for c := range l.conns[origin] {
		l.sendLocked(c, origin, b)
	}
}

// handle answers one message. It returns false when the site is no longer allowed (blocked or
// removed since it connected); the caller then closes the connection with 1008.
func (l *Local) handle(c *conn, origin string, b []byte) bool {
	env, err := protocol.Decode(b)
	if err != nil {
		l.fail(c, origin, CodeBadRequest, "message is not a JSON object with a type: "+err.Error())
		return true
	}
	if slices.Contains([]string{protocol.TypePrintersList, protocol.TypePrint, protocol.TypeModelsList,
		protocol.TypePrinterSetup, protocol.TypePreview}, env.Type) && l.Store.Site(origin).Decision != store.Allowed {
		return false
	}
	switch env.Type {
	case protocol.TypePrintersList:
		l.sendPrinters(c, origin)
	case protocol.TypeModelsList:
		l.reply(c, origin, struct {
			Type   string         `json:"type"`
			Models []models.Model `json:"models"`
		}{protocol.TypeModels, models.All()})
	case protocol.TypePrinterSetup:
		var m protocol.PrinterSetup
		if err := json.Unmarshal(env.Raw, &m); err != nil {
			l.fail(c, origin, CodeBadRequest, "printer.setup message is not valid: "+err.Error())
			return true
		}
		if l.Setup == nil {
			l.fail(c, origin, CodeSetupError, "printers cannot be set up here")
			return true
		}
		if err := l.Setup(m); err != nil {
			l.fail(c, origin, CodeSetupError, err.Error())
			return true
		}
		l.sendPrinters(c, origin)
	case protocol.TypePreview:
		var m protocol.Preview
		if err := json.Unmarshal(env.Raw, &m); err != nil {
			l.fail(c, origin, CodeBadRequest, "preview message is not valid: "+err.Error())
			return true
		}
		res, err := protocol.PreviewResult{}, errors.New("previews are not available")
		if l.Preview != nil {
			res, err = l.Preview(m)
		}
		if err != nil {
			res = protocol.PreviewResult{Sheets: []protocol.PreviewSheet{}, Error: err.Error()}
		}
		res.Type, res.ID = protocol.TypePreview, m.ID
		l.reply(c, origin, res)
	case protocol.TypePrint:
		var m protocol.Print
		if err := json.Unmarshal(env.Raw, &m); err != nil {
			l.fail(c, origin, CodeBadRequest, "print message is not valid: "+err.Error())
			return true
		}
		if m.ID == "" {
			l.fail(c, origin, CodeBadRequest, "print message needs an id")
			return true
		}
		if err := m.Printer.Validate(); err != nil {
			l.fail(c, origin, CodeBadRequest, err.Error())
			return true
		}
		if err := m.Options.Validate(); err != nil {
			l.fail(c, origin, CodeBadRequest, err.Error())
			return true
		}
		if m.Kind == protocol.KindHTML {
			if err := protocol.ValidateHTML(origin, m.Data); err != nil {
				l.fail(c, origin, CodeBadRequest, err.Error())
				return true
			}
		}
		if err := l.Store.TouchSite(origin); err != nil {
			log.Printf("server: recording use of %s: %v", origin, err)
		}
		// No direct reply on success: the queue notifies every status, a resend's included,
		// so this connection's statuses arrive in order through Notify.
		if _, err := l.Queue.Submit(origin, m); errors.Is(err, queue.ErrFull) {
			l.fail(c, origin, CodeQueueError, "queue full")
		} else if err != nil {
			// The detail may name local paths; the site only learns that it failed.
			log.Printf("server: queueing job %q from %s: %v", m.ID, origin, err)
			l.fail(c, origin, CodeQueueError, "could not queue the job")
		}
	default:
		l.fail(c, origin, CodeBadRequest, fmt.Sprintf("unknown message type %q", env.Type))
	}
	return true
}

func (l *Local) sendPrinters(c *conn, origin string) {
	list := []protocol.PrinterInfo{}
	if l.Printers != nil {
		got, err := l.Printers()
		if err != nil {
			l.fail(c, origin, CodePrintersError, err.Error())
			return
		}
		if got != nil {
			list = got
		}
	}
	l.reply(c, origin, protocol.Printers{Type: protocol.TypePrinters, Printers: list})
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only protocol structs are marshalled here
	}
	return b
}
