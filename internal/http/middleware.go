package httpx

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"shareserver/internal/auth"
)

type ctxKey string

const sessionKey ctxKey = "session"
const clockKey ctxKey = "clock"

// apiBoundary preserves the disabled landing page but rejects all API operations.
func (h *Handler) apiBoundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		landing := r.Method == http.MethodGet && r.URL.Path == "/api/"
		if !APIEnabled && !landing && (r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/")) {
			h.notFoundPage(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// withClock stamps one canonical UTC timestamp into the request context so
// every handler in a single request classifies shares with the same "now".
// Without this, page and download handlers can call time.Now() independently and a
// share whose expiry falls between the two readings is classified two ways.
// Background goroutines (PurgeExpired, CleanExpiredSessions) keep their own
// local now since they have no request context.
func (h *Handler) withClock(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), clockKey, time.Now().UTC())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requestTime returns the canonical timestamp stamped by withClock, falling
// back to time.Now for paths not wrapped by the middleware.
func requestTime(r *http.Request) time.Time {
	if t, ok := r.Context().Value(clockKey).(time.Time); ok {
		return t
	}
	return time.Now().UTC()
}

// security applies conservative browser security headers to every response.
func (h *Handler) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; worker-src 'self' blob:; style-src 'self'; font-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// withSession attaches browser state without creating sessions for API or asset requests.
func (h *Handler) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSessionlessPath(r.URL.Path) {
			session := Session{}
			if cookie, err := r.Cookie("sid"); err == nil {
				if existing, ok := h.sessions().Get(r.Context(), cookie.Value); ok {
					session = existing
				}
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, session)))
			return
		}
		s := h.getOrCreateSession(w, r)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey, s)))
	})
}

func isSessionlessPath(path string) bool {
	// A late asset response must not replace the cookie rotated by admin login.
	return strings.HasPrefix(path, "/static/") || path == "/download-sw.js" ||
		path == "/robots.txt" || path == "/api/" || isAPIPath(path)
}

func isAPIPath(path string) bool {
	return APIEnabled && (path == "/api/v0/upload" ||
		path == "/api/v0/list" ||
		strings.HasPrefix(path, "/api/v0/download/"))
}

// CurrentSession returns the session stored in context or an empty fail-closed value.
func CurrentSession(r *http.Request) Session {
	if s, ok := r.Context().Value(sessionKey).(Session); ok {
		return s
	}
	return Session{}
}

// getOrCreateSession asks the lifecycle module for row state and issues cookies in HTTP.
func (h *Handler) getOrCreateSession(w http.ResponseWriter, r *http.Request) Session {
	sid := ""
	if c, err := r.Cookie("sid"); err == nil {
		sid = c.Value
	}
	s, created := h.sessions().GetOrCreate(r.Context(), sid, "en")
	if created {
		h.setCookie(w, s.ID)
	}
	return s
}

var languageCodes = []string{"en", "ko"}

func supportedLanguage(code string) string {
	if code == "ko" {
		return "ko"
	}
	return "en"
}

// setCookie issues the HTTP-only session cookie for the HTTPS-only deployment.
func (h *Handler) setCookie(w http.ResponseWriter, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name: "sid", Value: sid, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: true,
		MaxAge: int(sessionDuration.Seconds()),
	})
}

// requestBodyLimit caps all request bodies while allowing configured upload payloads.
func (h *Handler) requestBodyLimit(r *http.Request) int64 {
	if r.URL.Path == "/upload" || (APIEnabled && r.URL.Path == "/api/v0/upload") {
		n := h.A.C.MaxUploadBytes
		if n < 0 {
			n = 0
		}
		return n + (4 << 20)
	}
	return 1 << 20
}

// sameToken compares CSRF tokens without timing leaks.
func sameToken(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// forwardedIP extracts the first valid IP from a proxy forwarding header.
func forwardedIP(v string) string {
	parsed := net.ParseIP(strings.TrimSpace(strings.Split(v, ",")[0]))
	if parsed == nil {
		return ""
	}
	return parsed.String()
}

var railwayProxyNetwork = &net.IPNet{IP: net.IPv4(100, 0, 0, 0), Mask: net.CIDRMask(8, 32)}

// trustProxyHeaders accepts proxy headers only from configured loopback peers
// or Railway's documented internal proxy network when running on Railway.
func (h *Handler) trustProxyHeaders(r *http.Request) bool {
	if !h.A.C.TrustProxyHeaders {
		return false
	}
	ip := net.ParseIP(auth.CleanIP(r.RemoteAddr))
	return ip != nil && (ip.IsLoopback() || (os.Getenv("RAILWAY_ENVIRONMENT_ID") != "" && railwayProxyNetwork.Contains(ip)))
}

// secureRequest accepts direct TLS or HTTPS asserted by a trusted proxy.
func (h *Handler) secureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return h.trustProxyHeaders(r) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// csrf rejects unsafe requests unless they present the current session token.
func (h *Handler) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isAPIPath(r.URL.Path) {
			r.Body = http.MaxBytesReader(w, r.Body, h.requestBodyLimit(r))
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == "GET" || r.Method == "HEAD" || r.Method == "OPTIONS" {
			next.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, h.requestBodyLimit(r))
		s := CurrentSession(r)
		tok := r.Header.Get("X-CSRF-Token")
		if tok == "" && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
			tok = r.FormValue("csrf")
		}
		if s.CSRF == "" || tok == "" || !sameToken(tok, s.CSRF) {
			http.Error(w, "csrf rejected", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireAdmin gates admin routes behind a current admin session.
func (h *Handler) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if CurrentSession(r).AdminID <= 0 {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP returns the trusted client address used for audit and login bans.
func (h *Handler) clientIP(r *http.Request) string {
	if h.trustProxyHeaders(r) {
		if x := forwardedIP(r.Header.Get("X-Forwarded-For")); x != "" {
			return x
		}
		if x := forwardedIP(r.Header.Get("X-Real-IP")); x != "" {
			return x
		}
	}
	return auth.CleanIP(r.RemoteAddr)
}

// loginSession rotates the session id on successful admin login to defeat
// session fixation: the pre-login sid (which an attacker may have seeded) is
// discarded and a fresh id+csrf is issued bound to the admin.
func (h *Handler) loginSession(w http.ResponseWriter, r *http.Request, oldSID string, adminID int64) {
	s := h.sessions().Rotate(r.Context(), oldSID, adminID)
	h.setCookie(w, s.ID)
}

// logoutSession deletes one session row so the cookie can no longer authorize requests.
func (h *Handler) logoutSession(sid string) {
	h.sessions().Delete(context.Background(), sid)
}

// sessions returns the session lifecycle, defaulting to a DB-backed one.
func (h *Handler) sessions() SessionLifecycle {
	if h.Sessions != nil {
		return h.Sessions
	}
	return NewSessions(h.A.DB)
}
