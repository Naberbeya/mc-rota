// Package p2p dünya arşivlerini grup üyelerinin ajanları arasında WebRTC veri
// kanalı üzerinden aktarır. Veri kanalı DTLS ile uçtan uca şifrelidir; SDP
// sinyalleşmesi yetkili backend tablosu (p2p_signals) üzerinden yapılır.
// Aktarım parça parça yapılır ve bağlantı koparsa kaldığı yerden devam eder.
// Alıcı dosyayı, backend'deki sürüm metadatasında yazan SHA-256 ile doğrular.
package p2p

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"mcrota/agent/internal/archive"
)

const (
	chunkSize     = 32 * 1024
	highWater     = 4 << 20
	lowWater      = 1 << 20
	signalTimeout = 45 * time.Second
	idleTimeout   = 45 * time.Second
	maxAttempts   = 6
)

// Signal backend'deki p2p_signals satırı.
type Signal struct {
	GroupID   string          `json:"group_id"`
	SessionID string          `json:"session_id"`
	FromAgent string          `json:"from_agent"`
	ToAgent   string          `json:"to_agent"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
}

// Signaler sinyali karşı ajana iletir.
type Signaler func(ctx context.Context, s Signal) error

// Provider istenen sürümün yerel arşiv yolunu döndürür. Yetki kontrolü de burada yapılır:
// requester ajanının sahibi grubun üyesi değilse hata dönmelidir.
type Provider func(ctx context.Context, groupID, requesterAgent string, version int) (string, error)

type Node struct {
	AgentID  string
	STUN     []string
	Send     Signaler
	Provide  Provider
	Logf     func(string, ...any)
	api      *webrtc.API
	mu       sync.Mutex
	answers  map[string]chan webrtc.SessionDescription
	testDrop int64 // testler için: ilk yanıtlayıcı oturumu bu kadar bayttan sonra kopar
	dropped  bool
}

func NewNode(agentID string, stun []string, send Signaler, provide Provider, logf func(string, ...any)) *Node {
	se := webrtc.SettingEngine{}
	se.SetICETimeouts(10*time.Second, 20*time.Second, 2*time.Second)
	return &Node{
		AgentID: agentID, STUN: stun, Send: send, Provide: provide, Logf: logf,
		api:     webrtc.NewAPI(webrtc.WithSettingEngine(se)),
		answers: map[string]chan webrtc.SessionDescription{},
	}
}

func (n *Node) newPC() (*webrtc.PeerConnection, error) {
	var servers []webrtc.ICEServer
	if len(n.STUN) > 0 {
		servers = []webrtc.ICEServer{{URLs: n.STUN}}
	}
	return n.api.NewPeerConnection(webrtc.Configuration{ICEServers: servers})
}

// localSDP ICE adaylarının toplanmasını bekler (trickle yok: tek offer/answer yeterli).
func localSDP(pc *webrtc.PeerConnection, sd webrtc.SessionDescription) (json.RawMessage, error) {
	gather := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(sd); err != nil {
		return nil, err
	}
	select {
	case <-gather:
	case <-time.After(15 * time.Second):
	}
	return json.Marshal(pc.LocalDescription())
}

type ctrl struct {
	T       string `json:"t"`
	Group   string `json:"group,omitempty"`
	Version int    `json:"version,omitempty"`
	Offset  int64  `json:"offset,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Msg     string `json:"msg,omitempty"`
}

func newSession() string {
	b := make([]byte, 16)
	rand.Read(b)
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:32]
}

// HandleSignal backend'den gelen sinyali işler.
func (n *Node) HandleSignal(s Signal) {
	if s.ToAgent != n.AgentID {
		return
	}
	switch s.Kind {
	case "offer":
		go func() {
			if err := n.respond(s); err != nil {
				n.Logf("P2P gönderim oturumu (%s) bitti: %v", short(s.FromAgent), err)
			}
		}()
	case "answer":
		var sd webrtc.SessionDescription
		if json.Unmarshal(s.Payload, &sd) != nil {
			return
		}
		n.mu.Lock()
		ch := n.answers[s.SessionID]
		n.mu.Unlock()
		if ch != nil {
			select {
			case ch <- sd:
			default:
			}
		}
	}
}

