// Package protocol web paneli ile ajan arasındaki imzalı komut biçimini tanımlar.
// TypeScript karşılığı: packages/shared/src/protocol.ts. İkisi de
// packages/shared/test-vectors.json ile doğrulanır.
package protocol

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// MaxSkew komutun geçerli sayıldığı en büyük saat farkıdır.
const MaxSkew = 5 * time.Minute

// Kinds ajanın kabul ettiği tek komut türleridir. Başka hiçbir şey çalıştırılmaz.
// "settings" ve "quit" bir gruba değil bilgisayarın kendisine verilir (GroupID boş).
var Kinds = map[string]bool{"start": true, "stop": true, "console": true, "settings": true, "quit": true}

// AgentLevel grup yerine bilgisayarın kendisine verilen komut türleri.
func AgentLevel(kind string) bool { return kind == "settings" || kind == "quit" }

// HasArg argüman taşıyan (ve argümanı imzaya giren) komut türleri.
func HasArg(kind string) bool { return kind == "console" || kind == "settings" }

// MaxArg komut argümanının en büyük uzunluğu.
const MaxArg = 256

type Command struct {
	ID       string `json:"id"`
	AgentID  string `json:"agent_id"`
	GroupID  string `json:"group_id"`
	Kind     string `json:"kind"`
	AllowOld bool   `json:"allow_old"`
	// Arg "console" komutunda sunucu konsoluna yazılacak Minecraft komutu,
	// "settings" komutunda "ram=<MB>&disk=<MB>" biçiminde yeni sınırlar.
	Arg        string `json:"arg,omitempty"`
	Nonce      string `json:"nonce"`
	IssuedAtMs int64  `json:"issued_at_ms"`
	Signature  string `json:"signature"`
	Status     string `json:"status,omitempty"`
}

func Canonical(c Command) string {
	allow := "0"
	if c.AllowOld {
		allow = "1"
	}
	parts := []string{
		"mcrota-cmd-v1", c.ID, c.AgentID, c.GroupID, c.Kind, allow, c.Nonce,
		strconv.FormatInt(c.IssuedAtMs, 10),
	}
	if HasArg(c.Kind) {
		parts = append(parts, c.Arg)
	}
	return strings.Join(parts, "\n")
}

func Sign(key []byte, c Command) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(Canonical(c)))
	return hex.EncodeToString(m.Sum(nil))
}

var (
	ErrBadSignature = errors.New("imza geçersiz")
	ErrWrongAgent   = errors.New("komut bu ajana ait değil")
	ErrUnknownKind  = errors.New("bilinmeyen komut türü")
	ErrExpired      = errors.New("komutun süresi geçmiş")
	ErrBadArg       = errors.New("geçersiz komut argümanı")
	ErrBadGroup     = errors.New("komutun grubu geçersiz")
)

// Verify imzayı, hedef ajanı, komut türünü ve zaman damgasını kontrol eder.
// Nonce tekrarını çağıran taraf ayrıca kontrol eder.
func Verify(key []byte, agentID string, c Command, now time.Time) error {
	if !Kinds[c.Kind] {
		return ErrUnknownKind
	}
	if HasArg(c.Kind) && (c.Arg == "" || len(c.Arg) > MaxArg || strings.ContainsAny(c.Arg, "\r\n")) {
		return ErrBadArg
	}
	if !HasArg(c.Kind) && c.Arg != "" {
		return ErrBadArg
	}
	if AgentLevel(c.Kind) != (c.GroupID == "") {
		return ErrBadGroup
	}
	if c.AgentID != agentID {
		return ErrWrongAgent
	}
	got, err := hex.DecodeString(c.Signature)
	if err != nil || !hmac.Equal(got, mustHex(Sign(key, c))) {
		return ErrBadSignature
	}
	skew := now.Sub(time.UnixMilli(c.IssuedAtMs))
	if skew > MaxSkew || skew < -MaxSkew {
		return ErrExpired
	}
	return nil
}

func mustHex(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

var pairingRe = regexp.MustCompile(`^([0-9a-f-]{36})\.([A-Za-z0-9_-]{43})$`)

// PairingCode "<agentId>.<base64url(anahtar)>" biçiminde eşleştirme kodu üretir.
func PairingCode(agentID string, key []byte) string {
	return agentID + "." + base64.RawURLEncoding.EncodeToString(key)
}

func ParsePairingCode(code string) (agentID string, key []byte, err error) {
	m := pairingRe.FindStringSubmatch(strings.TrimSpace(code))
	if m == nil {
		return "", nil, fmt.Errorf("eşleştirme kodu geçersiz")
	}
	key, err = base64.RawURLEncoding.DecodeString(m[2])
	if err != nil || len(key) != 32 {
		return "", nil, fmt.Errorf("eşleştirme kodu geçersiz")
	}
	return m[1], key, nil
}

func NewKey() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return k
}
