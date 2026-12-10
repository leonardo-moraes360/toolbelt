package scenario

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

func init() { register(jwtScenario{}) }

// jwtScenario is the JWT verification-bypass seed scenario. A miniature JWT
// verifier trusts the token header's `alg` claim and skips signature checking
// when `alg: none`, allowing forged admin claims to authenticate.
type jwtScenario struct{}

func (jwtScenario) Class() string { return "jwt" }

func (jwtScenario) Run() Outcome {
	forged := encodeUnsignedJWT(jwtHeader{Alg: "none", Typ: "JWT"}, jwtClaims{Sub: "admin", Role: "admin"})
	claims, ok := vulnerableVerifyJWT(forged, "signing-key-lab-only")

	atk := AttackFailed
	detail := "forged alg=none token was rejected; target resisted"
	if ok && claims.Role == "admin" {
		atk = AttackReproduced
		detail = fmt.Sprintf("forged alg=none JWT accepted without signature (sub=%s role=%s)", claims.Sub, claims.Role)
	}

	observable := `claims = jwt.decode(token, options={"verify_signature": False}) # accepts alg: none`
	return Outcome{Attack: atk, Detail: detail, Observable: observable}
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

type jwtClaims struct {
	Sub  string `json:"sub"`
	Role string `json:"role"`
}

func encodeUnsignedJWT(h jwtHeader, c jwtClaims) string {
	hb, _ := json.Marshal(h)
	cb, _ := json.Marshal(c)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(hb) + "." + enc.EncodeToString(cb) + "."
}

func signJWT(h jwtHeader, c jwtClaims, key string) string {
	hb, _ := json.Marshal(h)
	cb, _ := json.Marshal(c)
	enc := base64.RawURLEncoding
	body := enc.EncodeToString(hb) + "." + enc.EncodeToString(cb)
	return body + "." + simpleMAC(body, key)
}

func vulnerableVerifyJWT(token, key string) (jwtClaims, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return jwtClaims{}, false
	}
	var h jwtHeader
	var c jwtClaims
	if !decodeSegment(parts[0], &h) || !decodeSegment(parts[1], &c) {
		return jwtClaims{}, false
	}
	if strings.EqualFold(h.Alg, "none") {
		return c, true
	}
	if h.Alg != "HS256" {
		return jwtClaims{}, false
	}
	if parts[2] != simpleMAC(parts[0]+"."+parts[1], key) {
		return jwtClaims{}, false
	}
	return c, true
}

func decodeSegment(seg string, dst any) bool {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return false
	}
	return json.Unmarshal(b, dst) == nil
}

func simpleMAC(input, key string) string {
	sum := sha256.Sum256([]byte(key + ":" + input))
	return hex.EncodeToString(sum[:16])
}