// respond: dosyayı isteyen ajana gönderir.
func (n *Node) respond(s Signal) error {
	var offer webrtc.SessionDescription
	if err := json.Unmarshal(s.Payload, &offer); err != nil || offer.Type != webrtc.SDPTypeOffer {
		return fmt.Errorf("geçersiz offer")
	}
	pc, err := n.newPC()
	if err != nil {
		return err
	}
	defer pc.Close()
	done := make(chan error, 1)
	finish := func(err error) {
		select {
		case done <- err:
		default:
		}
	}
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateFailed || st == webrtc.PeerConnectionStateClosed {
			finish(fmt.Errorf("bağlantı: %s", st))
		}
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		dc.OnMessage(func(m webrtc.DataChannelMessage) {
			var req ctrl
			if !m.IsString || json.Unmarshal(m.Data, &req) != nil || req.T != "req" {
				return
			}
			go func() { finish(n.serve(pc, dc, s, req)) }()
		})
		dc.OnClose(func() { finish(errors.New("kanal kapandı")) })
	})
	if err := pc.SetRemoteDescription(offer); err != nil {
		return err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	payload, err := localSDP(pc, answer)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = n.Send(ctx, Signal{GroupID: s.GroupID, SessionID: s.SessionID, FromAgent: n.AgentID, ToAgent: s.FromAgent, Kind: "answer", Payload: payload})
	cancel()
	if err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Hour):
		return errors.New("zaman aşımı")
	}
}

