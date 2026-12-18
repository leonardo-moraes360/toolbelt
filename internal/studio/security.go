package studio

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const (
	sessionCookieName = "tb_studio_session"
	tokenHeaderName   = "X-Studio-Token"
)

// ValidateLoopbackAddr rejects any listen address that is not strictly loopback
// (127.0.0.1, ::1, or localhost). Toolbelt Studio never exposes itself on LAN.
func ValidateLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("refusing non-loopback bind %q: Toolbelt Studio only binds to 127.0.0.1 or ::1", addr)
	}
	return nil
}

// GenerateToken returns a cryptographically random 256-bit hex session token.
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generating session token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// securityGuard enforces loopback Host/Origin checks (anti-DNS-rebinding & CSRF),
// one-time bootstrap nonce exchange, and constant-time session token verification.
type securityGuard struct {
	sessionToken string
	port         string

	mu             sync.Mutex
	bootstrapToken string
	bootstrapUsed  bool
}

func newSecurityGuard(sessionToken, bootstrapToken, port string) *securityGuard {
	return &securityGuard{
		sessionToken:   sessionToken,
		bootstrapToken: bootstrapToken,
		port:           port,
	}
}

func (g *securityGuard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if !g.validHost(r.Host) {
			writeJSONError(w, http.StatusForbidden, "forbidden_host", "request Host is not an allowed loopback address")
			return
		}
		if !g.validOrigin(r) {
			writeJSONError(w, http.StatusForbidden, "forbidden_origin", "cross-origin request rejected")
			return
		}
		if g.handleTokenBootstrap(w, r) {
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/health" {
			headerAuthed := g.hasValidHeaderToken(r)
			if !headerAuthed && !g.hasValidSessionCookie(r) {
				writeJSONError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid Studio session token")
				return
			}
			if !headerAuthed && isMutatingMethod(r.Method) && !g.hasTrustedSameOriginHeader(r) {
				writeJSONError(w, http.StatusForbidden, "missing_origin", "mutating cookie-authenticated requests require a valid loopback Origin or Sec-Fetch-Site: same-origin")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (g *securityGuard) handleTokenBootstrap(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || r.URL.Path != "/" {
		return false
	}
	qToken := r.URL.Query().Get("token")
	if qToken == "" {
		return false
	}
	if !g.consumeBootstrapToken(qToken) {
		writeJSONError(w, http.StatusUnauthorized, "invalid_token", "invalid or already used Studio bootstrap token")
		return true
	}
	// #nosec G124 -- loopback-only plain HTTP (127.0.0.1); HttpOnly + SameSite=Strict enforced
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    g.sessionToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	http.Redirect(w, r, "/", http.StatusFound)
	return true
}

func (g *securityGuard) consumeBootstrapToken(candidate string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bootstrapToken != "" && !g.bootstrapUsed && constantTimeEqual(candidate, g.bootstrapToken) {
		g.bootstrapUsed = true
		return true
	}
	return false
}

func (g *securityGuard) hasValidHeaderToken(r *http.Request) bool {
	hdr := strings.TrimSpace(r.Header.Get(tokenHeaderName))
	return hdr != "" && constantTimeEqual(hdr, g.sessionToken)
}

func (g *securityGuard) hasValidSessionCookie(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	return err == nil && constantTimeEqual(c.Value, g.sessionToken)
}

func (g *securityGuard) hasTrustedSameOriginHeader(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		return g.validOrigin(r)
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "same-origin")
}

func (g *securityGuard) validHost(rawHost string) bool {
	if rawHost == "" {
		return false
	}
	host, port, err := net.SplitHostPort(rawHost)
	if err != nil {
		host = rawHost
		port = ""
	}
	if g.port != "" {
		if port == "" && g.port != "80" {
			return false
		}
		if port != "" && port != g.port {
			return false
		}
	}
	return isLoopbackHostname(host)
}

func (g *securityGuard) validOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return false
	}
	return g.validHost(u.Host)
}

func isMutatingMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func isLoopbackHostname(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) || a == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; object-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}
