package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "qoder_session"
	sessionTTL        = 12 * time.Hour
	defaultPBKDF2Iter = 120000
)

type authConfig struct {
	Username      string `json:"username"`
	PasswordSalt  string `json:"passwordSalt"`
	PasswordHash  string `json:"passwordHash"`
	Iterations    int    `json:"iterations"`
	SessionSecret string `json:"sessionSecret"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

func defaultAuthPath() string {
	return filepath.Join(executableDir(), "web-auth.json")
}

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	if iter < 1 {
		iter = 1
	}
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen
	out := make([]byte, 0, blocks*hashLen)
	for block := uint32(1); block <= uint32(blocks); block++ {
		prf.Reset()
		prf.Write(salt)
		var idx [4]byte
		binary.BigEndian.PutUint32(idx[:], block)
		prf.Write(idx[:])
		u := prf.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func randBytes(n int) []byte {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// fall back to time-based bytes; should never happen on supported platforms
		now := time.Now().UnixNano()
		for i := range buf {
			buf[i] = byte(now >> (uint(i%8) * 8))
		}
	}
	return buf
}

func generatePassword(n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	buf := randBytes(n)
	out := make([]byte, n)
	for i := range out {
		out[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(out)
}

func setAuthPassword(auth *authConfig, password string, iterations int) error {
	if len(password) < 8 {
		return errors.New("密码至少需要 8 位")
	}
	if iterations < 1000 {
		iterations = defaultPBKDF2Iter
	}
	salt := randBytes(16)
	hash := pbkdf2SHA256([]byte(password), salt, iterations, 32)
	auth.Iterations = iterations
	auth.PasswordSalt = base64.StdEncoding.EncodeToString(salt)
	auth.PasswordHash = base64.StdEncoding.EncodeToString(hash)
	auth.SessionSecret = base64.StdEncoding.EncodeToString(randBytes(32))
	auth.UpdatedAt = time.Now().Format(time.RFC3339)
	return nil
}

func (a *authConfig) verifyPassword(password string) bool {
	if a == nil || a.PasswordHash == "" || a.PasswordSalt == "" {
		return false
	}
	salt, err := base64.StdEncoding.DecodeString(a.PasswordSalt)
	if err != nil {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(a.PasswordHash)
	if err != nil {
		return false
	}
	iter := a.Iterations
	if iter < 1000 {
		iter = defaultPBKDF2Iter
	}
	actual := pbkdf2SHA256([]byte(password), salt, iter, len(expected))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (a *authConfig) secretBytes() []byte {
	raw, err := base64.StdEncoding.DecodeString(a.SessionSecret)
	if err != nil || len(raw) == 0 {
		return []byte(a.SessionSecret)
	}
	return raw
}

func loadAuthConfig(path string) (*authConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("缺少认证文件 %s，请先运行: agent-checkin web-passwd", path)
		}
		return nil, err
	}
	var auth authConfig
	if err := json.Unmarshal(data, &auth); err != nil {
		return nil, fmt.Errorf("web-auth.json 格式错误: %w", err)
	}
	if auth.Username == "" {
		auth.Username = "admin"
	}
	if auth.Iterations < 1000 {
		auth.Iterations = defaultPBKDF2Iter
	}
	if auth.PasswordHash == "" || auth.PasswordSalt == "" {
		return nil, errors.New("web-auth.json 缺少密码哈希，请重新运行 web-passwd")
	}
	if auth.SessionSecret == "" {
		auth.SessionSecret = base64.StdEncoding.EncodeToString(randBytes(32))
		if err := saveAuthConfig(path, &auth); err != nil {
			return nil, err
		}
	}
	return &auth, nil
}

func saveAuthConfig(path string, auth *authConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(auth, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

func writeNewAuthFile(path, password string, iterations int) error {
	if password == "" {
		password = generatePassword(24)
	}
	auth := &authConfig{Username: "admin"}
	if err := setAuthPassword(auth, password, iterations); err != nil {
		return err
	}
	return saveAuthConfig(path, auth)
}

func makeSessionToken(auth *authConfig, now time.Time) string {
	exp := now.Add(sessionTTL).Unix()
	payload := fmt.Sprintf("%s|%d", auth.Username, exp)
	enc := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, auth.secretBytes())
	mac.Write([]byte(enc))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return enc + "." + sig
}

func verifySessionToken(auth *authConfig, token string, now time.Time) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, auth.secretBytes())
	mac.Write([]byte(parts[0]))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(parts[1])) {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	bits := strings.Split(string(raw), "|")
	if len(bits) != 2 {
		return "", false
	}
	var exp int64
	if _, err := fmt.Sscanf(bits[1], "%d", &exp); err != nil {
		return "", false
	}
	if exp <= now.Unix() {
		return "", false
	}
	return bits[0], true
}

func setSessionCookie(w http.ResponseWriter, auth *authConfig) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    makeSessionToken(auth, time.Now()),
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

type loginAttempt struct {
	fails       int
	lockedUntil time.Time
}

type loginThrottle struct {
	mu       sync.Mutex
	attempts map[string]*loginAttempt
}

func newLoginThrottle() *loginThrottle {
	return &loginThrottle{attempts: map[string]*loginAttempt{}}
}

func (t *loginThrottle) locked(ip string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := t.attempts[ip]
	if a == nil {
		return 0
	}
	if time.Now().Before(a.lockedUntil) {
		return time.Until(a.lockedUntil)
	}
	if !a.lockedUntil.IsZero() {
		delete(t.attempts, ip)
	}
	return 0
}

func (t *loginThrottle) fail(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.attempts) > 512 {
		for k, a := range t.attempts {
			if a.lockedUntil.IsZero() || time.Now().After(a.lockedUntil) {
				delete(t.attempts, k)
			}
		}
	}
	a := t.attempts[ip]
	if a == nil {
		a = &loginAttempt{}
		t.attempts[ip] = a
	}
	a.fails++
	if a.fails >= 5 {
		a.lockedUntil = time.Now().Add(60 * time.Second)
		a.fails = 0
	}
}

func (t *loginThrottle) success(ip string) {
	t.mu.Lock()
	delete(t.attempts, ip)
	t.mu.Unlock()
}
