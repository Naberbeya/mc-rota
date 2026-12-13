package store

import (
	"os"
	"testing"
)

const g = "11111111-2222-4333-8444-555555555555"

func TestPruneKeepsLatestThree(t *testing.T) {
	s := Store{Root: t.TempDir()}
	for v := 1; v <= 5; v++ {
		tmp, _ := s.TempArchive(g)
		os.WriteFile(tmp, []byte{byte(v)}, 0o644)
		if err := s.Put(g, v, tmp); err != nil {
			t.Fatal(err)
		}
	}
	removed := s.Prune(g)
	if len(removed) != 2 || removed[0] != 1 || removed[1] != 2 {
		t.Fatalf("silinen: %v", removed)
	}
	if got := s.List(g); len(got) != 3 || got[0] != 3 || got[2] != 5 {
		t.Fatalf("kalan: %v", got)
	}
}

func TestMarker(t *testing.T) {
	s := Store{Root: t.TempDir()}
	if _, ok := s.Marker(g); ok {
		t.Fatal("işaret olmamalı")
	}
	s.SetMarker(g, Marker{Version: 4, Clean: true})
	if m, ok := s.Marker(g); !ok || m.Version != 4 || !m.Clean {
		t.Fatalf("işaret: %+v", m)
	}
}

func TestRejectsBadGroupID(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("geçersiz grup kimliği kabul edildi")
		}
	}()
	Store{Root: t.TempDir()}.ServerDir("../../etc")
}
