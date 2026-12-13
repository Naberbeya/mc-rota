package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mcrota/agent/internal/mcserver"
	"mcrota/agent/internal/p2p"
	"mcrota/agent/internal/supa"
)

type versionRow struct {
	ID     string `json:"id"`
	No     int    `json:"version_no"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size_bytes"`
}

const versionCols = "select=id,version_no,sha256,size_bytes"

func (a *Agent) latestVersion(ctx context.Context, group string) (*versionRow, error) {
	var rows []versionRow
	err := a.db.Select(ctx, "world_versions", versionCols+"&group_id=eq."+group+"&order=version_no.desc&limit=1", &rows)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (a *Agent) versionByNo(ctx context.Context, group string, no int) (*versionRow, error) {
	var rows []versionRow
	err := a.db.Select(ctx, "world_versions", versionCols+"&group_id=eq."+group+"&version_no=eq."+strconv.Itoa(no), &rows)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// replicaHolders sürümün kopyası olan diğer ajanlardan çevrimiçi olanları ve
// tüm kopya sahiplerinin kullanıcı adlarını döndürür.
func (a *Agent) replicaHolders(ctx context.Context, v versionRow) (online []string, holders []string, err error) {
	var rows []struct {
		AgentID string `json:"agent_id"`
		Agent   *struct {
			LastSeen *time.Time `json:"last_seen"`
			Profile  *struct {
				Username string `json:"username"`
			} `json:"profiles"`
		} `json:"agents"`
	}
	err = a.db.Select(ctx, "world_replicas", "select=agent_id,agents(last_seen,profiles(username))&version_id=eq."+v.ID, &rows)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if r.AgentID == a.cfg.AgentID || r.Agent == nil {
			continue
		}
		if r.Agent.Profile != nil && !seen[r.Agent.Profile.Username] {
			seen[r.Agent.Profile.Username] = true
			holders = append(holders, r.Agent.Profile.Username)
		}
		if r.Agent.LastSeen != nil && time.Since(*r.Agent.LastSeen) < OnlineWindow {
			online = append(online, r.AgentID)
		}
	}
	return online, holders, nil
}

// currentHost lease sahibinin kullanıcı adını " (ad)" biçiminde döndürür.
func (a *Agent) currentHost(ctx context.Context, group string) string {
	var rows []struct {
		Profile *struct {
			Username string `json:"username"`
		} `json:"profiles"`
	}
	if a.db.Select(ctx, "group_leases", "select=profiles(username)&group_id=eq."+group, &rows) != nil ||
		len(rows) == 0 || rows[0].Profile == nil {
		return ""
	}
	return " (" + rows[0].Profile.Username + ")"
}

func (a *Agent) profile(ctx context.Context, group string) (mcserver.Profile, error) {
	var rows []mcserver.Profile
	err := a.db.Select(ctx, "server_profiles", "select=mc_version,loader,loader_version,max_players,mods&group_id=eq."+group, &rows)
	if err != nil {
		return mcserver.Profile{}, err
	}
	if len(rows) == 0 {
		return mcserver.Profile{}, fmt.Errorf("grup bulunamadı ya da üyesi değilsin")
	}
	return rows[0], nil
}

var errNoSource = errors.New("sürümün kopyası çevrimiçi hiçbir üyede yok")

// obtain sürümü çevrimiçi bir üyenin ajanından P2P indirir, SHA-256 ile doğrular
// ve bu ajanın kopyası olarak kaydeder. Aynı sürüm için eşzamanlı indirmeler birleştirilir.
func (a *Agent) obtain(ctx context.Context, group string, v versionRow) error {
	key := group + ":" + strconv.Itoa(v.No)
	a.mu.Lock()
	if ch := a.fetching[key]; ch != nil {
		a.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
		if a.store.Has(group, v.No) {
			return nil
		}
		return errNoSource
	}
	ch := make(chan struct{})
	a.fetching[key] = ch
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.fetching, key)
		a.mu.Unlock()
		close(ch)
	}()

	if a.store.Has(group, v.No) {
		return nil
	}
	online, _, err := a.replicaHolders(ctx, v)
	if err != nil {
		return err
	}
	if len(online) == 0 {
		return errNoSource
	}
	if err := os.MkdirAll(filepath.Dir(a.store.Path(group, v.No)), 0o755); err != nil {
		return err
	}
	for _, from := range online {
		a.Logf("Dünya sürümü %d, %s ajanından P2P indiriliyor (%d KB)", v.No, short(from), v.Size>>10)
		err = a.node.Fetch(ctx, p2p.FetchReq{
			GroupID: group, From: from, Version: v.No, SHA256: v.SHA256, Size: v.Size,
			Part: a.store.PartPath(group, v.No), Dest: a.store.Path(group, v.No),
		})
		if err == nil {
			break
		}
		a.Logf("İndirme %s ajanından başarısız: %v", short(from), err)
	}
	if err != nil {
		return err
	}
	if err := a.db.Insert(ctx, "world_replicas", map[string]string{"version_id": v.ID, "agent_id": a.cfg.AgentID}, nil); err != nil {
		var e *supa.Error
		if !errors.As(err, &e) || e.Status != 409 {
			return fmt.Errorf("kopya kaydedilemedi: %w", err)
		}
	}
	a.Logf("Dünya sürümü %d alındı ve SHA-256 ile doğrulandı", v.No)
	a.prune(ctx, group)
	return nil
}

