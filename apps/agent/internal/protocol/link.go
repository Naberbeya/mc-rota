package protocol

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// "Bu bilgisayarı bağla": site, bu bilgisayar için açtığı oturumu ve ayarları kısa
// ömürlü, şifreli bir kayıtla iletir. Kod yalnızca bu uygulamada ve sitenin adres
// parçasında (#) bulunur; backend yalnızca özetini ve şifreli yükü görür.
// TypeScript karşılığı: packages/shared/src/link.ts (test-vectors.json "link").

// LinkPayload sitenin bu bilgisayar için hazırladığı bilgiler.
type LinkPayload struct {
	V            int    `json:"v"`
	UserID       string `json:"user_id"`
	RefreshToken string `json:"refresh_token"`
	RAMMB        int    `json:"ram_mb"`
	DiskMB       int    `json:"disk_mb"`
	Autostart    bool   `json:"autostart"`
	EULA         bool   `json:"eula"`
}

// NewLinkCode 32 rastgele baytın base64url hâli.
func NewLinkCode() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// LinkCodeHash backend'deki kaydın anahtarı: kod metninin SHA-256 özeti (hex).
func LinkCodeHash(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

var ErrBadLink = errors.New("bağlantı kaydı çözülemedi")

func linkAEAD(code string) (cipher.AEAD, error) {
	ikm, err := base64.RawURLEncoding.DecodeString(code)
	if err != nil || len(ikm) != 32 {
		return nil, ErrBadLink
	}
	key, err := hkdf.Key(sha256.New, ikm, []byte("mcrota-link-v1"), "payload", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealLink yükü sitenin yaptığı gibi şifreler (site TypeScript'te aynısını yapar; burada testler için).
func SealLink(code string, p LinkPayload) (string, error) {
	gcm, err := linkAEAD(code)
	if err != nil {
		return "", err
	}
	pt, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(gcm.Seal(iv, iv, pt, nil)), nil
}

// OpenLink sitenin şifrelediği yükü çözer (HKDF-SHA256 → AES-256-GCM).
func OpenLink(code, sealed string) (LinkPayload, error) {
	var p LinkPayload
	gcm, err := linkAEAD(code)
	if err != nil {
		return p, ErrBadLink
	}
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) < 12+16 {
		return p, ErrBadLink
	}
	pt, err := gcm.Open(nil, raw[:12], raw[12:], nil)
	if err != nil {
		return p, ErrBadLink
	}
	if err := json.Unmarshal(pt, &p); err != nil || p.V != 1 || p.RefreshToken == "" || p.UserID == "" {
		return p, ErrBadLink
	}
	return p, nil
}
