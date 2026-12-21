package relay

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"codexmobile/internal/link"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type companion struct {
	ws          *websocket.Conn
	id, session string
	done        chan struct{}
	waiting     map[string]chan link.Frame
}

func (c *companion) write(ctx context.Context, f link.Frame) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return wsjson.Write(ctx, c.ws, f)
}

type ticket struct {
	device device
	key    string
	until  time.Time
	claim  chan link.Frame
}

type limiter struct {
	start time.Time
	count int
}

type Hub struct {
	mu       sync.Mutex
	registry registry
	online   map[string]*companion
	pending  map[string]*ticket
	localID  string
	attempts map[string]limiter
	sockets  chan struct{}
}

func newHub(path string) (*Hub, error) {
	s, err := loadRegistry(path)
	if err != nil {
		return nil, err
	}
	return &Hub{
		registry: s, online: map[string]*companion{}, pending: map[string]*ticket{}, attempts: map[string]limiter{}, sockets: make(chan struct{}, 4096),
	}, nil
}

var secretPattern = regexp.MustCompile("^[a-f0-9]{64}$")

func validName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 64 && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) == -1
}

func (h *Hub) reserve(f link.Frame) (string, *ticket) {
	if (h.localID != "" && h.localID != f.ID) || !validName(f.Name) || (f.OS != "linux" && f.OS != "windows") || !secretPattern.MatchString(f.Secret) {
		return "", nil
	}
	if _, err := link.Public(f.Public); err != nil {
		return "", nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.registry.devices[f.ID]; ok || len(h.pending) >= 256 {
		return "", nil
	}
	for _, t := range h.pending {
		if t.device.ID == f.ID {
			return "", nil
		}
	}
	t := &ticket{
		device: device{ID: f.ID, Name: f.Name, OS: f.OS, Hash: tokenHash(f.Secret)},
		key:    f.Public, until: time.Now().Add(3 * time.Minute), claim: make(chan link.Frame, 1),
	}
	code := link.NewCode()
	for h.pending[code] != nil {
		code = link.NewCode()
	}
	h.pending[code] = t
	return code, t
}

func (h *Hub) canBind(owner phone) bool {
	n := 0
	for _, d := range h.registry.devices {
		if d.belongsTo(owner) {
			n++
		}
	}
	return n < 16
}

func (h *Hub) claim(owner phone, f link.Frame) (link.Frame, int) {
	if !link.Code.MatchString(f.Code) {
		return link.Frame{}, 400
	}
	if _, err := link.Public(f.Public); err != nil {
		return link.Frame{}, 400
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	lim := h.attempts[owner.hash]
	if now.Sub(lim.start) > time.Minute {
		lim = limiter{start: now}
		if len(h.attempts) > 8192 {
			for u, l := range h.attempts {
				if now.Sub(l.start) > time.Minute {
					delete(h.attempts, u)
				}
			}
		}
	}
	if _, seen := h.attempts[owner.hash]; !seen && len(h.attempts) >= 16384 {
		return link.Frame{}, 429
	}
	if lim.count >= 8 {
		return link.Frame{}, 429
	}
	lim.count++
	h.attempts[owner.hash] = lim
	t := h.pending[f.Code]
	if t == nil || !now.Before(t.until) || t.device.Owner != 0 {
		return link.Frame{}, 404
	}
	if !h.canBind(owner) {
		return link.Frame{}, 409
	}
	t.device.Owner = owner.label
	t.device.Phone = owner.hash
	t.claim <- link.Frame{Type: "claim", Public: f.Public, Owner: owner.label}
	return link.Frame{Type: "claim", ID: t.device.ID, Public: t.key, Owner: owner.label}, 200
}

// Wait for both the phone and explicit confirmation typed at
// the companion. Consuming a code cannot by itself associate the device.
func (h *Hub) handshake(ctx context.Context, c *companion, f link.Frame) bool {
	code, t := h.reserve(f)
	if t == nil {
		return false
	}
	defer func() { h.mu.Lock(); delete(h.pending, code); h.mu.Unlock() }()
	if c.write(ctx, link.Frame{Type: "code", Code: code}) != nil {
		return false
	}
	// Keep reading the socket while the user is entering the code, so a
	// disconnected client releases its slot and pings are acknowledged.
	confirm := make(chan link.Frame, 1)
	go func() {
		var in link.Frame
		if wsjson.Read(ctx, c.ws, &in) != nil {
			in = link.Frame{}
		}
		confirm <- in
	}()
	var claim link.Frame
	select {
	case claim = <-t.claim:
	case <-confirm:
		return false
	case <-ctx.Done():
		return false
	case <-time.After(time.Until(t.until)):
		return false
	}
	if c.write(ctx, claim) != nil {
		return false
	}
	select {
	case answer := <-confirm:
		if answer.Type != "confirm" || answer.Owner != claim.Owner {
			return false
		}
	case <-time.After(2 * time.Minute):
		return false
	case <-ctx.Done():
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.canBind(phone{label: claim.Owner, hash: t.device.Phone}) {
		return false
	}
	if _, exists := h.registry.devices[c.id]; exists {
		return false
	}
	return h.registry.bind(t.device) == nil
}

func (h *Hub) connect(w http.ResponseWriter, r *http.Request) {
	// Only native companions connect over WebSocket.
	if r.Header.Get("Origin") != "" {
		w.WriteHeader(403)
		return
	}
	select {
	case h.sockets <- struct{}{}:
		defer func() { <-h.sockets }()
	default:
		w.WriteHeader(503)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(2048)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	intro, stop := context.WithTimeout(ctx, 10*time.Second)
	var f link.Frame
	err = wsjson.Read(intro, ws, &f)
	stop()
	if err != nil || (h.localID != "" && f.ID != h.localID) || !link.ID.MatchString(f.ID) || !link.ID.MatchString(f.Session) {
		return
	}
	c := &companion{ws: ws, id: f.ID, session: f.Session, done: make(chan struct{}), waiting: map[string]chan link.Frame{}}
	defer close(c.done)
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-c.done:
				return
			case <-tick.C:
				deadline, done := context.WithTimeout(ctx, 10*time.Second)
				err := ws.Ping(deadline)
				done()
				if err != nil {
					ws.CloseNow()
					return
				}
			}
		}
	}()
	if f.Type == "pair" {
		if !h.handshake(ctx, c, f) {
			return
		}
	} else if f.Type != "hello" {
		return
	}
	h.mu.Lock()
	d, ok := h.registry.devices[c.id]
	if !ok || !d.matches(f.Secret) {
		h.mu.Unlock()
		c.write(ctx, link.Frame{Type: "revoked"})
		return
	}
	old := h.online[c.id]
	h.online[c.id] = c
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.online[c.id] == c {
			delete(h.online, c.id)
		}
		h.mu.Unlock()
	}()
	if old != nil {
		old.ws.CloseNow()
	}
	ws.SetReadLimit(link.MaxResponse)
	if c.write(ctx, link.Frame{Type: "ready", Owner: d.Owner}) != nil {
		return
	}
	for {
		var res link.Frame
		if wsjson.Read(ctx, ws, &res) != nil {
			return
		}
		if res.Type != "response" || res.ID != c.id || res.Session != c.session || !link.ID.MatchString(res.RID) {
			return
		}
		h.mu.Lock()
		if wait := c.waiting[res.RID]; wait != nil && h.online[c.id] == c {
			select {
			case wait <- link.Frame{Type: "response", ID: c.id, Session: c.session, RID: res.RID, At: res.At, Box: res.Box}:
			default:
			}
		}
		h.mu.Unlock()
	}
}

