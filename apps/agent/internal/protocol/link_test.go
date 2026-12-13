package protocol

import (
	"encoding/json"
	"os"
	"testing"
)

// TypeScript'in (packages/shared/src/link.ts) şifrelediği yük Go'da aynen çözülmeli.
func TestLinkVectorFromTypeScript(t *testing.T) {
	raw, err := os.ReadFile("../../../../packages/shared/test-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Link struct {
			Code, Hash, Sealed string
			Payload            LinkPayload
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if got := LinkCodeHash(v.Link.Code); got != v.Link.Hash {
		t.Fatalf("özet farklı: %s", got)
	}
	p, err := OpenLink(v.Link.Code, v.Link.Sealed)
	if err != nil {
		t.Fatal(err)
	}
	if p != v.Link.Payload {
		t.Fatalf("yük farklı: %+v", p)
	}
	if _, err := OpenLink(NewLinkCode(), v.Link.Sealed); err != ErrBadLink {
		t.Fatal("başka kodla çözüldü")
	}
	bad := []byte(v.Link.Sealed)
	bad[20] ^= 1
	if _, err := OpenLink(v.Link.Code, string(bad)); err != ErrBadLink {
		t.Fatal("değiştirilmiş yük kabul edildi")
	}
	again, err := SealLink(v.Link.Code, v.Link.Payload)
	if err != nil || again == v.Link.Sealed {
		t.Fatal("her şifrelemede rastgele iv kullanılmalı")
	}
	if p2, err := OpenLink(v.Link.Code, again); err != nil || p2 != v.Link.Payload {
		t.Fatalf("Go'nun şifrelediği yük çözülemedi: %v", err)
	}
	if c := NewLinkCode(); len(c) != 43 || c == NewLinkCode() {
		t.Fatal("kod biçimi hatalı")
	}
}