// syncAll üyesi olunan her grubun en güncel sürümünü, yerelde yoksa çevrimiçi bir üyeden alır.
// Böylece host durdurduğunda çevrimiçi üyeler, çevrimdışı olanlar da açıldıklarında kopyayı alır.
func (a *Agent) syncAll(ctx context.Context) {
	if !a.syncing.CompareAndSwap(false, true) {
		return
	}
	defer a.syncing.Store(false)
	var groups []struct {
		GroupID string `json:"group_id"`
	}
	if err := a.db.Select(ctx, "group_members", "select=group_id&user_id=eq."+a.db.UserID(), &groups); err != nil {
		if ctx.Err() == nil {
			a.Logf("Gruplar okunamadı: %v", err)
		}
		return
	}
	for _, g := range groups {
		a.mu.Lock()
		hosting := a.host != nil && a.host.group == g.GroupID
		a.mu.Unlock()
		if hosting {
			continue
		}
		v, err := a.latestVersion(ctx, g.GroupID)
		if err != nil || v == nil || a.store.Has(g.GroupID, v.No) {
			continue
		}
		if err := a.obtain(ctx, g.GroupID, *v); err != nil && !errors.Is(err, errNoSource) && ctx.Err() == nil {
			a.Logf("Grup %s için sürüm %d alınamadı: %v", short(g.GroupID), v.No, err)
		}
	}
}

// prune yerelde son 3 sürüm dışındakileri siler ve backend'deki kopya kaydını kaldırır.
func (a *Agent) prune(ctx context.Context, group string) {
	removed := a.store.Prune(group)
	if len(removed) == 0 {
		return
	}
	nos := make([]string, len(removed))
	for i, n := range removed {
		nos[i] = strconv.Itoa(n)
	}
	var rows []versionRow
	if err := a.db.Select(ctx, "world_versions", "select=id&group_id=eq."+group+"&version_no=in.("+strings.Join(nos, ",")+")", &rows); err != nil {
		a.Logf("Eski sürüm kayıtları okunamadı: %v", err)
		return
	}
	for _, r := range rows {
		if err := a.db.Delete(ctx, "world_replicas", "version_id=eq."+r.ID+"&agent_id=eq."+a.cfg.AgentID); err != nil {
			a.Logf("Eski kopya kaydı silinemedi: %v", err)
		}
	}
}

// --- P2P bağlantıları --------------------------------------------------------------

func (a *Agent) sendSignal(ctx context.Context, s p2p.Signal) error {
	return a.db.Insert(ctx, "p2p_signals", s, nil)
}

// provide yalnızca aynı grubun üyesine ait bir ajana ve yalnızca yerelde olan sürümü verir.
func (a *Agent) provide(ctx context.Context, group, requester string, version int) (string, error) {
	var ok bool
	if err := a.db.RPC(ctx, "agent_in_group", map[string]any{"p_agent": requester, "p_group": group}, &ok); err != nil {
		return "", fmt.Errorf("yetki doğrulanamadı")
	}
	if !ok {
		return "", fmt.Errorf("isteyen ajan grubun üyesi değil")
	}
	if !a.store.Has(group, version) {
		return "", fmt.Errorf("sürüm bu ajanda yok")
	}
	return a.store.Path(group, version), nil
}
