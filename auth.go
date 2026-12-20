package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	jwtSecretCache string
	jwtSecretMu    sync.Mutex
)

const (
	localSecretCategory = "auth"
	localSecretID       = "jwt_secret"
)

func b64urlEncode(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func b64urlDecode(seg string) ([]byte, error) {
	// python adds padding; RawURLEncoding requires none. Accept both by
	// stripping existing padding then decoding raw.
	seg = strings.TrimRight(seg, "=")
	return base64.RawURLEncoding.DecodeString(seg)
}

// JWTSecret mirrors auth_utils.jwt_secret: env wins, else stored record,
// else generated once and persisted.
func JWTSecret() string {
	if v := os.Getenv("JWT_SECRET"); v != "" {
		return v
	}
	jwtSecretMu.Lock()
	defer jwtSecretMu.Unlock()
	if jwtSecretCache != "" {
		return jwtSecretCache
	}
	secret := ""
	if rec := ReadRecord(localSecretCategory, localSecretID); rec != nil {
		if s, ok := rec["secret"].(string); ok {
			secret = s
		}
	}
	if secret == "" {
		b := make([]byte, 48)
		_, _ = rand.Read(b)
		secret = b64urlEncode(b)
		// python secrets.token_urlsafe(48) -> 64 chars; any strong secret ok.
		func() {
			defer func() { _ = recover() }()
			WriteRecord(localSecretCategory, localSecretID, Obj{"secret": secret})
		}()
	}
	jwtSecretCache = secret
	return secret
}

// DecodeJWT verifies HS256 (when secret present) and expiry like python.
func DecodeJWT(token string) Obj {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	secret := JWTSecret()
	if secret != "" {
		headerRaw, err := b64urlDecode(parts[0])
		if err != nil {
			return nil
		}
		var header Obj
		if err := json.Unmarshal(headerRaw, &header); err != nil {
			return nil
		}
		// json.Unmarshal into Obj uses float64 numbers — header only checks alg.
		if alg, _ := header["alg"].(string); alg != "HS256" {
			return nil
		}
		sig, err := b64urlDecode(parts[2])
		if err != nil {
			return nil
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(parts[0] + "." + parts[1]))
		if !hmac.Equal(sig, mac.Sum(nil)) {
			return nil
		}
	}
	payloadRaw, err := b64urlDecode(parts[1])
	if err != nil {
		return nil
	}
	claims := DecodeObjBytes(payloadRaw)
	if claims == nil {
		return nil
	}
	if exp, ok := claims["exp"]; ok {
		switch exp.(type) {
		case json.Number, float64, int, int64:
			if AsFloat(exp, 0) < float64(time.Now().Unix()) {
				// python compares against time.time() float; seconds resolution fine.
				if AsFloat(exp, 0) < float64(time.Now().UnixNano())/1e9 {
					return nil
				}
			}
		}
	}
	return claims
}

func EncodeJWT(claims Obj) string {
	secret := JWTSecret()
	if secret == "" {
		panic("JWT_SECRET is not configured")
	}
	header := `{"alg":"HS256","typ":"JWT"}`
	payload := string(MarshalJSON(claims))
	// MarshalJSON of a map is compact; ensure separators like python.
	signing := b64urlEncode([]byte(header)) + "." + b64urlEncode([]byte(payload))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signing))
	return signing + "." + b64urlEncode(mac.Sum(nil))
}

// Authenticate mirrors auth_utils.authenticate.
func Authenticate(r *http.Request) (int, Obj, bool) {
	auth := r.Header.Get("Authorization")
	parts := strings.SplitN(auth, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") || parts[1] == "" {
		return 0, nil, false
	}
	token := parts[1]
	claims := DecodeJWT(token)
	if claims == nil {
		return 0, nil, false
	}
	sub, ok := claims["sub"]
	if !ok {
		return 0, nil, false
	}
	id := AsInt(sub, 0)
	// python int(claims["sub"]) accepts numeric strings; AsInt with def 0
	// would wrongly accept garbage as 0. Validate strictly:
	switch t := sub.(type) {
	case string:
		n, ok2 := parsePythonInt(t)
		_ = n
		_ = ok2
		if !ok2 {
			return 0, nil, false
		}
		id = n
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			if f, ferr := t.Float64(); ferr == nil {
				id = int(f)
			} else {
				return 0, nil, false
			}
		} else {
			id = int(n)
		}
	case float64:
		id = int(t)
	case int:
		id = t
	default:
		return 0, nil, false
	}
	return id, claims, true
}

func parsePythonInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	sign := 1
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	} else if strings.HasPrefix(s, "-") {
		sign = -1
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return sign * n, true
}

// ---------- passwords (PBKDF2-HMAC-SHA256, 200k iterations) ----------

func pbkdf2SHA256(password string, salt []byte, iter, keyLen int) []byte {
	hLen := 32
	out := make([]byte, 0, keyLen)
	block := 1
	for len(out) < keyLen {
		mac := hmac.New(sha256.New, []byte(password))
		mac.Write(salt)
		mac.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			mac = hmac.New(sha256.New, []byte(password))
			mac.Write(u)
			u = mac.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
		block++
	}
	_ = hLen
	return out[:keyLen]
}

// HashPassword returns (hashHex, saltHex) with a random 16-byte salt.
func HashPassword(password string) (string, string) {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	digest := pbkdf2SHA256(password, salt, 200000, 32)
	return hex.EncodeToString(digest), hex.EncodeToString(salt)
}

func VerifyPassword(password, hashHex, saltHex string) bool {
	if hashHex == "" || saltHex == "" || password == "" {
		return false
	}
	salt, err1 := hex.DecodeString(saltHex)
	expected, err2 := hex.DecodeString(hashHex)
	if err1 != nil || err2 != nil {
		return false
	}
	actual := pbkdf2SHA256(password, salt, 200000, len(expected))
	return hmac.Equal(actual, expected)
}

// IsPlus mirrors auth_utils.is_plus.
func IsPlus(claims Obj) bool {
	if claims == nil {
		return false
	}
	var value any
	if rn, ok := claims["rn"].(Obj); ok {
		value = rn["plus"]
	} else {
		if b, ok := claims["rn.plus"]; ok {
			value = b
		} else if b, ok := claims["rn"].(bool); ok {
			value = b
		} else {
			value = nil
		}
	}
	switch t := value.(type) {
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	case json.Number:
		return AsFloat(t, 0) != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes":
			return true
		}
	}
	return false
}

// HasRole mirrors auth_utils.has_role (case-insensitive).
func HasRole(claims Obj, role string) bool {
	if claims == nil {
		return false
	}
	switch t := claims["role"].(type) {
	case string:
		return strings.EqualFold(t, role)
	case []any:
		for _, r := range t {
			if s, ok := r.(string); ok && strings.EqualFold(s, role) {
				return true
			}
		}
	}
	return false
}