type summary struct {
	ID      string `json:"id"`
	OS      string `json:"os"`
	Name    string `json:"name"`
	Online  bool   `json:"online"`
	Session string `json:"session,omitempty"`
}

func (h *Hub) list(owner phone) []summary {
	h.mu.Lock()
	defer h.mu.Unlock()
	result := []summary{}
	for _, d := range h.registry.devices {
		if !d.belongsTo(owner) || h.localID != "" && d.ID != h.localID {
			continue
		}
		item := summary{ID: d.ID, Name: d.Name, OS: d.OS}
		if c := h.online[d.ID]; c != nil {
			item.Online = true
			item.Session = c.session
		}
		result = append(result, item)
	}
	return result
}

func (h *Hub) forget(ctx context.Context, owner phone, id string) int {
	h.mu.Lock()
	d, ok := h.registry.devices[id]
	if !ok || !d.belongsTo(owner) || h.localID != "" && id != h.localID {
		h.mu.Unlock()
		return 404
	}
	if err := h.registry.revoke(d); err != nil {
		h.mu.Unlock()
		return 503
	}
	c := h.online[id]
	delete(h.online, id)
	h.mu.Unlock()
	if c != nil {
		c.write(ctx, link.Frame{Type: "revoked"})
		c.ws.CloseNow()
	}
	return 200
}

func (h *Hub) call(ctx context.Context, owner phone, f link.Frame) (link.Frame, int) {
	var empty link.Frame
	if !link.ID.MatchString(f.ID) || !link.ID.MatchString(f.Session) || !link.ID.MatchString(f.RID) || f.Type != "request" || len(f.Box) > link.MaxRequest || len(f.Box) < 40 {
		return empty, 400
	}
	h.mu.Lock()
	if d, ok := h.registry.devices[f.ID]; !ok || !d.belongsTo(owner) || h.localID != "" && f.ID != h.localID {
		h.mu.Unlock()
		return empty, 404
	}
	c := h.online[f.ID]
	if c == nil || c.session != f.Session {
		h.mu.Unlock()
		return empty, 409
	}
	if len(c.waiting) >= 8 || c.waiting[f.RID] != nil {
		h.mu.Unlock()
		return empty, 429
	}
	wait := make(chan link.Frame, 1)
	c.waiting[f.RID] = wait
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(c.waiting, f.RID); h.mu.Unlock() }()
	req := link.Frame{Type: "request", ID: f.ID, Session: f.Session, RID: f.RID, At: f.At, Box: f.Box}
	if c.write(ctx, req) != nil {
		return empty, 409
	}
	select {
	case res := <-wait:
		h.mu.Lock()
		current := h.online[f.ID] == c
		h.mu.Unlock()
		if !current {
			return empty, 409
		}
		return res, 200
	case <-c.done:
		return empty, 409
	case <-ctx.Done():
		return empty, 504
	case <-time.After(40 * time.Second):
		return empty, 504
	}
}
