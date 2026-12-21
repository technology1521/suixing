// Package relay routes opaque, end-to-end encrypted messages between a phone
// and a companion. No login provider, site database, or model endpoint is used.
package relay

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"codexmobile/internal/link"
)

type Options struct {
	Site      string
	Store     string
	Web       string
	Downloads string
	// A nonempty LocalID confines an embedded instance to one computer.
	LocalID string
	// Accept a single X-Real-IP only when set by the loopback reverse proxy.
	ProxyIP bool
}

// The 52-bit label is for the v1 pairing transcript only. All authorization
// uses the entire SHA-256 digest, including when two labels coincide.
type phone struct {
	label int64
	hash  string
}

func identify(header string) (phone, bool) {
	const prefix = "Bearer "
	value, ok := strings.CutPrefix(header, prefix)
	if !ok || !strings.HasPrefix(value, "sx2_") || !secretPattern.MatchString(value[4:]) {
		return phone{}, false
	}
	digest := sha256.Sum256([]byte(value))
	return phone{label: int64(binary.BigEndian.Uint64(digest[:8])>>12) + 1, hash: hex.EncodeToString(digest[:])}, true
}

func validOrigin(site string) bool {
	u, err := url.Parse(site)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Path != "" ||
		strings.ContainsAny(site, "?#%\\") || strings.HasSuffix(site, ":") || site != u.Scheme+"://"+u.Host {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

type server struct {
	hub           *Hub
	site, localID string
	proxyIP       bool
	mu            sync.Mutex
	attempts      map[string]limiter
	sweep         time.Time
}

func remoteIP(r *http.Request) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	addr, _ := netip.ParseAddr(host)
	return addr.Unmap()
}

// Limit new claims by network and by phone. Changing the phone secret must
// not reset a source's attempt budget. X-Forwarded-For is never consulted.
func (s *server) claimAllowed(r *http.Request) bool {
	ip := remoteIP(r)
	if s.proxyIP && ip.IsLoopback() {
		candidate, err := netip.ParseAddr(r.Header.Get("X-Real-IP"))
		if err != nil || len(r.Header.Values("X-Real-IP")) != 1 {
			return false
		}
		ip = candidate.Unmap()
	}
	if ip.Is6() {
		ip = netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	key := ip.String()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if now.Sub(s.sweep) > time.Minute {
		for k, v := range s.attempts {
			if now.Sub(v.start) >= time.Minute {
				delete(s.attempts, k)
			}
		}
		s.sweep = now
	}
	budget, ok := s.attempts[key]
	if !ok && len(s.attempts) >= 8192 {
		return false
	}
	if now.Sub(budget.start) >= time.Minute {
		budget = limiter{start: now}
	}
	if budget.count >= 30 {
		return false
	}
	budget.count++
	s.attempts[key] = budget
	return true
}

func New(o Options) (http.Handler, error) {
	if !validOrigin(o.Site) || o.Store == "" || o.LocalID != "" && (!link.ID.MatchString(o.LocalID) || o.ProxyIP) {
		return nil, errors.New("请检查随行通信地址和本机存储位置")
	}
	h, err := newHub(o.Store)
	if err != nil {
		return nil, err
	}
	h.localID = o.LocalID
	s := &server{hub: h, site: o.Site, localID: o.LocalID, proxyIP: o.ProxyIP, attempts: map[string]limiter{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mobile/api/connect", func(w http.ResponseWriter, r *http.Request) {
		if s.localID != "" && !remoteIP(r).IsLoopback() {
			w.WriteHeader(403)
			return
		}
		h.connect(w, r)
	})
	mux.HandleFunc("POST /mobile/api/{method}", s.api)
	mux.HandleFunc("GET /mobile/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	if o.LocalID == "" {
		publicFiles(mux, o)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || strings.Contains(r.URL.Path, "//") {
			w.WriteHeader(400)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func publicFiles(mux *http.ServeMux, o Options) {
	if o.Web != "" {
		mux.HandleFunc("GET /mobile/updates.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "application/json")
			http.ServeFile(w, r, filepath.Join(o.Web, "updates.json"))
		})
		for _, name := range []string{"index.html", "app.css", "icon-192.png", "icon-512.png", "connection.svg", "downloads.js"} {
			serve := func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(o.Web, name)) }
			if name == "index.html" {
				mux.HandleFunc("GET /{$}", serve)
				mux.HandleFunc("GET /mobile/{$}", serve)
			} else {
				mux.HandleFunc("GET /mobile/"+name, serve)
			}
		}
	}
	if o.Downloads != "" {
		for _, name := range []string{"companion-windows-amd64.exe", "companion-windows-arm64.exe", "companion-linux-amd64", "companion-linux-arm64", "SHA256SUMS", "Suixing.apk"} {
			mux.HandleFunc("GET /mobile/downloads/"+name, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Disposition", "attachment; filename="+name)
				w.Header().Set("Content-Type", "application/octet-stream")
				if name == "Suixing.apk" {
					w.Header().Set("Content-Type", "application/vnd.android.package-archive")
				}
				if name == "SHA256SUMS" {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				}
				http.ServeFile(w, r, filepath.Join(o.Downloads, name))
			})
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *server) api(w http.ResponseWriter, r *http.Request) {
	fail := func(code int) { writeJSON(w, code, struct{}{}) }
	method := r.PathValue("method")
	switch method {
	case "devices", "claim", "call", "forget":
	default:
		fail(404)
		return
	}
	origin := r.Header.Get("Origin")
	sameOrigin := origin == s.site || strings.HasPrefix(s.site, "https://") && origin+":443" == s.site
	if len(r.Header.Values("Origin")) != 1 || !sameOrigin || !strings.EqualFold(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]), "application/json") {
		fail(403)
		return
	}
	owner, ok := identify(r.Header.Get("Authorization"))
	if !ok || len(r.Header.Values("Authorization")) != 1 {
		fail(401)
		return
	}
	max := int64(1024)
	if method == "call" {
		max = link.MaxRequest + 1024
	}
	if method == "claim" && !s.claimAllowed(r) {
		fail(429)
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, max))
	dec.DisallowUnknownFields()
	var f link.Frame
	if dec.Decode(&f) != nil || dec.Decode(&struct{}{}) != io.EOF || f.Owner != 0 || f.Secret != "" {
		fail(400)
		return
	}
	switch method {
	case "devices":
		writeJSON(w, 200, s.hub.list(owner))
	case "claim":
		result, code := s.hub.claim(owner, f)
		writeJSON(w, code, result)
	case "forget":
		writeJSON(w, s.hub.forget(r.Context(), owner, f.ID), struct{}{})
	case "call":
		result, code := s.hub.call(r.Context(), owner, f)
		writeJSON(w, code, result)
	}
}
