package supa

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Change Realtime postgres_changes olayı.
type Change struct {
	Table  string          `json:"table"`
	Type   string          `json:"type"`
	Record json.RawMessage `json:"record"`
}

// Sub dinlenecek tablo değişikliği.
type Sub struct {
	Event  string `json:"event"` // INSERT, UPDATE, DELETE, *
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Filter string `json:"filter,omitempty"`
}

type phxMsg struct {
	Topic   string          `json:"topic"`
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
	Ref     *string         `json:"ref"`
}

// Realtime tek bir kanal üzerinden postgres_changes dinler ve kopunca yeniden bağlanır.
type Realtime struct {
	c     *Client
	topic string
	subs  []Sub
	// OnChange her değişiklikte, OnJoin her (yeniden) katılımda çağrılır.
	OnChange func(Change)
	OnJoin   func()
	Logf     func(string, ...any)

	ref  atomic.Int64
	mu   sync.Mutex
	conn *websocket.Conn
}

func (c *Client) Realtime(topic string, subs []Sub) *Realtime {
	return &Realtime{c: c, topic: "realtime:" + topic, subs: subs, Logf: func(string, ...any) {}}
}

func (r *Realtime) nextRef() *string {
	s := strconv.FormatInt(r.ref.Add(1), 10)
	return &s
}

// Run bağlam kapanana kadar bağlı kalır.
func (r *Realtime) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := r.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		r.Logf("Realtime bağlantısı koptu (%v), %s sonra yeniden denenecek", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

// SetToken yenilenen erişim jetonunu kanala iletir.
func (r *Realtime) SetToken(access string) {
	r.mu.Lock()
	conn := r.conn
	r.mu.Unlock()
	if conn == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{"access_token": access})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = wsjson.Write(ctx, conn, phxMsg{Topic: r.topic, Event: "access_token", Payload: payload, Ref: r.nextRef()})
}

func (r *Realtime) session(ctx context.Context) error {
	tok, err := r.c.AccessToken(ctx)
	if err != nil {
		return err
	}
	u := strings.Replace(r.c.URL, "http", "ws", 1) + "/realtime/v1/websocket?vsn=1.0.0&apikey=" + Q(r.c.AnonKey)
	conn, _, err := websocket.Dial(ctx, u, nil)
	if err != nil {
		return err
	}
	conn.SetReadLimit(4 << 20)
	defer conn.CloseNow()
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	join, _ := json.Marshal(map[string]any{
		"config": map[string]any{
			"postgres_changes": r.subs,
			"broadcast":        map[string]bool{"self": false},
			"presence":         map[string]string{"key": ""},
			"private":          false,
		},
		"access_token": tok,
	})
	joinRef := r.nextRef()
	if err := wsjson.Write(sctx, conn, phxMsg{Topic: r.topic, Event: "phx_join", Payload: join, Ref: joinRef}); err != nil {
		return err
	}
	r.mu.Lock()
	r.conn = conn
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.conn = nil
		r.mu.Unlock()
	}()

	go func() {
		t := time.NewTicker(25 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				if err := wsjson.Write(sctx, conn, phxMsg{Topic: "phoenix", Event: "heartbeat", Payload: json.RawMessage("{}"), Ref: r.nextRef()}); err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		var m phxMsg
		if err := wsjson.Read(sctx, conn, &m); err != nil {
			return err
		}
		switch m.Event {
		case "phx_reply":
			if m.Ref != nil && *m.Ref == *joinRef {
				var rep struct {
					Status   string          `json:"status"`
					Response json.RawMessage `json:"response"`
				}
				_ = json.Unmarshal(m.Payload, &rep)
				if rep.Status != "ok" {
					return fmt.Errorf("kanala katılınamadı: %s", rep.Response)
				}
			}
		case "system":
			var sys struct {
				Status    string `json:"status"`
				Extension string `json:"extension"`
				Message   string `json:"message"`
			}
			_ = json.Unmarshal(m.Payload, &sys)
			if sys.Extension == "postgres_changes" {
				if sys.Status != "ok" {
					return fmt.Errorf("postgres_changes: %s", sys.Message)
				}
				if r.OnJoin != nil {
					go r.OnJoin()
				}
			}
		case "postgres_changes":
			var p struct {
				Data Change `json:"data"`
			}
			if json.Unmarshal(m.Payload, &p) == nil && r.OnChange != nil {
				r.OnChange(p.Data)
			}
		case "phx_error", "phx_close":
			return fmt.Errorf("kanal kapandı: %s", m.Event)
		}
	}
}
