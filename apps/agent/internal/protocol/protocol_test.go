package protocol

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

type vectors struct {
	PairingCode string `json:"pairingCode"`
	KeyHex      string `json:"keyHex"`
	Command     struct {
		ID         string `json:"id"`
		AgentID    string `json:"agentId"`
		GroupID    string `json:"groupId"`
		Kind       string `json:"kind"`
		AllowOld   bool   `json:"allowOld"`
		Nonce      string `json:"nonce"`
		IssuedAtMs int64  `json:"issuedAtMs"`
	} `json:"command"`
	Canonical string `json:"canonical"`
	Signature string `json:"signature"`
}

func load(t *testing.T) (vectors, Command, []byte) {
	raw, err := os.ReadFile("../../../../packages/shared/test-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	c := Command{ID: v.Command.ID, AgentID: v.Command.AgentID, GroupID: v.Command.GroupID,
		Kind: v.Command.Kind, AllowOld: v.Command.AllowOld, Nonce: v.Command.Nonce,
		IssuedAtMs: v.Command.IssuedAtMs, Signature: v.Signature}
	key, _ := hex.DecodeString(v.KeyHex)
	return v, c, key
}

func TestVectorsMatchTypeScript(t *testing.T) {
	v, c, key := load(t)
	if got := Canonical(c); got != v.Canonical {
		t.Fatalf("kanonik metin farklı:\n%q\n%q", got, v.Canonical)
	}
	if got := Sign(key, c); got != v.Signature {
		t.Fatalf("imza farklı: %s != %s", got, v.Signature)
	}
	agent, k2, err := ParsePairingCode(v.PairingCode)
	if err != nil || agent != c.AgentID || hex.EncodeToString(k2) != v.KeyHex {
		t.Fatalf("eşleştirme kodu çözülemedi: %v", err)
	}
	if PairingCode(agent, key) != v.PairingCode {
		t.Fatal("eşleştirme kodu üretimi farklı")
	}
}

func TestVerify(t *testing.T) {
	_, c, key := load(t)
	now := time.UnixMilli(c.IssuedAtMs).Add(time.Minute)
	if err := Verify(key, c.AgentID, c, now); err != nil {
		t.Fatalf("geçerli komut reddedildi: %v", err)
	}
	cases := map[string]func(Command) (Command, time.Time, string){
		"tür değişti": func(c Command) (Command, time.Time, string) { c.Kind = "stop"; return c, now, c.AgentID },
		"bilinmeyen tür": func(c Command) (Command, time.Time, string) {
			c.Kind = "exec"
			c.Signature = Sign(key, c)
			return c, now, c.AgentID
		},
		"başka ajan": func(c Command) (Command, time.Time, string) { return c, now, "başka" },
		"eski komut": func(c Command) (Command, time.Time, string) { return c, now.Add(time.Hour), c.AgentID },
		"yanlış anahtar": func(c Command) (Command, time.Time, string) {
			c.Signature = Sign(NewKey(), c)
			return c, now, c.AgentID
		},
	}
	for name, mut := range cases {
		c2, at, agent := mut(c)
		if err := Verify(key, agent, c2, at); err == nil {
			t.Errorf("%s: kabul edilmemeliydi", name)
		}
	}
}

func TestConsoleCommandSignature(t *testing.T) {
	_, c, key := load(t)
	c.Kind, c.Arg = "console", "say merhaba"
	c.Signature = Sign(key, c)
	// TypeScript tarafı aynı değeri üretmeli (packages/shared/test/protocol.test.ts).
	if c.Signature != "7b840876644a2629d3ca73ee943e745cc927fcd461138c271319260e69382fe2" {
		t.Fatalf("konsol imzası değişti: %s", c.Signature)
	}
	if err := Verify(key, c.AgentID, c, time.UnixMilli(c.IssuedAtMs)); err != nil {
		t.Fatal(err)
	}
	tampered := c
	tampered.Arg = "op saldirgan"
	if Verify(key, c.AgentID, tampered, time.UnixMilli(c.IssuedAtMs)) != ErrBadSignature {
		t.Fatal("değiştirilmiş konsol komutu kabul edildi")
	}
	bad := c
	bad.Arg = "say a\nstop"
	bad.Signature = Sign(key, bad)
	if Verify(key, c.AgentID, bad, time.UnixMilli(c.IssuedAtMs)) != ErrBadArg {
		t.Fatal("çok satırlı konsol komutu kabul edildi")
	}
}

func TestAgentLevelCommands(t *testing.T) {
	_, c, key := load(t)
	at := time.UnixMilli(c.IssuedAtMs)
	settings := c
	settings.GroupID, settings.Kind, settings.Arg = "", "settings", "ram=2048&disk=10240"
	settings.Signature = Sign(key, settings)
	quit := c
	quit.GroupID, quit.Kind = "", "quit"
	quit.Signature = Sign(key, quit)
	// TypeScript tarafı aynı değerleri üretmeli (packages/shared/test/protocol.test.ts).
	if settings.Signature != "e485e05cfcf795f16f90ea93ea207e5bdedb6da7ab366c34507742111e51daa6" || quit.Signature != "511d14e4800f7e97a2c70a3efeb6857f8431827e441212718b0a25ec2138a8bf" {
		t.Fatalf("imzalar değişti: settings %s quit %s", settings.Signature, quit.Signature)
	}
	for _, ok := range []Command{settings, quit} {
		if err := Verify(key, c.AgentID, ok, at); err != nil {
			t.Fatalf("%s reddedildi: %v", ok.Kind, err)
		}
	}
	tampered := settings
	tampered.Arg = "ram=9999&disk=10240"
	if Verify(key, c.AgentID, tampered, at) != ErrBadSignature {
		t.Fatal("değiştirilmiş ayar kabul edildi")
	}
	withGroup := quit
	withGroup.GroupID = c.GroupID
	withGroup.Signature = Sign(key, withGroup)
	if Verify(key, c.AgentID, withGroup, at) != ErrBadGroup {
		t.Fatal("gruba verilmiş quit kabul edildi")
	}
	startNoGroup := c
	startNoGroup.GroupID = ""
	startNoGroup.Signature = Sign(key, startNoGroup)
	if Verify(key, c.AgentID, startNoGroup, at) != ErrBadGroup {
		t.Fatal("grupsuz start kabul edildi")
	}
	quitArg := quit
	quitArg.Arg = "x"
	quitArg.Signature = Sign(key, quitArg)
	if Verify(key, c.AgentID, quitArg, at) != ErrBadArg {
		t.Fatal("argümanlı quit kabul edildi")
	}
}