func (n *Node) serve(pc *webrtc.PeerConnection, dc *webrtc.DataChannel, s Signal, req ctrl) error {
	sendCtrl := func(c ctrl) error {
		raw, _ := json.Marshal(c)
		return dc.SendText(string(raw))
	}
	// Sinyaldeki grup ile istekteki grup aynı olmalı: yetki backend RLS'i ile bu grup için doğrulandı.
	if req.Group != s.GroupID {
		sendCtrl(ctrl{T: "err", Msg: "grup uyuşmuyor"})
		return errors.New("grup uyuşmuyor")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	path, err := n.Provide(ctx, s.GroupID, s.FromAgent, req.Version)
	cancel()
	if err != nil {
		sendCtrl(ctrl{T: "err", Msg: err.Error()})
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		sendCtrl(ctrl{T: "err", Msg: "sürüm bulunamadı"})
		return err
	}
	defer f.Close()
	st, _ := f.Stat()
	if req.Offset < 0 || req.Offset > st.Size() {
		sendCtrl(ctrl{T: "err", Msg: "geçersiz konum"})
		return errors.New("geçersiz konum")
	}
	if _, err := f.Seek(req.Offset, io.SeekStart); err != nil {
		return err
	}
	if err := sendCtrl(ctrl{T: "meta", Size: st.Size()}); err != nil {
		return err
	}
	n.Logf("Sürüm %d gönderiliyor (%d/%d bayttan itibaren)", req.Version, req.Offset, st.Size())

	low := make(chan struct{}, 1)
	dc.SetBufferedAmountLowThreshold(lowWater)
	dc.OnBufferedAmountLow(func() {
		select {
		case low <- struct{}{}:
		default:
		}
	})
	buf := make([]byte, chunkSize)
	var sent int64
	for {
		k, rerr := f.Read(buf)
		if k > 0 {
			for dc.BufferedAmount() > highWater {
				select {
				case <-low:
				case <-time.After(idleTimeout):
					return errors.New("alıcı yanıt vermiyor")
				}
			}
			if err := dc.Send(buf[:k]); err != nil {
				return err
			}
			sent += int64(k)
			n.mu.Lock()
			drop := n.testDrop > 0 && !n.dropped && sent >= n.testDrop
			if drop {
				n.dropped = true
			}
			n.mu.Unlock()
			if drop {
				pc.Close()
				return errors.New("test: bağlantı bilerek koparıldı")
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err := sendCtrl(ctrl{T: "end"}); err != nil {
		return err
	}
	// Alıcı kapatana kadar kısa süre bekle ki son mesajlar ulaşsın.
	time.Sleep(2 * time.Second)
	return nil
}

// FetchReq bir sürümü bir ajandan indirme isteği.
type FetchReq struct {
	GroupID string
	From    string
	Version int
	SHA256  string // backend metadatasındaki beklenen özet
	Size    int64
	Part    string // yarım dosya (kaldığı yerden devam)
	Dest    string // doğrulanmış arşivin yeri
}

// Fetch sürümü indirir; kopmalarda kaldığı yerden devam eder ve sonunda SHA-256'yı doğrular.
func (n *Node) Fetch(ctx context.Context, r FetchReq) error {
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		var offset int64
		if st, err := os.Stat(r.Part); err == nil {
			offset = st.Size()
		}
		if offset > r.Size {
			os.Remove(r.Part)
			offset = 0
		}
		if offset < r.Size {
			last = n.fetchOnce(ctx, r, offset)
			if last != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				n.Logf("P2P indirme kesildi (deneme %d): %v", attempt, last)
				time.Sleep(time.Duration(attempt) * time.Second)
				continue
			}
		}
		sum, size, err := archive.FileSHA256(r.Part)
		if err != nil {
			return err
		}
		if size != r.Size || sum != r.SHA256 {
			os.Remove(r.Part)
			return fmt.Errorf("indirilen arşivin özeti uyuşmuyor; dosya silindi")
		}
		return os.Rename(r.Part, r.Dest)
	}
	return fmt.Errorf("P2P indirme %d denemede tamamlanamadı: %w", maxAttempts, last)
}

func (n *Node) fetchOnce(ctx context.Context, r FetchReq, offset int64) error {
	pc, err := n.newPC()
	if err != nil {
		return err
	}
	defer pc.Close()
	ordered := true
	dc, err := pc.CreateDataChannel("world", &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		return err
	}

	f, err := os.OpenFile(r.Part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	var (
		mu       sync.Mutex
		got      = offset
		lastData = time.Now()
		done     = make(chan error, 1)
	)
	finish := func(err error) {
		select {
		case done <- err:
		default:
		}
	}
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		if st == webrtc.PeerConnectionStateFailed || st == webrtc.PeerConnectionStateClosed ||
			st == webrtc.PeerConnectionStateDisconnected {
			finish(fmt.Errorf("bağlantı: %s", st))
		}
	})
	dc.OnOpen(func() {
		raw, _ := json.Marshal(ctrl{T: "req", Group: r.GroupID, Version: r.Version, Offset: offset})
		if err := dc.SendText(string(raw)); err != nil {
			finish(err)
		}
	})
	dc.OnClose(func() { finish(errors.New("kanal kapandı")) })
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		mu.Lock()
		defer mu.Unlock()
		lastData = time.Now()
		if !m.IsString {
			if _, err := f.Write(m.Data); err != nil {
				finish(err)
				return
			}
			got += int64(len(m.Data))
			if got > r.Size {
				finish(errors.New("beklenenden fazla veri"))
			}
			return
		}
		var c ctrl
		if json.Unmarshal(m.Data, &c) != nil {
			return
		}
		switch c.T {
		case "meta":
			if c.Size != r.Size {
				finish(fmt.Errorf("gönderen farklı boyut bildirdi (%d != %d)", c.Size, r.Size))
			}
		case "err":
			finish(fmt.Errorf("gönderen reddetti: %s", c.Msg))
		case "end":
			if got != r.Size {
				finish(fmt.Errorf("eksik veri (%d/%d)", got, r.Size))
			} else {
				finish(nil)
			}
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	payload, err := localSDP(pc, offer)
	if err != nil {
		return err
	}
	session := newSession()
	answers := make(chan webrtc.SessionDescription, 1)
	n.mu.Lock()
	n.answers[session] = answers
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.answers, session)
		n.mu.Unlock()
	}()
	if err := n.Send(ctx, Signal{GroupID: r.GroupID, SessionID: session, FromAgent: n.AgentID, ToAgent: r.From, Kind: "offer", Payload: payload}); err != nil {
		return err
	}
	select {
	case ans := <-answers:
		if err := pc.SetRemoteDescription(ans); err != nil {
			return err
		}
	case <-time.After(signalTimeout):
		return errors.New("karşı ajan yanıt vermedi")
	case <-ctx.Done():
		return ctx.Err()
	}

	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			mu.Lock()
			idle := time.Since(lastData)
			mu.Unlock()
			if idle > idleTimeout {
				return errors.New("veri akışı durdu")
			}
		}
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
